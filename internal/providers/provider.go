// Package providers defines the LLM provider abstraction and registry.
package providers

import (
	"context"
	"fmt"

	"github.com/jus-a-dev/aicli/pkg/types"
)

// Provider is the unified interface all LLM backends must implement.
type Provider interface {
	Name() string
	Models(ctx context.Context) ([]types.ModelInfo, error)
	Complete(ctx context.Context, req types.CompletionRequest) (*types.CompletionResponse, error)
	Stream(ctx context.Context, req types.CompletionRequest) (<-chan types.StreamEvent, error)
	Ping(ctx context.Context) error
	TokenCount(text string) int
	MaxContextLength() int
}

// Registry manages named providers.
type Registry struct {
	providers map[string]Provider
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry {
	return &Registry{providers: make(map[string]Provider)}
}

// Register adds a provider under the given name.
func (r *Registry) Register(name string, p Provider) {
	r.providers[name] = p
}

// Get returns the named provider or an error if not found.
func (r *Registry) Get(name string) (Provider, error) {
	p, ok := r.providers[name]
	if !ok {
		return nil, fmt.Errorf("providers: %q not registered (available: %v)", name, r.Names())
	}
	return p, nil
}

// Names returns all registered provider names.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.providers))
	for n := range r.providers {
		names = append(names, n)
	}
	return names
}
