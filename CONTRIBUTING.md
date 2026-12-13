# Contributing to aicli

Thank you for your interest in contributing! This guide will help you get started.

## Development Setup

### Prerequisites

- Go 1.26+
- Git

### Clone and build

```bash
git clone https://github.com/jus-a-dev/aicli.git
cd aicli
make build        # builds dist/aicli
make test         # runs all tests
make lint         # runs go vet + staticcheck
```

### Running locally

```bash
# Initialize config
aicli init --provider openrouter

# Set your API key
export OPENROUTER_API_KEY=sk-...

# Make sure Go-installed binaries are on PATH
export PATH="$PATH:$(go env GOPATH)/bin"

# Start the TUI
aicli
```

## Project Structure

```
cmd/aicli/          # Entry point (main.go)
internal/
  agent/            # Autonomous agent loop
  chat/             # Conversation management
  cli/              # Bubble Tea TUI
  config/           # Config loading (TOML + env vars)
  editing/          # File editing + checkpointing
  git/              # Git integration
  providers/        # LLM provider abstraction
    openai/         # OpenAI + OpenAI-compatible
    anthropic/      # Anthropic Claude
    ollama/         # Ollama local models
  tools/            # Built-in agent tools
pkg/
  types/            # Shared public types
```

## Making Changes

1. **Fork** the repository
2. **Create a branch**: `git checkout -b feat/your-feature`
3. **Write tests** for your changes
4. **Run tests**: `make test`
5. **Run lint**: `make lint`
6. **Commit** with a clear message (see below)
7. **Open a PR** against `main`

## Commit Message Format

```
type(scope): short description

Optional longer explanation.
```

Types: `feat`, `fix`, `docs`, `refactor`, `test`, `chore`

Examples:
- `feat(providers): add Google Gemini provider`
- `fix(editing): handle new file creation in whole-file strategy`
- `docs(readme): add Ollama setup instructions`

## Adding a New LLM Provider

1. Create `internal/providers/<name>/<name>.go`
2. Implement the `providers.Provider` interface
3. Register it in `internal/providers/factory.go`
4. Add config defaults in `internal/config/config.go`
5. Add tests in `internal/providers/<name>/<name>_test.go`
6. Document in README

## Adding a New Built-in Tool

1. Add your tool function to `internal/tools/tools.go` following the existing pattern:
   - Define the `types.Tool` schema
   - Write the `Handler` function
   - Register via `r.register()`
2. Add tests in `internal/tools/tools_test.go`

## Code Style

- Follow standard Go conventions (`gofmt`, `go vet`)
- No external linter config required beyond `go vet`
- Comments on all exported types and functions
- Table-driven tests preferred

## Opening Issues

- **Bug reports**: include OS, Go version, aicli version, steps to reproduce
- **Feature requests**: describe the use case, not just the solution
- **Questions**: use GitHub Discussions, not Issues

## License

By contributing, you agree your contributions are licensed under Apache 2.0.
