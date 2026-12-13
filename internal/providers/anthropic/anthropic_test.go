package anthropic

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jus-a-dev/aicli/pkg/types"
)

func TestBuildRequestEncodesToolUseAndToolResults(t *testing.T) {
	p := New("key", "claude-test")
	req := types.CompletionRequest{
		SystemPrompt: "be helpful",
		Messages: []types.Message{
			{Role: types.RoleUser, Content: "read two files"},
			{Role: types.RoleAssistant, Content: "sure", ToolCalls: []types.ToolCall{
				{ID: "tu_1", Function: types.ToolCallFunction{Name: "read_file", Arguments: `{"path":"a.go"}`}},
				{ID: "tu_2", Function: types.ToolCallFunction{Name: "read_file", Arguments: `{"path":"b.go"}`}},
			}},
			{Role: types.RoleTool, ToolCallID: "tu_1", Name: "read_file", Content: "package a"},
			{Role: types.RoleTool, ToolCallID: "tu_2", Name: "read_file", Content: "package b"},
		},
	}

	raw, err := p.buildRequest(req, false)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		System   string `json:"system"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}

	if got.System != "be helpful" {
		t.Errorf("system = %q", got.System)
	}
	if len(got.Messages) != 3 {
		t.Fatalf("want 3 messages (user, assistant, user with results), got %d: %s", len(got.Messages), raw)
	}

	var assistant []map[string]any
	if err := json.Unmarshal(got.Messages[1].Content, &assistant); err != nil {
		t.Fatalf("assistant content should be blocks: %v", err)
	}
	if len(assistant) != 3 || assistant[0]["type"] != "text" || assistant[1]["type"] != "tool_use" {
		t.Fatalf("unexpected assistant blocks: %v", assistant)
	}
	if input, ok := assistant[1]["input"].(map[string]any); !ok || input["path"] != "a.go" {
		t.Errorf("tool_use input should be a JSON object, got %v", assistant[1]["input"])
	}

	if got.Messages[2].Role != "user" {
		t.Errorf("tool results must be sent in a user turn, got %q", got.Messages[2].Role)
	}
	var results []map[string]any
	if err := json.Unmarshal(got.Messages[2].Content, &results); err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0]["type"] != "tool_result" || results[1]["tool_use_id"] != "tu_2" {
		t.Errorf("unexpected tool_result blocks: %v", results)
	}
}

func TestConvertMessagesHandlesInvalidArguments(t *testing.T) {
	_, msgs := convertMessages([]types.Message{
		{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{
			{ID: "x", Function: types.ToolCallFunction{Name: "list_directory", Arguments: ""}},
		}},
	})
	blocks := msgs[0].Content.([]contentBlock)
	if string(blocks[0].Input.(json.RawMessage)) != "{}" {
		t.Errorf("empty arguments should become {}, got %s", blocks[0].Input)
	}
}

func TestConvertMessagesDropsEmptyAssistantText(t *testing.T) {
	_, msgs := convertMessages([]types.Message{
		{Role: types.RoleUser, Content: "first"},
		{Role: types.RoleAssistant, Content: ""}, // e.g. a cancelled stream
		{Role: types.RoleUser, Content: "second"},
	})
	for _, m := range msgs {
		if m.Role == "assistant" {
			t.Fatalf("empty assistant turn must not be sent: %+v", msgs)
		}
	}
}

func TestReadSSEStreamReportsErrorEvent(t *testing.T) {
	body := "event: error\n" +
		`data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}` + "\n\n"
	ch := make(chan types.StreamEvent, 4)
	New("key", "claude-test").readSSEStream(context.Background(), strings.NewReader(body), ch)
	close(ch)
	var got error
	for e := range ch {
		if e.Err != nil {
			got = e.Err
		}
	}
	if got == nil || !strings.Contains(got.Error(), "overloaded_error") {
		t.Fatalf("want an overloaded_error, got %v", got)
	}
}
