package api_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/elabx-org/herald/internal/api"
	"github.com/elabx-org/herald/internal/config"
)

func hashOf(t string) string { h := sha256.Sum256([]byte(t)); return hex.EncodeToString(h[:]) }

// No provider is configured, so a request that passes every check ends in 503
// ("no secret provider"); a refused one gets 401 or 403 first.
func scopedServer(t *testing.T, admin string, keys ...config.KeyConfig) http.Handler {
	t.Helper()
	cfg := &config.Config{APIToken: admin, Keys: keys}
	if err := config.ValidateKeys(cfg.Keys); err != nil {
		t.Fatalf("ValidateKeys: %v", err)
	}
	return api.NewServer(cfg, nil).Router()
}

var groc = config.KeyConfig{
	Name:        "grocassist",
	TokenSHA256: hashOf("groc-token"),
	AllowRefs:   []string{"op://HomeLab/Tesco/token"},
	Can:         []string{"materialize"},
}

func call(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func materialize(stack, env, out string) string {
	b := `{"stack":"` + stack + `","env_content":"` + env + `"`
	if out != "" {
		b += `,"out_path":"` + out + `"`
	}
	return b + "}"
}

func TestScopedKeys(t *testing.T) {
	h := scopedServer(t, "admin-token", groc)
	tests := []struct {
		name, method, path, token, body string
		want                            int
		bodyHas                         string
	}{
		{"admin reads anything", "POST", "/v1/materialize/env", "admin-token", materialize("anything", `A=op://HomeLab/Other/password`, ""), 503, ""},
		{"admin keeps audit", "GET", "/v1/audit", "admin-token", "", 200, ""},
		{"scoped key reads its field", "POST", "/v1/materialize/env", "groc-token", materialize("grocassist", `TESCO=op://HomeLab/Tesco/token`, ""), 503, ""},
		{"other item refused", "POST", "/v1/materialize/env", "groc-token", materialize("grocassist", `X=op://HomeLab/Other/password`, ""), 403, "op://HomeLab/Other/password"},
		{"other field of the item refused", "POST", "/v1/materialize/env", "groc-token", materialize("grocassist", `X=op://HomeLab/Tesco/password`, ""), 403, "op://HomeLab/Tesco/password"},
		{"one bad ref refuses the lot", "POST", "/v1/materialize/env", "groc-token", materialize("grocassist", `A=op://HomeLab/Tesco/token\nB=op://HomeLab/Other/x`, ""), 403, "op://HomeLab/Other/x"},
		{"inline ref refused", "POST", "/v1/materialize/env", "groc-token", materialize("grocassist", `URL=https://u:op://HomeLab/Other/x@host`, ""), 403, "op://HomeLab/Other/x"},
		{"name that only starts the same refused", "POST", "/v1/materialize/env", "groc-token", materialize("grocassist", `X=op://HomeLab/TescoOld/token`, ""), 403, ""},
		{"case differs refused", "POST", "/v1/materialize/env", "groc-token", materialize("grocassist", `X=op://homelab/tesco/token`, ""), 403, ""},
		{"other stack refused", "POST", "/v1/materialize/env", "groc-token", materialize("homelab-node-dns", `TESCO=op://HomeLab/Tesco/token`, ""), 403, "stack"},
		{"out_path refused", "POST", "/v1/materialize/env", "groc-token", materialize("grocassist", `TESCO=op://HomeLab/Tesco/token`, "/data/x.env"), 403, "out_path"},
		{"provision needs the capability", "POST", "/v1/provision", "groc-token", `{"vault":"HomeLab","item":"Tesco","fields":{"token":{"value":"x"}}}`, 403, ""},
		{"audit needs admin", "GET", "/v1/audit", "groc-token", "", 403, ""},
		{"inventory needs admin", "GET", "/v1/inventory", "groc-token", "", 403, ""},
		{"cache flush needs admin", "DELETE", "/v1/cache", "groc-token", "", 403, ""},
		{"item-only rotate needs admin", "POST", "/v1/rotate/Tesco", "groc-token", "", 403, ""},
		{"rotate needs the capability", "POST", "/v1/rotate/HomeLab/Tesco", "groc-token", "", 403, ""},
		{"unknown token", "POST", "/v1/materialize/env", "nope", materialize("grocassist", `TESCO=op://HomeLab/Tesco/token`, ""), 401, ""},
		{"no token", "GET", "/v1/audit", "", "", 401, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := call(h, tc.method, tc.path, tc.token, tc.body)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", w.Code, tc.want, strings.TrimSpace(w.Body.String()))
			}
			if tc.bodyHas != "" && !strings.Contains(w.Body.String(), tc.bodyHas) {
				t.Errorf("body %q doesn't mention %q", w.Body.String(), tc.bodyHas)
			}
		})
	}
}

func TestScopedKeyItemAndVaultPrefixes(t *testing.T) {
	item := config.KeyConfig{Name: "app", TokenSHA256: hashOf("app-token"), AllowRefs: []string{"op://HomeLab/Tesco/"}, Can: []string{"materialize", "rotate", "provision"}, Stacks: []string{"app", "app-dev"}}
	vault := config.KeyConfig{Name: "infra", TokenSHA256: hashOf("infra-token"), AllowRefs: []string{"op://Infra"}, Can: []string{"materialize"}}
	h := scopedServer(t, "", item, vault)

	cases := []struct {
		name, method, path, token, body string
		want                            int
	}{
		{"item prefix covers every field", "POST", "/v1/materialize/env", "app-token", materialize("app-dev", `P=op://HomeLab/Tesco/password`, ""), 503},
		{"listed second stack", "POST", "/v1/materialize/env", "app-token", materialize("app-dev", `P=op://HomeLab/Tesco/token`, ""), 503},
		{"rotate its item", "POST", "/v1/rotate/HomeLab/Tesco", "app-token", "", 200},
		{"rotate another item", "POST", "/v1/rotate/HomeLab/Other", "app-token", "", 403},
		{"provision outside its item", "POST", "/v1/provision", "app-token", `{"vault":"HomeLab","item":"Other","fields":{"token":{"value":"x"}}}`, 403},
		{"vault prefix covers its items", "POST", "/v1/materialize/env", "infra-token", materialize("infra", `K=op://Infra/Anything/key`, ""), 503},
		{"vault prefix stops at the vault", "POST", "/v1/materialize/env", "infra-token", materialize("infra", `K=op://HomeLab/Tesco/token`, ""), 403},
		{"keys without HERALD_API_TOKEN still need a token", "GET", "/v1/audit", "", "", 401},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if w := call(h, tc.method, tc.path, tc.token, tc.body); w.Code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", w.Code, tc.want, strings.TrimSpace(w.Body.String()))
			}
		})
	}
}

func TestNoTokenNoKeysStaysOpen(t *testing.T) {
	h := scopedServer(t, "")
	if w := call(h, "GET", "/v1/audit", "", ""); w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (open API, as before)", w.Code)
	}
}
