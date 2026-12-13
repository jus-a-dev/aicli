// Package chat manages multi-turn conversations with LLMs.
package chat

import (
	"context"
	"fmt"
	"strings"

	"github.com/jus-a-dev/aicli/internal/providers"
	"github.com/jus-a-dev/aicli/pkg/types"
)

const (
	defaultSystemPrompt = `You are aicli, an expert AI coding assistant running in the terminal.
You help developers understand, edit, and improve their code.
Be concise but thorough. When editing files, always show what you changed and why.
When running commands, explain what they do before executing.`

	// compactThreshold is the fraction of context window that triggers compaction.
	compactThreshold = 0.80
)

// Session holds the state for a single conversation.
type Session struct {
	id           string
	messages     []types.Message
	provider     providers.Provider
	tools        []types.Tool
	systemPrompt string
	tokenUsage   types.TokenUsage
	maxTokens    int
	temperature  float64
}

// NewSession creates a new chat session.
func NewSession(id string, p providers.Provider, maxTokens int, temperature float64) *Session {
	return &Session{
		id:           id,
		provider:     p,
		systemPrompt: defaultSystemPrompt,
		maxTokens:    maxTokens,
		temperature:  temperature,
	}
}

// SetSystemPrompt overrides the default system prompt.
func (s *Session) SetSystemPrompt(prompt string) { s.systemPrompt = prompt }

// SetProvider swaps the LLM backend while keeping the conversation history.
func (s *Session) SetProvider(p providers.Provider) { s.provider = p }

// SetTools registers tools available to the LLM in this session.
func (s *Session) SetTools(tools []types.Tool) { s.tools = tools }

// AddMessage appends a message to the conversation history.
func (s *Session) AddMessage(m types.Message) { s.messages = append(s.messages, m) }

// Messages returns the current conversation history.
func (s *Session) Messages() []types.Message { return s.messages }

// TokenUsage returns accumulated token usage for this session.
func (s *Session) TokenUsage() types.TokenUsage { return s.tokenUsage }

// Complete sends the current conversation to the LLM and returns the response.
func (s *Session) Complete(ctx context.Context) (*types.CompletionResponse, error) {
	s.maybeCompact()

	req := types.CompletionRequest{
		Messages:     s.messages,
		Tools:        s.tools,
		MaxTokens:    s.maxTokens,
		Temperature:  s.temperature,
		SystemPrompt: s.systemPrompt,
	}

	resp, err := s.provider.Complete(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("chat: complete: %w", err)
	}

	s.messages = append(s.messages, resp.Message)
	s.tokenUsage.InputTokens += resp.Usage.InputTokens
	s.tokenUsage.OutputTokens += resp.Usage.OutputTokens
	s.tokenUsage.TotalTokens += resp.Usage.TotalTokens

	return resp, nil
}

// Stream sends the current conversation and streams token events on the returned channel.
// The caller must read the channel to completion. The assistant message is appended after streaming.
func (s *Session) Stream(ctx context.Context) (<-chan types.StreamEvent, error) {
	s.maybeCompact()

	req := types.CompletionRequest{
		Messages:     s.messages,
		Tools:        s.tools,
		MaxTokens:    s.maxTokens,
		Temperature:  s.temperature,
		SystemPrompt: s.systemPrompt,
	}

	rawCh, err := s.provider.Stream(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("chat: stream: %w", err)
	}

	// Wrap the raw channel: accumulate the full response, then append to history.
	outCh := make(chan types.StreamEvent, 64)
	go func() {
		defer close(outCh)
		var sb strings.Builder
		var toolCalls []types.ToolCall

		for evt := range rawCh {
			outCh <- evt
			if evt.Delta != "" {
				sb.WriteString(evt.Delta)
			}
			if evt.ToolCall != nil {
				toolCalls = mergeToolCall(toolCalls, evt.ToolCall)
			}
			if evt.Done || evt.Err != nil {
				break
			}
		}

		// Append completed assistant message to history, unless the stream
		// was cancelled or failed before producing anything.
		if sb.Len() == 0 && len(toolCalls) == 0 {
			return
		}
		s.messages = append(s.messages, types.Message{
			Role:      types.RoleAssistant,
			Content:   sb.String(),
			ToolCalls: toolCalls,
		})
	}()
	return outCh, nil
}

// AddToolResult appends a tool result to the conversation.
func (s *Session) AddToolResult(result types.ToolResult) {
	s.messages = append(s.messages, types.Message{
		Role:       types.RoleTool,
		Content:    result.Content,
		ToolCallID: result.ToolCallID,
		Name:       result.Name,
	})
}

// maybeCompact compresses old messages if we approach the context limit.
func (s *Session) maybeCompact() {
	maxCtx := s.provider.MaxContextLength()
	used := s.estimateTokens()
	if float64(used)/float64(maxCtx) < compactThreshold {
		return
	}

	// Keep system message + last 10 turns; summarize the rest.
	if len(s.messages) <= 10 {
		return
	}

	var summary strings.Builder
	summary.WriteString("Previous conversation summary:\n")
	for _, m := range s.messages[:len(s.messages)-10] {
		if m.Role == types.RoleSystem {
			continue
		}
		fmt.Fprintf(&summary, "[%s]: %s\n", m.Role, truncate(m.Content, 200))
	}

	compressed := []types.Message{
		{Role: types.RoleSystem, Content: summary.String()},
	}
	compressed = append(compressed, s.messages[len(s.messages)-10:]...)
	s.messages = compressed
}

func (s *Session) estimateTokens() int {
	total := s.provider.TokenCount(s.systemPrompt)
	for _, m := range s.messages {
		total += s.provider.TokenCount(m.Content)
	}
	return total
}

// mergeToolCall accumulates streaming tool call chunks (arguments arrive in fragments).
func mergeToolCall(existing []types.ToolCall, chunk *types.ToolCall) []types.ToolCall {
	for i, tc := range existing {
		if tc.ID == chunk.ID || (tc.ID == "" && tc.Function.Name == chunk.Function.Name) {
			existing[i].Function.Arguments += chunk.Function.Arguments
			if chunk.ID != "" {
				existing[i].ID = chunk.ID
			}
			return existing
		}
	}
	return append(existing, *chunk)
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
