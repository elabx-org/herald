package config

import (
	"fmt"
	"os"
	"strconv"

	"gopkg.in/yaml.v3"
)

type Config struct {
	APIToken string `yaml:"-"` // from HERALD_API_TOKEN env; a full-access key named "admin"

	// Scoped API keys (see keys.go), from `keys:` here and/or the file in HERALD_KEYS_FILE.
	Keys []KeyConfig `yaml:"keys"`

	Server struct {
		Host string `yaml:"host"`
		Port int    `yaml:"port"`
	} `yaml:"server"`

	Providers []ProviderConfig `yaml:"providers"`

	Komodo struct {
		URL       string `yaml:"url"`
		APIKey    string `yaml:"api_key"`
		APISecret string `yaml:"api_secret"`
	} `yaml:"komodo"`

	Cache struct {
		DefaultPolicy string `yaml:"default_policy"`
		DefaultTTL    int    `yaml:"default_ttl"`
		EncryptionKey string `yaml:"encryption_key"`
		DataPath      string `yaml:"data_path"`
	} `yaml:"cache"`

	Audit struct {
		Enabled       bool   `yaml:"enabled"`
		Path          string `yaml:"path"`
		RetentionDays int    `yaml:"retention_days"`
	} `yaml:"audit"`

	Alerts struct {
		TokenExpiryWarningDays int `yaml:"token_expiry_warning_days"`
	} `yaml:"alerts"`
}

type ProviderConfig struct {
	Name     string `yaml:"name"`
	Type     string `yaml:"type"`
	URL      string `yaml:"url"`
	Token    string `yaml:"token"`
	Priority int    `yaml:"priority"`
}

func Load(path string) (*Config, error) {
	cfg := &Config{}

	// Defaults
	cfg.Server.Host = "0.0.0.0"
	cfg.Server.Port = 8765
	cfg.Cache.DefaultPolicy = "memory"
	cfg.Cache.DefaultTTL = 300
	cfg.Cache.DataPath = "/data/cache.db"
	cfg.Audit.RetentionDays = 30
	cfg.Alerts.TokenExpiryWarningDays = 7

	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if err := yaml.Unmarshal(data, cfg); err != nil {
			return nil, err
		}
	}

	// Env overrides
	if v := os.Getenv("HERALD_API_TOKEN"); v != "" {
		cfg.APIToken = v
	}
	if v := os.Getenv("OP_CONNECT_TOKEN"); v != "" {
		for i := range cfg.Providers {
			if cfg.Providers[i].Type == "connect_server" {
				cfg.Providers[i].Token = v
			}
		}
	}
	if v := os.Getenv("OP_SERVICE_ACCOUNT_TOKEN"); v != "" {
		found := false
		for i := range cfg.Providers {
			if cfg.Providers[i].Type == "service_account" {
				cfg.Providers[i].Token = v
				found = true
			}
		}
		// Auto-create a default service account provider if none configured
		if !found {
			cfg.Providers = append(cfg.Providers, ProviderConfig{
				Name:     "1password",
				Type:     "service_account",
				Token:    v,
				Priority: 1,
			})
		}
	}
	if v := os.Getenv("KOMODO_URL"); v != "" {
		cfg.Komodo.URL = v
	}
	if url := os.Getenv("OP_CONNECT_SERVER_URL"); url != "" {
		found := false
		for i := range cfg.Providers {
			if cfg.Providers[i].Type == "connect_server" {
				cfg.Providers[i].URL = url
				found = true
			}
		}
		if !found {
			if t := os.Getenv("OP_CONNECT_TOKEN"); t != "" {
				cfg.Providers = append([]ProviderConfig{{
					Name:     "1password-connect",
					Type:     "connect_server",
					URL:      url,
					Token:    t,
					Priority: 0,
				}}, cfg.Providers...)
			}
		}
	}
	if v := os.Getenv("KOMODO_API_KEY"); v != "" {
		cfg.Komodo.APIKey = v
	}
	if v := os.Getenv("KOMODO_API_SECRET"); v != "" {
		cfg.Komodo.APISecret = v
	}
	if v := os.Getenv("HERALD_CACHE_KEY"); v != "" {
		cfg.Cache.EncryptionKey = v
	}
	if v := os.Getenv("HERALD_CACHE_DATA_PATH"); v != "" {
		cfg.Cache.DataPath = v
	}
	if v := os.Getenv("HERALD_AUDIT_ENABLED"); v != "" {
		cfg.Audit.Enabled = v == "true" || v == "1"
	}
	if v := os.Getenv("HERALD_AUDIT_PATH"); v != "" {
		cfg.Audit.Path = v
	}
	if v := os.Getenv("HERALD_AUDIT_RETENTION_DAYS"); v != "" {
		if d, err := strconv.Atoi(v); err == nil {
			cfg.Audit.RetentionDays = d
		}
	}
	if v := os.Getenv("HERALD_KEYS_FILE"); v != "" {
		keys, err := LoadKeysFile(v)
		if err != nil {
			return nil, fmt.Errorf("HERALD_KEYS_FILE: %w", err)
		}
		cfg.Keys = append(cfg.Keys, keys...)
	}
	if err := ValidateKeys(cfg.Keys); err != nil {
		return nil, err
	}

	return cfg, nil
}
