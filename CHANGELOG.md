# Changelog

All notable changes to aicli are documented here.

Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/)  
Versioning: [Semantic Versioning](https://semver.org/spec/v2.0.0.html)

---

## [Unreleased]

### Added
- `edit_file` tool: exact SEARCH/REPLACE edits that must match once.
- y/n approval prompt in the TUI before `write_file`, `edit_file` and `run_command`.
- `/commit` commits only the files the agent changed; `/model` switches models mid-session.
- Agent tests (scripted provider), checkpoint tests, Anthropic and Ollama request tests.

### Fixed
- TUI chat replies now actually stream into the conversation view.
- `/agent` progress is shown instead of being discarded.
- Checkpoints are created before every agent edit, so `/undo` works; empty files are no longer deleted on restore.
- Anthropic tool calls use `tool_use` / `tool_result` blocks; Ollama receives tool definitions and returns tool calls.
- CI: Go version read from `go.mod`, golangci-lint v2 config, GoReleaser no longer pushes to a missing Homebrew tap.

### Removed
- Unused dependencies (cobra, keyring, sqlite, tiktoken-go).

## [0.1.0] — 2026-07-08

### Initial MVP release

#### Added
- **Multi-provider LLM support**: OpenAI (GPT-4o, o3), Anthropic (Claude Sonnet/Opus/Haiku), Ollama (local models), Google Gemini, OpenRouter
- **Interactive TUI**: Bubble Tea-powered chat interface with streaming responses
- **File editing engine**: whole-file and search-replace strategies with atomic writes
- **Checkpoint system**: create/restore/list snapshots for safe undo of AI edits
- **Built-in agent tools**: `read_file`, `write_file`, `list_directory`, `search_files`, `run_command`, `web_fetch`
- **Git integration**: status, diff, add, commit support
- **Agent engine**: autonomous plan→execute→reflect loop with human-in-the-loop approval
- **Layered config**: TOML config with env var overrides, per-project `.aicli/config.toml`
- **CLI commands**: `aicli`, `aicli chat`, `aicli ask`, `aicli agent`, `aicli init`, `aicli version`, `aicli providers`
- **Slash commands**: `/add`, `/drop`, `/clear`, `/undo`, `/diff`, `/commit`, `/tokens`, `/agent`, `/help`
- Single Go binary — no runtime dependencies

[0.1.0]: https://github.com/jus-a-dev/aicli/releases/tag/v0.1.0
