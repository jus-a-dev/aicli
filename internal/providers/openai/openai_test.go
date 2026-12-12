package openai

import (
	"encoding/json"
	"testing"
)

func TestConvertResponseTreatsNullContentAsEmpty(t *testing.T) {
	raw := `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[
		{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.go\"}"}}]},
		"finish_reason":"tool_calls"}]}`
	var r chatCompletionResponse
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	got := New("openai", "key", "http://localhost", "m").convertResponse(&r)
	if got.Message.Content != "" {
		t.Fatalf("null content should become empty text, got %q", got.Message.Content)
	}
	if len(got.Message.ToolCalls) != 1 || got.Message.ToolCalls[0].Function.Name != "read_file" {
		t.Fatalf("tool call lost: %+v", got.Message.ToolCalls)
	}
}
