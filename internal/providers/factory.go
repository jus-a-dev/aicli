// Package providers includes the factory for creating providers from config.
package providers

import (
	"fmt"

	"github.com/jus-a-dev/aicli/internal/config"
	"github.com/jus-a-dev/aicli/internal/providers/anthropic"
	"github.com/jus-a-dev/aicli/internal/providers/ollama"
	oai "github.com/jus-a-dev/aicli/internal/providers/openai"
)

// BuildRegistry creates a Registry populated from the given config.
func BuildRegistry(cfg *config.Config) (*Registry, error) {
	reg := NewRegistry()

	for name, opts := range cfg.Providers {
		p, err := buildProvider(name, opts)
		if err != nil {
			return nil, fmt.Errorf("providers: build %q: %w", name, err)
		}
		reg.Register(name, p)
	}
	return reg, nil
}

// Build creates a single provider from its config options.
func Build(name string, opts config.ProviderOptions) (Provider, error) {
	return buildProvider(name, opts)
}

func buildProvider(name string, opts config.ProviderOptions) (Provider, error) {
	switch name {
	case "openai":
		return oai.New("openai", opts.APIKey, opts.BaseURL, opts.Model), nil
	case "anthropic":
		return anthropic.New(opts.APIKey, opts.Model), nil
	case "ollama":
		return ollama.New(opts.BaseURL, opts.Model), nil
	case "openrouter":
		// OpenRouter uses OpenAI-compatible API
		baseURL := opts.BaseURL
		if baseURL == "" {
			baseURL = "https://openrouter.ai/api/v1"
		}
		return oai.New("openrouter", opts.APIKey, baseURL, opts.Model), nil
	case "gemini":
		// Gemini uses OpenAI-compatible endpoint via Google AI Studio
		baseURL := "https://generativelanguage.googleapis.com/v1beta/openai"
		return oai.New("gemini", opts.APIKey, baseURL, opts.Model), nil
	default:
		// Generic OpenAI-compatible
		if opts.BaseURL != "" {
			return oai.New(name, opts.APIKey, opts.BaseURL, opts.Model), nil
		}
		return nil, fmt.Errorf("unknown provider %q (set base_url for OpenAI-compatible providers)", name)
	}
}
