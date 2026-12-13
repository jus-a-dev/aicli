package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jus-a-dev/aicli/internal/chat"
	"github.com/jus-a-dev/aicli/internal/cli"
	"github.com/jus-a-dev/aicli/internal/config"
	"github.com/jus-a-dev/aicli/internal/providers"
	"github.com/jus-a-dev/aicli/pkg/types"
)

// Version is set at build time with -ldflags.
var Version = "dev"

func main() {
	global := flag.NewFlagSet("aicli", flag.ContinueOnError)
	global.SetOutput(os.Stderr)
	provider := global.String("provider", "", "override provider")
	model := global.String("model", "", "override model")
	help := global.Bool("help", false, "show help")
	version := global.Bool("version", false, "print version")
	if err := global.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}

	args := global.Args()
	if *help {
		printHelp()
		return
	}
	if *version {
		fmt.Println(Version)
		return
	}

	if len(args) > 0 {
		switch args[0] {
		case "init":
			if err := runInit(args[1:]); err != nil {
				fatal(err)
			}
			return
		case "ask":
			if err := runAsk(args[1:], *provider, *model); err != nil {
				fatal(err)
			}
			return
		case "providers":
			if err := runProviders(args[1:], *provider, *model); err != nil {
				fatal(err)
			}
			return
		case "version":
			fmt.Println(Version)
			return
		}
	}

	cfg, err := config.Load()
	if err != nil {
		fatal(err)
	}
	applyOverrides(cfg, *provider, *model)

	reg, err := providers.BuildRegistry(cfg)
	if err != nil {
		fatal(err)
	}
	name, _, err := cfg.ActiveProvider()
	if err != nil {
		fatal(err)
	}
	providerImpl, err := reg.Get(name)
	if err != nil {
		fatal(err)
	}

	modelUI := cli.New(cfg, providerImpl)
	prog := tea.NewProgram(modelUI, tea.WithAltScreen())
	if _, err := prog.Run(); err != nil {
		fatal(err)
	}
}

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	provider := fs.String("provider", "openrouter", "provider to make active")
	model := fs.String("model", "", "default model for the active provider")
	global := fs.Bool("global", false, "write user config instead of project config")
	force := fs.Bool("force", false, "overwrite an existing config")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, path, err := initConfigPath(*global)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil && !*force {
		return fmt.Errorf("%s already exists (use --force to overwrite)", path)
	}

	applyInitDefaults(cfg, *provider, *model)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(renderConfig(cfg)), 0o644); err != nil {
		return err
	}

	fmt.Printf("wrote %s\n", path)
	fmt.Println("next:")
	fmt.Println("  export OPENROUTER_API_KEY=...")
	fmt.Println("  aicli ask \"say hello in one sentence\"")
	return nil
}

func runAsk(args []string, providerOverride, modelOverride string) error {
	if len(args) == 0 {
		return errors.New("ask requires a prompt")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	applyOverrides(cfg, providerOverride, modelOverride)
	reg, err := providers.BuildRegistry(cfg)
	if err != nil {
		return err
	}
	name, _, err := cfg.ActiveProvider()
	if err != nil {
		return err
	}
	p, err := reg.Get(name)
	if err != nil {
		return err
	}

	opts := mustActiveProvider(cfg)
	session := chat.NewSession(
		fmt.Sprintf("ask-%d", time.Now().UnixNano()),
		p,
		opts.MaxTokens,
		opts.Temperature,
	)
	session.AddMessage(types.Message{Role: types.RoleUser, Content: strings.Join(args, " ")})

	resp, err := session.Complete(context.Background())
	if err != nil {
		return err
	}
	if resp.Message.Content != "" {
		fmt.Println(resp.Message.Content)
	}
	if len(resp.Message.ToolCalls) > 0 {
		fmt.Printf("\n[%d tool call(s) returned]\n", len(resp.Message.ToolCalls))
	}
	return nil
}

func runProviders(args []string, providerOverride, modelOverride string) error {
	_ = args
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	applyOverrides(cfg, providerOverride, modelOverride)
	fmt.Printf("default: %s\n", cfg.Provider.Default)
	for name, opts := range cfg.Providers {
		env := providerEnv(name)
		model := opts.Model
		if model == "" {
			model = "(unset)"
		}
		fmt.Printf("- %s\tmodel=%s\tenv=%s\n", name, model, env)
	}
	return nil
}

func applyOverrides(cfg *config.Config, provider, model string) {
	if provider != "" {
		cfg.Provider.Default = provider
	}
	if model == "" {
		return
	}
	if opts, ok := cfg.Providers[cfg.Provider.Default]; ok {
		opts.Model = model
		cfg.Providers[cfg.Provider.Default] = opts
		return
	}
	cfg.Providers[cfg.Provider.Default] = config.ProviderOptions{Model: model}
}

func applyInitDefaults(cfg *config.Config, provider, model string) {
	cfg.Provider.Default = provider
	if model != "" {
		if opts, ok := cfg.Providers[provider]; ok {
			opts.Model = model
			cfg.Providers[provider] = opts
		} else {
			cfg.Providers[provider] = config.ProviderOptions{Model: model}
		}
	}
}

func initConfigPath(global bool) (*config.Config, string, error) {
	cfg := config.Defaults()
	if global {
		dir, err := os.UserConfigDir()
		if err != nil {
			return nil, "", err
		}
		return cfg, filepath.Join(dir, "aicli", "config.toml"), nil
	}
	return cfg, filepath.Join(".aicli", "config.toml"), nil
}

func renderConfig(cfg *config.Config) string {
	var b strings.Builder

	fmt.Fprintln(&b, "[provider]")
	fmt.Fprintf(&b, "default = %q\n\n", cfg.Provider.Default)

	keys := []string{"openai", "anthropic", "ollama", "openrouter", "gemini"}
	for _, name := range keys {
		opts, ok := cfg.Providers[name]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "[providers.%s]\n", name)
		if opts.APIKey != "" {
			fmt.Fprintf(&b, "api_key = %q\n", opts.APIKey)
		}
		if opts.BaseURL != "" {
			fmt.Fprintf(&b, "base_url = %q\n", opts.BaseURL)
		}
		if opts.Model != "" {
			fmt.Fprintf(&b, "model = %q\n", opts.Model)
		}
		if opts.MaxTokens != 0 {
			fmt.Fprintf(&b, "max_tokens = %d\n", opts.MaxTokens)
		}
		if opts.Temperature != 0 {
			fmt.Fprintf(&b, "temperature = %.2f\n", opts.Temperature)
		}
		if opts.Timeout != 0 {
			fmt.Fprintf(&b, "timeout_seconds = %d\n", opts.Timeout)
		}
		b.WriteString("\n")
	}

	fmt.Fprintln(&b, "[ui]")
	fmt.Fprintf(&b, "theme = %q\n", cfg.UI.Theme)
	fmt.Fprintf(&b, "show_cost = %t\n", cfg.UI.ShowCost)
	fmt.Fprintf(&b, "show_tokens = %t\n", cfg.UI.ShowTokens)
	fmt.Fprintf(&b, "compact_mode = %t\n\n", cfg.UI.CompactMode)

	fmt.Fprintln(&b, "[agent]")
	fmt.Fprintf(&b, "auto_approve = %t\n", cfg.Agent.AutoApprove)
	fmt.Fprintf(&b, "max_iterations = %d\n", cfg.Agent.MaxIterations)
	fmt.Fprintf(&b, "max_cost_usd = %.1f\n", cfg.Agent.MaxCostUSD)
	fmt.Fprintf(&b, "confirm_dangerous = %t\n\n", cfg.Agent.ConfirmDangerous)

	fmt.Fprintln(&b, "[editing]")
	fmt.Fprintf(&b, "diff_preview = %t\n", cfg.Editing.DiffPreview)
	fmt.Fprintf(&b, "auto_commit = %t\n", cfg.Editing.AutoCommit)
	fmt.Fprintf(&b, "backup_on_edit = %t\n", cfg.Editing.BackupOnEdit)
	fmt.Fprintf(&b, "max_file_bytes = %d\n\n", cfg.Editing.MaxFileBytes)

	fmt.Fprintln(&b, "[memory]")
	fmt.Fprintf(&b, "project_memory = %q\n\n", cfg.Memory.ProjectMemory)

	fmt.Fprintln(&b, "[security]")
	fmt.Fprintf(&b, "scan_secrets = %t\n\n", cfg.Security.ScanSecrets)

	fmt.Fprintln(&b, "[telemetry]")
	fmt.Fprintf(&b, "enabled = %t\n", cfg.Telemetry.Enabled)

	return b.String()
}

func providerEnv(name string) string {
	switch name {
	case "openai":
		return "OPENAI_API_KEY"
	case "anthropic":
		return "ANTHROPIC_API_KEY"
	case "ollama":
		return "(optional)"
	case "openrouter":
		return "OPENROUTER_API_KEY"
	case "gemini":
		return "GEMINI_API_KEY"
	default:
		return "(custom)"
	}
}

func mustActiveProvider(cfg *config.Config) config.ProviderOptions {
	_, opts, err := cfg.ActiveProvider()
	if err != nil {
		fatal(err)
	}
	return opts
}

func printHelp() {
	fmt.Println(`aicli - AI coding assistant

Usage:
  aicli [--provider NAME] [--model NAME]     Start the TUI
  aicli init [--provider NAME] [--model NAME] [--global] [--force]
  aicli ask <prompt>
  aicli providers
  aicli version`)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "aicli:", err)
	os.Exit(1)
}
