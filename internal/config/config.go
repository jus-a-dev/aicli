// Package config handles loading and validating aicli configuration.
package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// Config is the root configuration structure.
type Config struct {
	Provider  ProviderConfig             `toml:"provider"`
	Providers map[string]ProviderOptions `toml:"providers"`
	UI        UIConfig                   `toml:"ui"`
	Agent     AgentConfig                `toml:"agent"`
	Editing   EditingConfig              `toml:"editing"`
	Memory    MemoryConfig               `toml:"memory"`
	Security  SecurityConfig             `toml:"security"`
	Telemetry TelemetryConfig            `toml:"telemetry"`
}

// ProviderConfig holds the active provider selection.
type ProviderConfig struct {
	Default string `toml:"default"`
}

// ProviderOptions are per-provider settings.
type ProviderOptions struct {
	APIKey      string  `toml:"api_key"` // also read from env
	BaseURL     string  `toml:"base_url"`
	Model       string  `toml:"model"`
	MaxTokens   int     `toml:"max_tokens"`
	Temperature float64 `toml:"temperature"`
	Timeout     int     `toml:"timeout_seconds"`
}

// UIConfig controls terminal interface behaviour.
type UIConfig struct {
	Theme       string `toml:"theme"`        // "dark" | "light" | "auto"
	StreamDelay int    `toml:"stream_delay"` // ms between token renders (0 = immediate)
	ShowCost    bool   `toml:"show_cost"`
	ShowTokens  bool   `toml:"show_tokens"`
	CompactMode bool   `toml:"compact_mode"`
}

// AgentConfig controls autonomous agent behaviour.
type AgentConfig struct {
	AutoApprove      bool    `toml:"auto_approve"`
	MaxIterations    int     `toml:"max_iterations"`
	MaxCostUSD       float64 `toml:"max_cost_usd"`
	ConfirmDangerous bool    `toml:"confirm_dangerous"`
}

// EditingConfig controls file editing behaviour.
type EditingConfig struct {
	AutoCommit   bool  `toml:"auto_commit"`
	DiffPreview  bool  `toml:"diff_preview"`
	BackupOnEdit bool  `toml:"backup_on_edit"`
	MaxFileBytes int64 `toml:"max_file_bytes"`
}

// MemoryConfig controls the memory subsystem.
type MemoryConfig struct {
	SessionDB     string `toml:"session_db"`     // path to SQLite file
	ProjectMemory string `toml:"project_memory"` // filename, default AICLI.md
	UserMemory    string `toml:"user_memory"`    // path to user memory file
}

// SecurityConfig controls security settings.
type SecurityConfig struct {
	ScanSecrets     bool     `toml:"scan_secrets"`
	AuditLog        string   `toml:"audit_log"`        // path; empty = disabled
	AllowedCommands []string `toml:"allowed_commands"` // empty = allow all
	BlockedCommands []string `toml:"blocked_commands"`
}

// TelemetryConfig controls optional telemetry (opt-in only).
type TelemetryConfig struct {
	Enabled bool `toml:"enabled"`
}

// Defaults returns a Config with sensible defaults applied.
func Defaults() *Config {
	return &Config{
		Provider: ProviderConfig{Default: "openai"},
		Providers: map[string]ProviderOptions{
			"openai": {
				Model:       "gpt-4o",
				MaxTokens:   4096,
				Temperature: 0.2,
				Timeout:     120,
			},
			"anthropic": {
				Model:       "claude-sonnet-4-5",
				MaxTokens:   4096,
				Temperature: 0.2,
				Timeout:     120,
			},
			"ollama": {
				BaseURL:     "http://localhost:11434",
				Model:       "llama3.2",
				MaxTokens:   4096,
				Temperature: 0.2,
				Timeout:     300,
			},
			"openrouter": {
				BaseURL:     "https://openrouter.ai/api/v1",
				Model:       "anthropic/claude-sonnet-4-5",
				MaxTokens:   4096,
				Temperature: 0.2,
				Timeout:     120,
			},
			"gemini": {
				BaseURL:     "https://generativelanguage.googleapis.com/v1beta/openai",
				Model:       "gemini-2.5-flash",
				MaxTokens:   4096,
				Temperature: 0.2,
				Timeout:     120,
			},
		},
		UI: UIConfig{
			Theme:      "auto",
			ShowCost:   true,
			ShowTokens: true,
		},
		Agent: AgentConfig{
			MaxIterations:    50,
			MaxCostUSD:       5.0,
			ConfirmDangerous: true,
		},
		Editing: EditingConfig{
			DiffPreview:  true,
			BackupOnEdit: true,
			MaxFileBytes: 1 << 20, // 1 MB
		},
		Memory: MemoryConfig{
			ProjectMemory: "AICLI.md",
		},
		Security: SecurityConfig{
			ScanSecrets: true,
		},
	}
}

// Load reads config from the standard layered locations and returns the merged result.
// Priority (highest last): defaults → system → user → project → env vars
func Load() (*Config, error) {
	cfg := Defaults()

	// System config
	if err := loadFile(cfg, "/etc/aicli/config.toml"); err != nil {
		return nil, err
	}

	// User config
	if userCfgDir, err := os.UserConfigDir(); err == nil {
		if err := loadFile(cfg, filepath.Join(userCfgDir, "aicli", "config.toml")); err != nil {
			return nil, err
		}
	}

	// Project config (walk up from cwd to find .aicli/config.toml)
	if projectPath, found := findProjectConfig(); found {
		if err := loadFile(cfg, projectPath); err != nil {
			return nil, err
		}
	}

	// Environment variable overrides
	applyEnvOverrides(cfg)

	return cfg, nil
}

// loadFile merges a TOML config file into cfg. Missing files are silently skipped.
func loadFile(cfg *Config, path string) error {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	}
	if _, err := toml.DecodeFile(path, cfg); err != nil {
		return fmt.Errorf("config: parsing %s: %w", path, err)
	}
	return nil
}

// findProjectConfig walks up the directory tree looking for .aicli/config.toml.
func findProjectConfig() (string, bool) {
	dir, err := os.Getwd()
	if err != nil {
		return "", false
	}
	for {
		candidate := filepath.Join(dir, ".aicli", "config.toml")
		if _, err := os.Stat(candidate); err == nil {
			return candidate, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", false
}

// applyEnvOverrides reads well-known environment variables into cfg.
func applyEnvOverrides(cfg *Config) {
	envMap := map[string]func(string){
		"AICLI_PROVIDER":     func(v string) { cfg.Provider.Default = v },
		"OPENAI_API_KEY":     func(v string) { setProviderKey(cfg, "openai", v) },
		"ANTHROPIC_API_KEY":  func(v string) { setProviderKey(cfg, "anthropic", v) },
		"GEMINI_API_KEY":     func(v string) { setProviderKey(cfg, "gemini", v) },
		"OPENROUTER_API_KEY": func(v string) { setProviderKey(cfg, "openrouter", v) },
		"AICLI_MODEL":        func(v string) { setActiveModel(cfg, v) },
		"AICLI_AUTO_APPROVE": func(v string) { cfg.Agent.AutoApprove = v == "1" || v == "true" },
	}
	for env, setter := range envMap {
		if v := os.Getenv(env); v != "" {
			setter(v)
		}
	}
}

func setProviderKey(cfg *Config, name, key string) {
	if opts, ok := cfg.Providers[name]; ok {
		opts.APIKey = key
		cfg.Providers[name] = opts
	} else {
		cfg.Providers[name] = ProviderOptions{APIKey: key}
	}
}

func setActiveModel(cfg *Config, model string) {
	if opts, ok := cfg.Providers[cfg.Provider.Default]; ok {
		opts.Model = model
		cfg.Providers[cfg.Provider.Default] = opts
	}
}

// SetActiveModel changes the model of the active provider.
func (c *Config) SetActiveModel(model string) { setActiveModel(c, model) }

// ActiveProvider returns the ProviderOptions for the currently selected provider.
func (c *Config) ActiveProvider() (string, ProviderOptions, error) {
	name := c.Provider.Default
	opts, ok := c.Providers[name]
	if !ok {
		return "", ProviderOptions{}, fmt.Errorf("config: no provider config for %q", name)
	}
	return name, opts, nil
}
