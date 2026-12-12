package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Devn913/aicli/internal/config"
	"github.com/Devn913/aicli/internal/editing"
	"github.com/Devn913/aicli/pkg/types"
)

// fakeProvider streams fixed deltas for chat and replays scripted
// responses for the agent's Complete calls.
type fakeProvider struct {
	deltas    []string
	responses []types.Message
	calls     int
}

func (p *fakeProvider) Name() string                                      { return "fake" }
func (p *fakeProvider) Models(context.Context) ([]types.ModelInfo, error) { return nil, nil }
func (p *fakeProvider) Ping(context.Context) error                        { return nil }
func (p *fakeProvider) TokenCount(s string) int                           { return len(s) / 4 }
func (p *fakeProvider) MaxContextLength() int                             { return 100000 }

func (p *fakeProvider) Complete(context.Context, types.CompletionRequest) (*types.CompletionResponse, error) {
	msg := types.Message{Role: types.RoleAssistant, Content: "all done"}
	if p.calls < len(p.responses) {
		msg = p.responses[p.calls]
	}
	p.calls++
	return &types.CompletionResponse{Message: msg}, nil
}

func (p *fakeProvider) Stream(context.Context, types.CompletionRequest) (<-chan types.StreamEvent, error) {
	ch := make(chan types.StreamEvent, len(p.deltas)+1)
	for _, d := range p.deltas {
		ch <- types.StreamEvent{Delta: d}
	}
	ch <- types.StreamEvent{Done: true}
	close(ch)
	return ch, nil
}

func newTestModel(t *testing.T, p *fakeProvider) *Model {
	t.Helper()
	cfg := config.Defaults()
	cfg.Provider.Default = "openai"
	m := New(cfg, p)
	m.checkMgr = editing.NewCheckpointManager(filepath.Join(t.TempDir(), "cp"))
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	return m
}

// drive runs cmd and feeds every resulting message back into Update until
// no command is left or stop returns true for a message.
func drive(t *testing.T, m *Model, cmd tea.Cmd, stop func(tea.Msg) bool) tea.Msg {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for cmd != nil {
		done := make(chan tea.Msg, 1)
		go func(c tea.Cmd) { done <- c() }(cmd)
		var msg tea.Msg
		select {
		case msg = <-done:
		case <-deadline:
			t.Fatal("timed out driving the model")
		}
		if msg == nil {
			return nil
		}
		if _, isBatch := msg.(tea.BatchMsg); isBatch {
			return nil
		}
		if stop != nil && stop(msg) {
			return msg
		}
		_, cmd = m.Update(msg)
	}
	return nil
}

func TestChatReplyIsStreamedIntoHistory(t *testing.T) {
	m := newTestModel(t, &fakeProvider{deltas: []string{"Hello", ", ", "world"}})
	m.textarea.SetValue("hi")

	drive(t, m, m.handleSubmit(), nil)

	if m.loading {
		t.Error("model should not be loading after the stream finished")
	}
	if got := strings.Join(m.history, "\n"); !strings.Contains(got, "Hello, world") {
		t.Errorf("streamed reply missing from history:\n%s", got)
	}
	if n := len(m.session.Messages()); n != 2 {
		t.Errorf("session should hold user + assistant messages, got %d", n)
	}
}

func writeFileCall(t *testing.T, path string) types.Message {
	t.Helper()
	args, _ := json.Marshal(map[string]string{"path": path, "content": "written by agent"})
	return types.Message{Role: types.RoleAssistant, ToolCalls: []types.ToolCall{{
		ID: "1", Type: "function",
		Function: types.ToolCallFunction{Name: "write_file", Arguments: string(args)},
	}}}
}

func runAgentAndAnswer(t *testing.T, m *Model, key rune) {
	t.Helper()
	msg := drive(t, m, m.runAgent("create the file"), func(msg tea.Msg) bool {
		_, ok := msg.(approvalRequestMsg)
		return ok
	})
	req, ok := msg.(approvalRequestMsg)
	if !ok {
		t.Fatalf("expected an approval request, got %T", msg)
	}
	if req.tool != "write_file" {
		t.Errorf("approval requested for %q", req.tool)
	}
	m.Update(req)
	if m.pending == nil {
		t.Fatal("model should be waiting for approval")
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}})
	drive(t, m, cmd, nil)
	if m.loading {
		t.Error("agent run should have finished")
	}
}

func TestAgentDeniedWriteDoesNotTouchDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.txt")
	m := newTestModel(t, &fakeProvider{responses: []types.Message{writeFileCall(t, path)}})

	runAgentAndAnswer(t, m, 'n')

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("denied write_file must not create the file")
	}
}

func TestAgentApprovedWriteCanBeUndone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.txt")
	m := newTestModel(t, &fakeProvider{responses: []types.Message{writeFileCall(t, path)}})

	runAgentAndAnswer(t, m, 'y')

	if got, err := os.ReadFile(path); err != nil || string(got) != "written by agent" {
		t.Fatalf("approved write missing: %q, %v", got, err)
	}
	if !m.touched[path] {
		t.Error("written file should be tracked for /commit")
	}
	drive(t, m, m.undoLastCheckpoint(), nil)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("/undo should remove the file the agent created")
	}
}
