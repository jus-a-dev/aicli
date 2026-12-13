package agent_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jus-a-dev/aicli/internal/agent"
	"github.com/jus-a-dev/aicli/internal/chat"
	"github.com/jus-a-dev/aicli/internal/editing"
	"github.com/jus-a-dev/aicli/internal/tools"
	"github.com/jus-a-dev/aicli/pkg/types"
)

// scriptedProvider replays a fixed list of responses, one per Complete call.
type scriptedProvider struct {
	responses []types.Message
	calls     int
}

func (p *scriptedProvider) Name() string { return "scripted" }
func (p *scriptedProvider) Models(context.Context) ([]types.ModelInfo, error) {
	return nil, nil
}
func (p *scriptedProvider) Complete(_ context.Context, _ types.CompletionRequest) (*types.CompletionResponse, error) {
	msg := types.Message{Role: types.RoleAssistant, Content: "done"}
	if p.calls < len(p.responses) {
		msg = p.responses[p.calls]
	}
	p.calls++
	return &types.CompletionResponse{Message: msg}, nil
}
func (p *scriptedProvider) Stream(context.Context, types.CompletionRequest) (<-chan types.StreamEvent, error) {
	ch := make(chan types.StreamEvent)
	close(ch)
	return ch, nil
}
func (p *scriptedProvider) Ping(context.Context) error { return nil }
func (p *scriptedProvider) TokenCount(text string) int { return len(text) / 4 }
func (p *scriptedProvider) MaxContextLength() int      { return 128000 }

func writeCall(t *testing.T, id, path, content string) types.Message {
	t.Helper()
	args, err := json.Marshal(map[string]string{"path": path, "content": content})
	if err != nil {
		t.Fatal(err)
	}
	return types.Message{
		Role: types.RoleAssistant,
		ToolCalls: []types.ToolCall{{
			ID: id, Type: "function",
			Function: types.ToolCallFunction{Name: "write_file", Arguments: string(args)},
		}},
	}
}

func run(t *testing.T, p *scriptedProvider, cm *editing.CheckpointManager, approve agent.ApprovalFunc, maxIter int) ([]agent.Event, error) {
	t.Helper()
	session := chat.NewSession("test", p, 1024, 0)
	a := agent.New(session, tools.New(), cm, approve, maxIter)
	var events []agent.Event
	done := make(chan error, 1)
	go func() { done <- a.Run(context.Background(), "edit the file") }()
	for e := range a.Events() {
		events = append(events, e)
	}
	return events, <-done
}

func TestAgentCheckpointsBeforeWriteAndUndoRestores(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	if err := os.WriteFile(path, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cm := editing.NewCheckpointManager(filepath.Join(dir, "cp"))
	p := &scriptedProvider{responses: []types.Message{writeCall(t, "1", path, "package main // edited\n")}}

	events, err := run(t, p, cm, func(string, string) bool { return true }, 5)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	var sawCheckpoint bool
	for _, e := range events {
		if e.Type == agent.EventCheckpoint && e.Message == path {
			sawCheckpoint = true
		}
	}
	if !sawCheckpoint {
		t.Fatal("expected an EventCheckpoint for the written file")
	}
	if got, _ := os.ReadFile(path); string(got) != "package main // edited\n" {
		t.Fatalf("file not written: %q", got)
	}

	cp, err := cm.Latest()
	if err != nil || cp == nil {
		t.Fatalf("Latest: %v, %v", cp, err)
	}
	if err := cm.Restore(cp.ID); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "package main\n" {
		t.Errorf("after undo got %q", got)
	}
}

func TestAgentDeclinedToolIsNotRun(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.txt")
	cm := editing.NewCheckpointManager(filepath.Join(dir, "cp"))
	p := &scriptedProvider{responses: []types.Message{writeCall(t, "1", path, "x")}}

	var asked string
	events, err := run(t, p, cm, func(name, _ string) bool { asked = name; return false }, 5)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if asked != "write_file" {
		t.Errorf("approval asked for %q, want write_file", asked)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("declined write_file must not create the file")
	}
	for _, e := range events {
		if e.Type == agent.EventCheckpoint || e.Type == agent.EventTool {
			t.Errorf("unexpected event after decline: %+v", e)
		}
	}
}

func TestAgentStopsAtMaxIterations(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "loop.txt")
	call := writeCall(t, "1", path, "again")
	p := &scriptedProvider{responses: []types.Message{call, call, call, call}}

	_, err := run(t, p, nil, func(string, string) bool { return true }, 2)
	if err == nil {
		t.Fatal("expected max-iterations error")
	}
	if p.calls != 2 {
		t.Errorf("provider called %d times, want 2", p.calls)
	}
}

func TestAgentDropsCheckpointWhenEditFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	os.WriteFile(path, []byte("x := 1\n"), 0o644)
	cm := editing.NewCheckpointManager(filepath.Join(dir, ".aicli", "checkpoints"))

	args, _ := json.Marshal(map[string]string{"path": path, "search": "not in the file", "replace": "y"})
	failing := types.Message{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{
		ID: "1", Type: "function",
		Function: types.ToolCallFunction{Name: "edit_file", Arguments: string(args)},
	}}}
	p := &scriptedProvider{responses: []types.Message{failing}}

	events, err := run(t, p, cm, func(string, string) bool { return true }, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Type == agent.EventCheckpoint {
			t.Fatalf("a failed edit must not report a checkpoint: %+v", e)
		}
	}
	if cps, _ := cm.List(); len(cps) != 0 {
		t.Fatalf("a failed edit must not leave a checkpoint behind, found %d", len(cps))
	}
}
