package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jus-a-dev/aicli/internal/config"
)

func TestDefaults(t *testing.T) {
	cfg := config.Defaults()
	if cfg.Provider.Default != "openai" {
		t.Errorf("expected default provider openai, got %s", cfg.Provider.Default)
	}
	if _, ok := cfg.Providers["openai"]; !ok {
		t.Error("expected openai in providers")
	}
	if _, ok := cfg.Providers["ollama"]; !ok {
		t.Error("expected ollama in providers")
	}
}

func TestLoadMissingFile(t *testing.T) {
	// Loading should succeed even when no config file exists.
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() returned unexpected error: %v", err)
	}
	if cfg == nil {
		t.Fatal("Load() returned nil config")
	}
}

func TestEnvOverride(t *testing.T) {
	t.Setenv("AICLI_PROVIDER", "anthropic")
	t.Setenv("OPENAI_API_KEY", "test-key-123")

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider.Default != "anthropic" {
		t.Errorf("expected provider anthropic, got %s", cfg.Provider.Default)
	}
	if cfg.Providers["openai"].APIKey != "test-key-123" {
		t.Errorf("expected API key override, got %s", cfg.Providers["openai"].APIKey)
	}
}

func TestProjectConfig(t *testing.T) {
	// Create a temp project dir with .aicli/config.toml
	dir := t.TempDir()
	aicliDir := filepath.Join(dir, ".aicli")
	if err := os.MkdirAll(aicliDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgContent := `
[provider]
default = "ollama"

[providers.ollama]
model = "llama3.3"
`
	if err := os.WriteFile(filepath.Join(aicliDir, "config.toml"), []byte(cfgContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// Change to the temp dir so findProjectConfig finds it.
	origDir, _ := os.Getwd()
	defer os.Chdir(origDir)
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider.Default != "ollama" {
		t.Errorf("expected provider ollama from project config, got %s", cfg.Provider.Default)
	}
	if cfg.Providers["ollama"].Model != "llama3.3" {
		t.Errorf("expected model llama3.3, got %s", cfg.Providers["ollama"].Model)
	}
}

func TestActiveProvider(t *testing.T) {
	cfg := config.Defaults()
	name, opts, err := cfg.ActiveProvider()
	if err != nil {
		t.Fatal(err)
	}
	if name != "openai" {
		t.Errorf("expected openai, got %s", name)
	}
	if opts.Model == "" {
		t.Error("expected non-empty model")
	}
}

func TestActiveProviderMissing(t *testing.T) {
	cfg := config.Defaults()
	cfg.Provider.Default = "nonexistent"
	_, _, err := cfg.ActiveProvider()
	if err == nil {
		t.Error("expected error for missing provider")
	}
}
