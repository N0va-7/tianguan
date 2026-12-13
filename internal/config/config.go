package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Config mirrors docs/SPEC.md §8.1.
type Config struct {
	Server       ServerConfig              `json:"server"`
	DefaultModel ModelRef                  `json:"default_model"`
	Providers    map[string]ProviderConfig `json:"providers"`
	Intel        IntelConfig               `json:"intel"`
	Limits       LimitsConfig              `json:"limits"`
	SSH          SSHConfig                 `json:"ssh"`
}

type ServerConfig struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

type ModelRef struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

type ProviderConfig struct {
	Type    string `json:"type"` // anthropic|openai|google|openai-compatible
	BaseURL string `json:"base_url,omitempty"`
	APIKey  string `json:"api_key,omitempty"` // secret:// reference or empty
}

type IntelConfig struct {
	CacheTTLHours int                            `json:"cache_ttl_hours"`
	Providers     map[string]IntelProviderConfig `json:"providers"`
}

type IntelProviderConfig struct {
	APIKey  string `json:"api_key,omitempty"`
	BaseURL string `json:"base_url,omitempty"`
}

type LimitsConfig struct {
	MaxSteps           int `json:"max_steps"`
	SessionConcurrency int `json:"session_concurrency"`
	ToolOutputBytes    int `json:"tool_output_bytes"`
}

type SSHConfig struct {
	DialTimeoutS      int `json:"dial_timeout_s"`
	GlobalConcurrency int `json:"global_concurrency"`
}

// Defaults returns the out-of-box configuration.
func Defaults() Config {
	return Config{
		Server:       ServerConfig{Host: "127.0.0.1", Port: 7717},
		DefaultModel: ModelRef{},
		Providers:    map[string]ProviderConfig{},
		Intel: IntelConfig{
			CacheTTLHours: 24,
			Providers:     map[string]IntelProviderConfig{},
		},
		Limits: LimitsConfig{MaxSteps: 40, SessionConcurrency: 8, ToolOutputBytes: 51200},
		SSH:    SSHConfig{DialTimeoutS: 10, GlobalConcurrency: 10},
	}
}

// Load reads config.json, creating it with defaults when missing.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		cfg := Defaults()
		if werr := write(path, cfg); werr != nil {
			return cfg, werr
		}
		return cfg, nil
	}
	if err != nil {
		return Config{}, err
	}
	cfg := Defaults()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return cfg, nil
}

func write(path string, cfg Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

// rawMap loads config.json as a generic map for dotted-key access.
func rawMap(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string]any{}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return m, nil
}

// Get reads a dotted key ("server.port") from config.json.
func Get(path, dotted string) (any, error) {
	m, err := rawMap(path)
	if err != nil {
		return nil, err
	}
	var cur any = m
	for _, part := range strings.Split(dotted, ".") {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("key %q not found", dotted)
		}
		cur, ok = obj[part]
		if !ok {
			return nil, fmt.Errorf("key %q not found", dotted)
		}
	}
	return cur, nil
}

// Set writes a dotted key into config.json, creating intermediate objects.
// value is decoded as JSON when possible, otherwise kept as a string.
func Set(path, dotted string, value any) error {
	m, err := rawMap(path)
	if err != nil {
		return err
	}
	parts := strings.Split(dotted, ".")
	cur := m
	for i, part := range parts {
		if i == len(parts)-1 {
			cur[part] = value
			break
		}
		next, ok := cur[part].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[part] = next
		}
		cur = next
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}
