package chat

import (
	"context"
	"testing"

	"github.com/jus-a-dev/aicli/pkg/types"
)

type streamProvider struct{ events []types.StreamEvent }

func (p *streamProvider) Name() string                                      { return "stream" }
func (p *streamProvider) Models(context.Context) ([]types.ModelInfo, error) { return nil, nil }
func (p *streamProvider) Ping(context.Context) error                        { return nil }
func (p *streamProvider) TokenCount(s string) int                           { return len(s) / 4 }
func (p *streamProvider) MaxContextLength() int                             { return 100000 }
func (p *streamProvider) Complete(context.Context, types.CompletionRequest) (*types.CompletionResponse, error) {
	return &types.CompletionResponse{}, nil
}
func (p *streamProvider) Stream(context.Context, types.CompletionRequest) (<-chan types.StreamEvent, error) {
	ch := make(chan types.StreamEvent, len(p.events))
	for _, e := range p.events {
		ch <- e
	}
	close(ch)
	return ch, nil
}

func drain(t *testing.T, s *Session) {
	t.Helper()
	ch, err := s.Stream(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for range ch {
	}
}

func TestStreamSkipsEmptyAssistantTurn(t *testing.T) {
	p := &streamProvider{events: []types.StreamEvent{{Err: context.Canceled}}}
	s := NewSession("test", p, 1024, 0)
	s.AddMessage(types.Message{Role: types.RoleUser, Content: "hi"})
	drain(t, s)
	for _, m := range s.Messages() {
		if m.Role == types.RoleAssistant {
			t.Fatalf("a stream that produced nothing must not add an assistant turn: %+v", m)
		}
	}
}

func TestStreamRecordsAssistantReply(t *testing.T) {
	p := &streamProvider{events: []types.StreamEvent{{Delta: "hel"}, {Delta: "lo"}, {Done: true}}}
	s := NewSession("test", p, 1024, 0)
	s.AddMessage(types.Message{Role: types.RoleUser, Content: "hi"})
	drain(t, s)
	msgs := s.Messages()
	if last := msgs[len(msgs)-1]; last.Role != types.RoleAssistant || last.Content != "hello" {
		t.Fatalf("want assistant %q, got %+v", "hello", last)
	}
}
