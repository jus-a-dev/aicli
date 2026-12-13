// Package tools provides built-in tool implementations for the agent.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jus-a-dev/aicli/internal/editing"
	"github.com/jus-a-dev/aicli/pkg/types"
)

// Handler is a function that executes a tool call and returns a result string.
type Handler func(ctx context.Context, args map[string]any) (string, error)

// Registry maps tool names to their definitions and handlers.
type Registry struct {
	tools    []types.Tool
	handlers map[string]Handler
}

// New creates a Registry pre-loaded with all built-in tools.
func New() *Registry {
	r := &Registry{handlers: make(map[string]Handler)}
	r.register(readFileTool())
	r.register(writeFileTool())
	r.register(editFileTool())
	r.register(listDirTool())
	r.register(searchFilesTool())
	r.register(runCommandTool())
	r.register(webFetchTool())
	return r
}

func (r *Registry) register(tool types.Tool, h Handler) {
	r.tools = append(r.tools, tool)
	r.handlers[tool.Name] = h
}

// Tools returns all registered tool definitions (for LLM tool schema).
func (r *Registry) Tools() []types.Tool { return r.tools }

// Execute dispatches a tool call and returns the result.
func (r *Registry) Execute(ctx context.Context, call types.ToolCall) types.ToolResult {
	h, ok := r.handlers[call.Function.Name]
	if !ok {
		return types.ToolResult{
			ToolCallID: call.ID,
			Name:       call.Function.Name,
			Content:    fmt.Sprintf("error: unknown tool %q", call.Function.Name),
			IsError:    true,
		}
	}

	var args map[string]any
	if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
		return types.ToolResult{
			ToolCallID: call.ID,
			Name:       call.Function.Name,
			Content:    fmt.Sprintf("error: invalid arguments: %v", err),
			IsError:    true,
		}
	}

	result, err := h(ctx, args)
	if err != nil {
		return types.ToolResult{
			ToolCallID: call.ID,
			Name:       call.Function.Name,
			Content:    fmt.Sprintf("error: %v", err),
			IsError:    true,
		}
	}
	return types.ToolResult{
		ToolCallID: call.ID,
		Name:       call.Function.Name,
		Content:    result,
	}
}

// --- built-in tool definitions and handlers ---

func readFileTool() (types.Tool, Handler) {
	tool := types.Tool{
		Name:        "read_file",
		Description: "Read the contents of a file. Returns the file content as a string.",
		Parameters: types.JSONSchema{
			Type: "object",
			Properties: map[string]types.JSONSchema{
				"path":       {Type: "string", Description: "The file path to read."},
				"start_line": {Type: "integer", Description: "Optional: first line to read (1-based)."},
				"end_line":   {Type: "integer", Description: "Optional: last line to read (inclusive)."},
			},
			Required: []string{"path"},
		},
	}
	handler := func(_ context.Context, args map[string]any) (string, error) {
		path, _ := args["path"].(string)
		content, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read_file: %w", err)
		}
		lines := strings.Split(string(content), "\n")
		start, end := 0, len(lines)
		if s, ok := args["start_line"].(float64); ok && s > 0 {
			start = int(s) - 1
		}
		if e, ok := args["end_line"].(float64); ok && e > 0 && int(e) < end {
			end = int(e)
		}
		if start >= len(lines) || start >= end {
			return "", fmt.Errorf("read_file: line range %d-%d is outside the file (%d lines)", start+1, end, len(lines))
		}
		return strings.Join(lines[start:end], "\n"), nil
	}
	return tool, handler
}

func writeFileTool() (types.Tool, Handler) {
	tool := types.Tool{
		Name:        "write_file",
		Description: "Write content to a file, creating it if it doesn't exist. This overwrites the entire file.",
		Parameters: types.JSONSchema{
			Type: "object",
			Properties: map[string]types.JSONSchema{
				"path":    {Type: "string", Description: "The file path to write."},
				"content": {Type: "string", Description: "The complete new content of the file."},
			},
			Required: []string{"path", "content"},
		},
	}
	handler := func(_ context.Context, args map[string]any) (string, error) {
		path, _ := args["path"].(string)
		content, _ := args["content"].(string)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return "", err
		}
		tmp := path + ".aicli.tmp"
		if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, path); err != nil {
			return "", err
		}
		lines := strings.Count(content, "\n") + 1
		return fmt.Sprintf("wrote %d lines to %s", lines, path), nil
	}
	return tool, handler
}

func editFileTool() (types.Tool, Handler) {
	tool := types.Tool{
		Name: "edit_file",
		Description: "Replace one exact block of text in an existing file. Prefer this over write_file for small changes. " +
			"The search text must match the file exactly (including whitespace) and occur exactly once.",
		Parameters: types.JSONSchema{
			Type: "object",
			Properties: map[string]types.JSONSchema{
				"path":    {Type: "string", Description: "The file to edit."},
				"search":  {Type: "string", Description: "The exact existing text to replace."},
				"replace": {Type: "string", Description: "The new text."},
			},
			Required: []string{"path", "search", "replace"},
		},
	}
	handler := func(_ context.Context, args map[string]any) (string, error) {
		path, _ := args["path"].(string)
		search, _ := args["search"].(string)
		replace, _ := args["replace"].(string)
		if path == "" || search == "" {
			return "", fmt.Errorf("edit_file needs a path and non-empty search text")
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		switch n := strings.Count(string(content), search); n {
		case 0:
			return "", fmt.Errorf("search text not found in %s; read the file and copy the block exactly", path)
		case 1:
		default:
			return "", fmt.Errorf("search text occurs %d times in %s; include more surrounding lines so it is unique", n, path)
		}
		res, err := editing.Apply(editing.Edit{
			Path:     path,
			Strategy: editing.StrategySearchReplace,
			Search:   search,
			Replace:  replace,
		}, "")
		if err != nil {
			return "", err
		}
		return res.Diff, nil
	}
	return tool, handler
}

func listDirTool() (types.Tool, Handler) {
	tool := types.Tool{
		Name:        "list_directory",
		Description: "List files and directories in a path. Respects .gitignore by default.",
		Parameters: types.JSONSchema{
			Type: "object",
			Properties: map[string]types.JSONSchema{
				"path":      {Type: "string", Description: "Directory path to list. Defaults to current directory."},
				"recursive": {Type: "boolean", Description: "Whether to list recursively. Default false."},
				"pattern":   {Type: "string", Description: "Optional glob pattern filter (e.g. '*.go')."},
			},
		},
	}
	handler := func(_ context.Context, args map[string]any) (string, error) {
		root, _ := args["path"].(string)
		if root == "" {
			root = "."
		}
		recursive, _ := args["recursive"].(bool)
		pattern, _ := args["pattern"].(string)

		var entries []string
		walkFn := func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			// Skip hidden dirs and common noise
			if d.IsDir() && strings.HasPrefix(d.Name(), ".") && path != root {
				return filepath.SkipDir
			}
			if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "vendor") {
				return filepath.SkipDir
			}
			if d.IsDir() && path != root && !recursive {
				entries = append(entries, path+"/")
				return filepath.SkipDir
			}
			if !d.IsDir() {
				if pattern != "" {
					match, _ := filepath.Match(pattern, d.Name())
					if !match {
						return nil
					}
				}
				entries = append(entries, path)
			}
			return nil
		}
		if err := filepath.WalkDir(root, walkFn); err != nil {
			return "", err
		}
		if len(entries) == 0 {
			return "(empty)", nil
		}
		return strings.Join(entries, "\n"), nil
	}
	return tool, handler
}

func searchFilesTool() (types.Tool, Handler) {
	tool := types.Tool{
		Name:        "search_files",
		Description: "Search for text patterns across files using grep. Returns matching lines with file paths and line numbers.",
		Parameters: types.JSONSchema{
			Type: "object",
			Properties: map[string]types.JSONSchema{
				"pattern":        {Type: "string", Description: "The text or regex pattern to search for."},
				"path":           {Type: "string", Description: "Directory to search in. Defaults to current directory."},
				"file_pattern":   {Type: "string", Description: "Glob pattern for files to search (e.g. '*.go')."},
				"case_sensitive": {Type: "boolean", Description: "Whether the search is case-sensitive. Default true."},
			},
			Required: []string{"pattern"},
		},
	}
	handler := func(ctx context.Context, args map[string]any) (string, error) {
		pattern, _ := args["pattern"].(string)
		path, _ := args["path"].(string)
		if path == "" {
			path = "."
		}
		filePattern, _ := args["file_pattern"].(string)
		caseSensitive, _ := args["case_sensitive"].(bool)

		grepArgs := []string{"-rn", "--include=*"}
		if filePattern != "" {
			grepArgs = []string{"-rn", "--include=" + filePattern}
		}
		if !caseSensitive {
			grepArgs = append(grepArgs, "-i")
		}
		grepArgs = append(grepArgs, pattern, path)

		cmd := exec.CommandContext(ctx, "grep", grepArgs...)
		out, err := cmd.Output()
		if err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
				return "(no matches found)", nil
			}
			return "", fmt.Errorf("search: %w", err)
		}
		result := strings.TrimSpace(string(out))
		lines := strings.Split(result, "\n")
		if len(lines) > 100 {
			lines = lines[:100]
			result = strings.Join(lines, "\n") + "\n...(truncated to 100 lines)"
		}
		return result, nil
	}
	return tool, handler
}

func runCommandTool() (types.Tool, Handler) {
	tool := types.Tool{
		Name:        "run_command",
		Description: "Execute a shell command and return its output. Use this for running tests, builds, git operations, etc.",
		Parameters: types.JSONSchema{
			Type: "object",
			Properties: map[string]types.JSONSchema{
				"command":     {Type: "string", Description: "The shell command to execute."},
				"working_dir": {Type: "string", Description: "Working directory. Defaults to current directory."},
				"timeout":     {Type: "integer", Description: "Timeout in seconds. Default 60."},
			},
			Required: []string{"command"},
		},
	}
	handler := func(ctx context.Context, args map[string]any) (string, error) {
		command, _ := args["command"].(string)
		workDir, _ := args["working_dir"].(string)
		timeoutSec := 60
		if t, ok := args["timeout"].(float64); ok {
			timeoutSec = int(t)
		}

		ctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
		defer cancel()

		cmd := exec.CommandContext(ctx, "sh", "-c", command)
		if workDir != "" {
			cmd.Dir = workDir
		}
		out, err := cmd.CombinedOutput()
		result := strings.TrimSpace(string(out))
		if len(result) > 8192 {
			result = result[:8192] + "\n...(truncated)"
		}
		if err != nil {
			if cmd.ProcessState == nil { // the shell never started
				return "", fmt.Errorf("run_command: %w", err)
			}
			return fmt.Sprintf("exit code: %v\n%s", cmd.ProcessState.ExitCode(), result), nil
		}
		return result, nil
	}
	return tool, handler
}

func webFetchTool() (types.Tool, Handler) {
	tool := types.Tool{
		Name:        "web_fetch",
		Description: "Fetch a URL and return its text content. Useful for reading documentation, API specs, or any web resource.",
		Parameters: types.JSONSchema{
			Type: "object",
			Properties: map[string]types.JSONSchema{
				"url":       {Type: "string", Description: "The URL to fetch."},
				"max_chars": {Type: "integer", Description: "Maximum characters to return. Default 8000."},
			},
			Required: []string{"url"},
		},
	}
	handler := func(ctx context.Context, args map[string]any) (string, error) {
		url, _ := args["url"].(string)
		maxChars := 8000
		if m, ok := args["max_chars"].(float64); ok {
			maxChars = int(m)
		}

		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", "aicli/1.0")

		client := &http.Client{Timeout: 30 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return "", fmt.Errorf("web_fetch: %w", err)
		}
		defer resp.Body.Close()

		body, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxChars*4)))
		if err != nil {
			return "", err
		}
		result := string(body)
		if len(result) > maxChars {
			result = result[:maxChars] + "...(truncated)"
		}
		return fmt.Sprintf("URL: %s\nStatus: %d\n\n%s", url, resp.StatusCode, result), nil
	}
	return tool, handler
}
