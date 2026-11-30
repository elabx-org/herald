package config_test

import (
	"os"
	"strings"
	"testing"

	"github.com/elabx-org/herald/internal/config"
)

const goodHash = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

func TestValidateKeys(t *testing.T) {
	ok := func() config.KeyConfig {
		return config.KeyConfig{Name: "groc", TokenSHA256: strings.ToUpper(goodHash), AllowRefs: []string{"op://HomeLab/Tesco/"}, Can: []string{"materialize"}}
	}
	keys := []config.KeyConfig{ok()}
	if err := config.ValidateKeys(keys); err != nil {
		t.Fatalf("valid key refused: %v", err)
	}
	if keys[0].TokenSHA256 != goodHash || len(keys[0].Stacks) != 1 || keys[0].Stacks[0] != "groc" {
		t.Errorf("not normalised: hash %q stacks %v", keys[0].TokenSHA256, keys[0].Stacks)
	}

	bad := map[string]func(k *config.KeyConfig){
		"reserved name": func(k *config.KeyConfig) { k.Name = "admin" },
		"bad name":      func(k *config.KeyConfig) { k.Name = "Groc Assist" },
		"short hash":    func(k *config.KeyConfig) { k.TokenSHA256 = "abc" },
		"no capability": func(k *config.KeyConfig) { k.Can = nil },
		"unknown cap":   func(k *config.KeyConfig) { k.Can = []string{"read"} },
		"no refs":       func(k *config.KeyConfig) { k.AllowRefs = nil },
		"not op://":     func(k *config.KeyConfig) { k.AllowRefs = []string{"HomeLab/Tesco"} },
		"too deep":      func(k *config.KeyConfig) { k.AllowRefs = []string{"op://a/b/c/d"} },
		"wildcard":      func(k *config.KeyConfig) { k.AllowRefs = []string{"op://HomeLab/*"} },
		"dot dot":       func(k *config.KeyConfig) { k.AllowRefs = []string{"op://HomeLab/../x"} },
		"empty segment": func(k *config.KeyConfig) { k.AllowRefs = []string{"op://HomeLab//token"} },
		"bare op://":    func(k *config.KeyConfig) { k.AllowRefs = []string{"op://"} },
	}
	for name, mutate := range bad {
		k := ok()
		mutate(&k)
		if err := config.ValidateKeys([]config.KeyConfig{k}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	a, b := ok(), ok()
	b.Name = "other"
	if err := config.ValidateKeys([]config.KeyConfig{a, b}); err == nil {
		t.Error("two keys with the same token accepted")
	}
	adm := ok()
	adm.AllowRefs, adm.Can = nil, []string{"admin"}
	if err := config.ValidateKeys([]config.KeyConfig{adm}); err != nil {
		t.Errorf("admin key without allow_refs refused: %v", err)
	}
}

func TestKeysFileFromEnv(t *testing.T) {
	f, _ := os.CreateTemp("", "herald-keys-*.yaml")
	f.WriteString("keys:\n  - name: grocassist\n    token_sha256: " + goodHash + "\n    allow_refs: [\"op://HomeLab/Tesco/token\"]\n    can: [materialize]\n")
	f.Close()
	defer os.Remove(f.Name())
	t.Setenv("HERALD_KEYS_FILE", f.Name())
	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Keys) != 1 || cfg.Keys[0].Name != "grocassist" || cfg.Keys[0].Stacks[0] != "grocassist" {
		t.Fatalf("keys = %+v", cfg.Keys)
	}

	os.WriteFile(f.Name(), []byte("keys:\n  - name: broken\n    token_sha256: nothex\n    can: [materialize]\n"), 0o600)
	if _, err := config.Load(""); err == nil {
		t.Error("invalid keys file loaded without error")
	}
	t.Setenv("HERALD_KEYS_FILE", "/nonexistent/keys.yaml")
	if _, err := config.Load(""); err == nil {
		t.Error("missing keys file loaded without error")
	}
}
