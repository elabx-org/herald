package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elabx-org/herald/internal/config"
	"github.com/elabx-org/herald/internal/provisioner"
)

type fakeProv struct {
	got   []provisioner.ProvisionRequest
	err   error
	calls int
}

func (f *fakeProv) Provision(_ context.Context, req provisioner.ProvisionRequest) (provisioner.ProvisionResult, error) {
	f.calls++
	f.got = append(f.got, req)
	if f.err != nil {
		return provisioner.ProvisionResult{}, f.err
	}
	return provisioner.ProvisionResult{Refs: map[string]string{"password": fmt.Sprintf("op://%s/%s/password", req.Vault, req.Item)}}, nil
}

func run(t *testing.T, p *fakeProv, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := runNewKey(args, &out, &errb, func() (provisioner.Provisionable, error) {
		if p == nil {
			return nil, errors.New("not configured")
		}
		return p, nil
	})
	return code, out.String(), errb.String()
}

func TestNewKeyCreatesItemAndKeysFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.yaml")
	p := &fakeProv{}
	code, out, errs := run(t, p, "grocassist", "--vault", "HomeLab", "--item", "grocassist-herald-key",
		"--allow", "op://HomeLab/Tesco/token", "--keys-file", path)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	if p.calls != 1 {
		t.Fatalf("provision calls = %d", p.calls)
	}
	req := p.got[0]
	if !req.CreateOnly || req.Vault != "HomeLab" || req.Item != "grocassist-herald-key" {
		t.Fatalf("bad request: %+v", req)
	}
	f := req.Fields["password"]
	token := f.Value
	if !f.Concealed || !strings.HasPrefix(token, "hk_") || len(token) < 40 {
		t.Fatalf("bad token field (concealed=%v len=%d)", f.Concealed, len(token))
	}
	if strings.Contains(out, token) || strings.Contains(errs, token) {
		t.Fatal("token printed")
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), token) {
		t.Fatal("token written to keys file")
	}
	keys, err := config.LoadKeysFile(path)
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys file: %v %v", keys, err)
	}
	sum := sha256.Sum256([]byte(token))
	k := keys[0]
	if k.Name != "grocassist" || k.TokenSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("bad key: %+v", k)
	}
	if len(k.Can) != 1 || k.Can[0] != "materialize" || len(k.AllowRefs) != 1 || k.AllowRefs[0] != "op://HomeLab/Tesco/token" {
		t.Fatalf("bad scope: %+v", k)
	}
	if err := config.ValidateKeys(keys); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "op://HomeLab/grocassist-herald-key/password") {
		t.Fatalf("output lacks ref: %s", out)
	}
}

func TestNewKeyAppendsKeepingComments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.yaml")
	first := "# my keys\nkeys:\n  # the old one\n  - name: old\n    token_sha256: " + strings.Repeat("a", 64) + "\n    allow_refs: [\"op://HomeLab/\"]\n    can: [materialize]\n"
	os.WriteFile(path, []byte(first), 0o600)
	code, _, errs := run(t, &fakeProv{}, "new", "--vault", "V", "--item", "I", "--allow", "op://V/I/", "--can", "materialize,rotate", "--stacks", "a,b", "--keys-file", path)
	if code != 0 {
		t.Fatal(errs)
	}
	data, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(data), first) {
		t.Fatalf("existing text changed:\n%s", data)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode changed: %v", st.Mode())
	}
	keys, _ := config.LoadKeysFile(path)
	if len(keys) != 2 || keys[1].Name != "new" || len(keys[1].Stacks) != 2 || len(keys[1].Can) != 2 {
		t.Fatalf("keys: %+v", keys)
	}
}

func TestNewKeyRefusesBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "keys.yaml")
	os.WriteFile(existing, []byte("keys:\n  - name: dup\n    token_sha256: "+strings.Repeat("b", 64)+"\n    allow_refs: [\"op://V/\"]\n    can: [materialize]\n"), 0o644)
	trailing := filepath.Join(dir, "trailing.yaml")
	os.WriteFile(trailing, []byte("keys: []\nother: 1\n"), 0o644)

	cases := []struct {
		name string
		args []string
	}{
		{"no args", nil},
		{"flag first", []string{"--vault", "V"}},
		{"no vault", []string{"x", "--item", "I", "--allow", "op://V/"}},
		{"no allow", []string{"x", "--vault", "V", "--item", "I", "--keys-file", filepath.Join(dir, "n.yaml")}},
		{"bad ref", []string{"x", "--vault", "V", "--item", "I", "--allow", "HomeLab/x", "--keys-file", filepath.Join(dir, "n.yaml")}},
		{"bad cap", []string{"x", "--vault", "V", "--item", "I", "--allow", "op://V/", "--can", "write", "--keys-file", filepath.Join(dir, "n.yaml")}},
		{"admin name", []string{"admin", "--vault", "V", "--item", "I", "--allow", "op://V/", "--keys-file", filepath.Join(dir, "n.yaml")}},
		{"duplicate name", []string{"dup", "--vault", "V", "--item", "I", "--allow", "op://V/", "--keys-file", existing}},
		{"keys not last", []string{"x", "--vault", "V", "--item", "I", "--allow", "op://V/", "--keys-file", trailing}},
		{"extra arg", []string{"x", "--vault", "V", "--item", "I", "--allow", "op://V/", "stray"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &fakeProv{}
			if code, _, _ := run(t, p, c.args...); code == 0 {
				t.Fatal("expected failure")
			}
			if p.calls != 0 {
				t.Fatal("1Password was written before validation failed")
			}
		})
	}
	if _, err := os.Stat(filepath.Join(dir, "n.yaml")); err == nil {
		t.Fatal("keys file created on failure")
	}
}

func TestNewKeyProvisionFailureLeavesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys.yaml")
	for _, perr := range []error{fmt.Errorf("op://V/I: %w", provisioner.ErrItemExists), errors.New("connect down")} {
		code, out, errs := run(t, &fakeProv{err: perr}, "x", "--vault", "V", "--item", "I", "--allow", "op://V/", "--keys-file", path)
		if code == 0 || out != "" || !strings.Contains(errs, "nothing was changed") {
			t.Fatalf("code=%d out=%q err=%q", code, out, errs)
		}
		if _, err := os.Stat(path); err == nil {
			t.Fatal("keys file written")
		}
	}
	if code, _, errs := run(t, nil, "x", "--vault", "V", "--item", "I", "--allow", "op://V/", "--keys-file", path); code == 0 || !strings.Contains(errs, "isn't configured") {
		t.Fatalf("no provisioner: %d %s", code, errs)
	}
}
