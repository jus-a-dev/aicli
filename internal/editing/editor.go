// Package editing provides safe, reviewable file editing with multiple strategies.
package editing

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Strategy selects how to apply an AI-generated edit.
type Strategy int

const (
	StrategyWholeFile     Strategy = iota // Replace entire file content
	StrategySearchReplace                 // Find exact block and replace it
)

// Edit describes a single file modification.
type Edit struct {
	Path     string
	Strategy Strategy
	// For StrategyWholeFile: NewContent holds the complete new file content.
	NewContent string
	// For StrategySearchReplace: Search is the exact text to find, Replace is the replacement.
	Search  string
	Replace string
}

// Result is the outcome of applying an edit.
type Result struct {
	Path    string
	Before  string // original content
	After   string // new content
	Diff    string // unified diff summary
	Applied bool
}

// Apply applies an edit to disk, returning a Result.
// The original file is backed up to the checkpoint directory before writing.
func Apply(edit Edit, checkpointDir string) (*Result, error) {
	// Read current content (may not exist for new files)
	before, err := readFileSafe(edit.Path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	// Compute new content
	var after string
	switch edit.Strategy {
	case StrategyWholeFile:
		after = edit.NewContent
	case StrategySearchReplace:
		after, err = applySearchReplace(before, edit.Search, edit.Replace)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("editing: unknown strategy %d", edit.Strategy)
	}

	// Backup before writing
	if checkpointDir != "" {
		if err := backupFile(edit.Path, before, checkpointDir); err != nil {
			return nil, fmt.Errorf("editing: backup failed: %w", err)
		}
	}

	// Atomic write
	if err := atomicWrite(edit.Path, after); err != nil {
		return nil, fmt.Errorf("editing: write failed: %w", err)
	}

	return &Result{
		Path:    edit.Path,
		Before:  before,
		After:   after,
		Diff:    SimpleDiff(edit.Path, before, after),
		Applied: true,
	}, nil
}

// Preview returns a Result without writing any files (dry-run).
func Preview(edit Edit) (*Result, error) {
	before, err := readFileSafe(edit.Path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	var after string
	switch edit.Strategy {
	case StrategyWholeFile:
		after = edit.NewContent
	case StrategySearchReplace:
		var applyErr error
		after, applyErr = applySearchReplace(before, edit.Search, edit.Replace)
		if applyErr != nil {
			return nil, applyErr
		}
	}

	return &Result{
		Path:    edit.Path,
		Before:  before,
		After:   after,
		Diff:    SimpleDiff(edit.Path, before, after),
		Applied: false,
	}, nil
}

// applySearchReplace replaces the first exact occurrence of search with replace.
func applySearchReplace(content, search, replace string) (string, error) {
	if search == "" {
		return replace, nil // treat empty search as whole-file
	}
	if !strings.Contains(content, search) {
		return "", fmt.Errorf("editing: search text not found in file:\n---\n%s\n---", search)
	}
	return strings.Replace(content, search, replace, 1), nil
}

// atomicWrite writes content to path via a temp file + rename (atomic on POSIX).
func atomicWrite(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".aicli.tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// backupFile saves the original content to the checkpoint directory.
func backupFile(path, content, checkpointDir string) error {
	if err := os.MkdirAll(checkpointDir, 0o755); err != nil {
		return err
	}
	// Use timestamp + sanitised path as backup filename.
	safe := strings.NewReplacer("/", "_", "\\", "_", ":", "_").Replace(path)
	ts := time.Now().Format("20060102_150405")
	backupPath := filepath.Join(checkpointDir, ts+"_"+safe)
	return os.WriteFile(backupPath, []byte(content), 0o600)
}

func readFileSafe(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// SimpleDiff returns a human-readable +/- line count summary.
func SimpleDiff(path, before, after string) string {
	beforeLines := strings.Split(before, "\n")
	afterLines := strings.Split(after, "\n")

	beforeSet := make(map[string]bool)
	for _, l := range beforeLines {
		beforeSet[l] = true
	}
	afterSet := make(map[string]bool)
	for _, l := range afterLines {
		afterSet[l] = true
	}

	added, removed := 0, 0
	for _, l := range afterLines {
		if !beforeSet[l] {
			added++
		}
	}
	for _, l := range beforeLines {
		if !afterSet[l] {
			removed++
		}
	}
	return fmt.Sprintf("%s  +%d -%d lines", path, added, removed)
}

// ParseSearchReplaceBlocks extracts search/replace edit blocks from LLM output.
// Expected format:
//
//	<<<<<<< SEARCH
//	old content
//	=======
//	new content
//	>>>>>>> REPLACE
func ParseSearchReplaceBlocks(llmOutput string) []Edit {
	const (
		searchStart = "<<<<<<< SEARCH"
		divider     = "======="
		replaceEnd  = ">>>>>>> REPLACE"
	)

	var edits []Edit
	lines := strings.Split(llmOutput, "\n")
	i := 0
	for i < len(lines) {
		if strings.TrimSpace(lines[i]) == searchStart {
			var searchLines, replaceLines []string
			i++
			// Collect SEARCH block
			for i < len(lines) && strings.TrimSpace(lines[i]) != divider {
				searchLines = append(searchLines, lines[i])
				i++
			}
			i++ // skip divider
			// Collect REPLACE block
			for i < len(lines) && strings.TrimSpace(lines[i]) != replaceEnd {
				replaceLines = append(replaceLines, lines[i])
				i++
			}
			edits = append(edits, Edit{
				Strategy: StrategySearchReplace,
				Search:   strings.Join(searchLines, "\n"),
				Replace:  strings.Join(replaceLines, "\n"),
			})
		}
		i++
	}
	return edits
}
