package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// keyEntry is how a key is written to the keys file (empty lists left out).
type keyEntry struct {
	Name        string   `yaml:"name"`
	TokenSHA256 string   `yaml:"token_sha256"`
	AllowRefs   []string `yaml:"allow_refs,omitempty,flow"`
	Stacks      []string `yaml:"stacks,omitempty,flow"`
	Can         []string `yaml:"can,flow"`
}

// FormatKey renders one key as an entry of the `keys:` list.
func FormatKey(k KeyConfig) (string, error) {
	out, err := yaml.Marshal([]keyEntry{{k.Name, k.TokenSHA256, k.AllowRefs, k.Stacks, k.Can}})
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		b.WriteString("  " + line + "\n")
	}
	return b.String(), nil
}

// CheckNewKey reports whether k could be added to the keys file at path (which may not exist yet).
func CheckNewKey(path string, k KeyConfig) error {
	_, _, err := appendedKeysFile(path, k)
	return err
}

// AppendKey adds k to the end of the keys file, creating the file if needed. Existing text,
// comments included, is kept. The result is parsed and validated before it replaces the file.
func AppendKey(path string, k KeyConfig) error {
	content, mode, err := appendedKeysFile(path, k)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".keys-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func appendedKeysFile(path string, k KeyConfig) (string, fs.FileMode, error) {
	mode := fs.FileMode(0o644)
	old, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		old = nil
	case err != nil:
		return "", 0, err
	default:
		if st, err := os.Stat(path); err == nil {
			mode = st.Mode().Perm()
		}
	}
	existing, err := parseKeys(old)
	if err != nil {
		return "", 0, fmt.Errorf("%s: %w", path, err)
	}
	if err := ValidateKeys(append(cloneKeys(existing), k)); err != nil {
		return "", 0, err
	}
	entry, err := FormatKey(k)
	if err != nil {
		return "", 0, err
	}
	content := string(old)
	if strings.TrimSpace(content) == "" {
		content = "# Herald scoped API keys: token hashes only, no secrets. See docs/api.md.\nkeys:\n"
	} else if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += entry
	// Appending only works when `keys:` is the file's last top-level entry; make sure it landed there.
	got, err := parseKeys([]byte(content))
	if err != nil || len(got) != len(existing)+1 || got[len(got)-1].Name != k.Name {
		return "", 0, fmt.Errorf("%s: can't append safely (is `keys:` the last section of the file?) — add the entry by hand:\n%s", path, entry)
	}
	return content, mode, nil
}

func parseKeys(data []byte) ([]KeyConfig, error) {
	var f struct {
		Keys []KeyConfig `yaml:"keys"`
	}
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	return f.Keys, nil
}

func cloneKeys(keys []KeyConfig) []KeyConfig {
	out := make([]KeyConfig, len(keys))
	copy(out, keys)
	return out
}
