package config

import (
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// KeyConfig is a scoped API key. Only the SHA-256 of the token is stored, so the keys file
// is not secret. HERALD_API_TOKEN stays a full-access key named "admin".
type KeyConfig struct {
	Name        string `yaml:"name"`
	TokenSHA256 string `yaml:"token_sha256"`
	// AllowRefs lists op:// prefixes the key may use, matched by whole segments:
	// "op://HomeLab/" (a vault), "op://HomeLab/Tesco/" (an item), "op://HomeLab/Tesco/token" (a field).
	AllowRefs []string `yaml:"allow_refs"`
	// Stacks the key may materialize for. Empty means just a stack named after the key.
	Stacks []string `yaml:"stacks"`
	// Can lists what the key may do: materialize, provision, rotate, admin.
	Can []string `yaml:"can"`
}

// Capabilities a key can be given. "admin" means everything, as HERALD_API_TOKEN.
var Capabilities = map[string]bool{"materialize": true, "provision": true, "rotate": true, "admin": true}

var (
	keyNameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	refSegment = regexp.MustCompile(`^[A-Za-z0-9_-]+$`) // same character set the env scanner accepts
)

// ParseRefPrefix splits an allow_refs entry into 1 to 3 path segments.
func ParseRefPrefix(p string) ([]string, error) {
	if !strings.HasPrefix(p, "op://") {
		return nil, fmt.Errorf("%q: must start with op://", p)
	}
	segs := strings.Split(strings.TrimSuffix(strings.TrimPrefix(p, "op://"), "/"), "/")
	if len(segs) < 1 || len(segs) > 3 {
		return nil, fmt.Errorf("%q: expected op://vault/, op://vault/item/ or op://vault/item/field", p)
	}
	for _, s := range segs {
		if !refSegment.MatchString(s) {
			return nil, fmt.Errorf("%q: segment %q may only use letters, digits, _ and -", p, s)
		}
	}
	return segs, nil
}

// LoadKeysFile reads a YAML file holding `keys: [...]`.
func LoadKeysFile(path string) ([]KeyConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f struct {
		Keys []KeyConfig `yaml:"keys"`
	}
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f.Keys, nil
}

// ValidateKeys checks every key, normalises hashes to lower case and fills default stacks.
func ValidateKeys(keys []KeyConfig) error {
	seen := map[string]bool{"admin": true} // reserved for HERALD_API_TOKEN
	hashes := map[string]string{}
	for i := range keys {
		k := &keys[i]
		if !keyNameRe.MatchString(k.Name) {
			return fmt.Errorf("key %d: name %q must be lower case letters, digits, _ or -", i+1, k.Name)
		}
		if seen[k.Name] {
			return fmt.Errorf("key %q: name used twice (\"admin\" is reserved)", k.Name)
		}
		seen[k.Name] = true
		k.TokenSHA256 = strings.ToLower(strings.TrimSpace(k.TokenSHA256))
		if b, err := hex.DecodeString(k.TokenSHA256); err != nil || len(b) != 32 {
			return fmt.Errorf("key %q: token_sha256 must be 64 hex characters", k.Name)
		}
		if other, dup := hashes[k.TokenSHA256]; dup {
			return fmt.Errorf("keys %q and %q have the same token", other, k.Name)
		}
		hashes[k.TokenSHA256] = k.Name
		if len(k.Can) == 0 {
			return fmt.Errorf("key %q: can must list at least one of materialize, provision, rotate, admin", k.Name)
		}
		admin := false
		for _, c := range k.Can {
			if !Capabilities[c] {
				return fmt.Errorf("key %q: unknown capability %q", k.Name, c)
			}
			admin = admin || c == "admin"
		}
		if !admin && len(k.AllowRefs) == 0 {
			return fmt.Errorf("key %q: allow_refs must list at least one op:// prefix", k.Name)
		}
		for _, p := range k.AllowRefs {
			if _, err := ParseRefPrefix(p); err != nil {
				return fmt.Errorf("key %q: %w", k.Name, err)
			}
		}
		if len(k.Stacks) == 0 {
			k.Stacks = []string{k.Name}
		}
		for _, s := range k.Stacks {
			if strings.TrimSpace(s) == "" {
				return fmt.Errorf("key %q: empty stack name", k.Name)
			}
		}
	}
	return nil
}
