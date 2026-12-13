package ollama_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jus-a-dev/aicli/internal/providers/ollama"
	"github.com/jus-a-dev/aicli/pkg/types"
)

func TestCompleteSendsToolsAndParsesToolCalls(t *testing.T) {
	var sent map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &sent); err != nil {
			t.Errorf("bad request body: %v", err)
		}
		_, _ = io.WriteString(w, `{"message":{"role":"assistant","content":"","tool_calls":[
			{"function":{"name":"read_file","arguments":{"path":"main.go"}}}]},"done":true,
			"prompt_eval_count":12,"eval_count":3}`)
	}))
	defer srv.Close()

	p := ollama.New(srv.URL, "qwen-test")
	resp, err := p.Complete(context.Background(), types.CompletionRequest{
		Messages: []types.Message{{Role: types.RoleUser, Content: "open main.go"}},
		Tools: []types.Tool{{
			Name:        "read_file",
			Description: "Read a file",
			Parameters:  types.JSONSchema{Type: "object"},
		}},
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}

	tools, ok := sent["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("request should include 1 tool, got %v", sent["tools"])
	}
	fn := tools[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "read_file" {
		t.Errorf("tool name = %v", fn["name"])
	}

	if len(resp.Message.ToolCalls) != 1 {
		t.Fatalf("want 1 tool call, got %+v", resp.Message)
	}
	tc := resp.Message.ToolCalls[0]
	if tc.ID == "" || tc.Function.Name != "read_file" || tc.Function.Arguments != `{"path":"main.go"}` {
		t.Errorf("unexpected tool call: %+v", tc)
	}
	if resp.StopReason != "tool_calls" || resp.Usage.TotalTokens != 15 {
		t.Errorf("stop=%q usage=%+v", resp.StopReason, resp.Usage)
	}
}

func TestToolResultsAreSentBack(t *testing.T) {
	var sent struct {
		Messages []map[string]any `json:"messages"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&sent)
		_, _ = io.WriteString(w, `{"message":{"role":"assistant","content":"done"},"done":true}`)
	}))
	defer srv.Close()

	p := ollama.New(srv.URL, "qwen-test")
	_, err := p.Complete(context.Background(), types.CompletionRequest{
		Messages: []types.Message{
			{Role: types.RoleUser, Content: "open main.go"},
			{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{ID: "call_0",
				Function: types.ToolCallFunction{Name: "read_file", Arguments: `{"path":"main.go"}`}}}},
			{Role: types.RoleTool, ToolCallID: "call_0", Name: "read_file", Content: "package main"},
		},
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if len(sent.Messages) != 3 {
		t.Fatalf("want 3 messages, got %d", len(sent.Messages))
	}
	if _, ok := sent.Messages[1]["tool_calls"]; !ok {
		t.Error("assistant message should carry tool_calls")
	}
	if sent.Messages[2]["role"] != "tool" || sent.Messages[2]["tool_name"] != "read_file" {
		t.Errorf("unexpected tool message: %v", sent.Messages[2])
	}
}
