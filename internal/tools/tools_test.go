package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Devn913/aicli/internal/tools"
	"github.com/Devn913/aicli/pkg/types"
)

func TestReadFile(t *testing.T) {
	reg := tools.New()
	dir := t.TempDir()
	path := filepath.Join(dir, "hello.txt")
	os.WriteFile(path, []byte("line1\nline2\nline3\n"), 0o644)

	result := reg.Execute(context.Background(), types.ToolCall{
		ID:   "1",
		Type: "function",
		Function: types.ToolCallFunction{
			Name:      "read_file",
			Arguments: `{"path": "` + path + `"}`,
		},
	})

	if result.IsError {
		t.Fatalf("unexpected error: %s", result.Content)
	}
	if !strings.Contains(result.Content, "line1") {
		t.Errorf("expected content to contain 'line1', got: %s", result.Content)
	}
}

func TestWriteFile(t *testing.T) {
	reg := tools.New()
	dir := t.TempDir()
	path := filepath.Join(dir, "output.txt")

	result := reg.Execute(context.Background(), types.ToolCall{
		ID:   "2",
		Type: "function",
		Function: types.ToolCallFunction{
			Name:      "write_file",
			Arguments: `{"path": "` + path + `", "content": "written by tool\n"}`,
		},
	})

	if result.IsError {
		t.Fatalf("unexpected error: %s", result.Content)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "written by tool\n" {
		t.Errorf("unexpected file content: %q", got)
	}
}

func TestListDirectory(t *testing.T) {
	reg := tools.New()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.go"), []byte(""), 0o644)
	os.WriteFile(filepath.Join(dir, "b.go"), []byte(""), 0o644)

	result := reg.Execute(context.Background(), types.ToolCall{
		ID:   "3",
		Type: "function",
		Function: types.ToolCallFunction{
			Name:      "list_directory",
			Arguments: `{"path": "` + dir + `"}`,
		},
	})

	if result.IsError {
		t.Fatalf("unexpected error: %s", result.Content)
	}
	if !strings.Contains(result.Content, "a.go") {
		t.Errorf("expected a.go in listing, got: %s", result.Content)
	}
}

func TestRunCommand(t *testing.T) {
	reg := tools.New()

	result := reg.Execute(context.Background(), types.ToolCall{
		ID:   "4",
		Type: "function",
		Function: types.ToolCallFunction{
			Name:      "run_command",
			Arguments: `{"command": "echo hello world"}`,
		},
	})

	if result.IsError {
		t.Fatalf("unexpected error: %s", result.Content)
	}
	if !strings.Contains(result.Content, "hello world") {
		t.Errorf("expected 'hello world' in output, got: %s", result.Content)
	}
}

func TestUnknownTool(t *testing.T) {
	reg := tools.New()
	result := reg.Execute(context.Background(), types.ToolCall{
		ID:   "5",
		Type: "function",
		Function: types.ToolCallFunction{
			Name:      "nonexistent_tool",
			Arguments: `{}`,
		},
	})
	if !result.IsError {
		t.Error("expected error for unknown tool")
	}
}

func TestEditFileReplacesUniqueBlock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	os.WriteFile(path, []byte("package main\n\nfunc add(a, b int) int { return a - b }\n"), 0o644)

	res := tools.New().Execute(context.Background(), call(t, "edit_file", map[string]any{
		"path": path, "search": "return a - b", "replace": "return a + b",
	}))
	if res.IsError {
		t.Fatalf("edit_file failed: %s", res.Content)
	}
	got, _ := os.ReadFile(path)
	if !strings.Contains(string(got), "return a + b") {
		t.Errorf("edit not applied: %q", got)
	}
}

func TestEditFileRejectsMissingAndAmbiguousSearch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dup.txt")
	os.WriteFile(path, []byte("x = 1\nx = 1\n"), 0o644)
	reg := tools.New()

	for name, search := range map[string]string{"missing": "y = 2", "ambiguous": "x = 1", "empty": ""} {
		res := reg.Execute(context.Background(), call(t, "edit_file", map[string]any{
			"path": path, "search": search, "replace": "z",
		}))
		if !res.IsError {
			t.Errorf("%s search should fail, got %q", name, res.Content)
		}
	}
	if got, _ := os.ReadFile(path); string(got) != "x = 1\nx = 1\n" {
		t.Errorf("file must be unchanged after failed edits, got %q", got)
	}
}

func call(t *testing.T, name string, args map[string]any) types.ToolCall {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return types.ToolCall{ID: "1", Type: "function", Function: types.ToolCallFunction{Name: name, Arguments: string(raw)}}
}

func TestReadFileRejectsOutOfRangeLines(t *testing.T) {
	reg := tools.New()
	path := filepath.Join(t.TempDir(), "short.txt")
	os.WriteFile(path, []byte("a\nb\n"), 0o644)

	for _, args := range []map[string]any{
		{"path": path, "start_line": 50},
		{"path": path, "start_line": 2, "end_line": 1},
	} {
		res := reg.Execute(context.Background(), call(t, "read_file", args))
		if !res.IsError {
			t.Errorf("args %v: want an error result, got %q", args, res.Content)
		}
	}
}
