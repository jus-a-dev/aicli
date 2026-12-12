// Package git provides git integration tools.
package git

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// IsRepo returns true if the current directory is inside a git repository.
func IsRepo(ctx context.Context) bool {
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--git-dir")
	return cmd.Run() == nil
}

// Status returns the output of git status --short.
func Status(ctx context.Context) (string, error) {
	out, err := run(ctx, "git", "status", "--short")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(out) == "" {
		return "nothing to commit, working tree clean", nil
	}
	return out, nil
}

// Diff returns the diff of staged or unstaged changes.
func Diff(ctx context.Context, staged bool) (string, error) {
	args := []string{"diff"}
	if staged {
		args = append(args, "--staged")
	}
	return run(ctx, "git", args...)
}

// DiffFile returns the diff for a specific file.
func DiffFile(ctx context.Context, path string) (string, error) {
	return run(ctx, "git", "diff", "HEAD", "--", path)
}

// Add stages specific files.
func Add(ctx context.Context, paths ...string) error {
	args := append([]string{"add", "--"}, paths...)
	_, err := run(ctx, "git", args...)
	return err
}

// Commit creates a git commit with the given message.
func Commit(ctx context.Context, message string) (string, error) {
	return run(ctx, "git", "commit", "-m", message)
}

// AddAndCommit stages all modified/new files in the given paths and commits them.
func AddAndCommit(ctx context.Context, paths []string, message string) error {
	if len(paths) > 0 {
		if err := Add(ctx, paths...); err != nil {
			return fmt.Errorf("git add: %w", err)
		}
		// Commit only these paths so anything the user staged separately
		// stays out of the commit.
		args := append([]string{"commit", "-m", message, "--"}, paths...)
		_, err := run(ctx, "git", args...)
		return err
	}
	if _, err := run(ctx, "git", "add", "-A"); err != nil {
		return fmt.Errorf("git add all: %w", err)
	}
	_, err := Commit(ctx, message)
	return err
}

// Log returns recent commit history (last N commits).
func Log(ctx context.Context, n int) (string, error) {
	return run(ctx, "git", "log",
		fmt.Sprintf("-%d", n),
		"--oneline",
		"--no-color",
	)
}

// RepoRoot returns the absolute path of the git repo root.
func RepoRoot(ctx context.Context) (string, error) {
	out, err := run(ctx, "git", "rev-parse", "--show-toplevel")
	return strings.TrimSpace(out), err
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, string(out))
	}
	return string(out), nil
}
