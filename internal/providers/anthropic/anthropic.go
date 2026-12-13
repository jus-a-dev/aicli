// Package anthropic implements the Anthropic Claude provider.
package anthropic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jus-a-dev/aicli/pkg/types"
)

const (
	baseURL          = "https://api.anthropic.com/v1"
	anthropicVersion = "2023-06-01"
)

// Provider implements providers.Provider for Anthropic Claude.
type Provider struct {
	apiKey string
	model  string
	client *http.Client
}

// New creates a new Anthropic provider.
func New(apiKey, model string) *Provider {
	return &Provider{
		apiKey: apiKey,
		model:  model,
		client: &http.Client{Timeout: 120 * time.Second},
	}
}

func (p *Provider) Name() string               { return "anthropic" }
func (p *Provider) MaxContextLength() int      { return 200000 }
func (p *Provider) TokenCount(text string) int { return len(text) / 4 }

func (p *Provider) Models(_ context.Context) ([]types.ModelInfo, error) {
	return []types.ModelInfo{
		{ID: "claude-opus-4-5", Name: "Claude Opus 4.5", ContextLength: 200000},
		{ID: "claude-sonnet-4-5", Name: "Claude Sonnet 4.5", ContextLength: 200000},
		{ID: "claude-haiku-4-5", Name: "Claude Haiku 4.5", ContextLength: 200000},
	}, nil
}

func (p *Provider) Ping(ctx context.Context) error {
	// Send a minimal message to verify the key works.
	_, err := p.Complete(ctx, types.CompletionRequest{
		Messages:  []types.Message{{Role: types.RoleUser, Content: "ping"}},
		MaxTokens: 1,
	})
	return err
}

// Complete sends a non-streaming request to Anthropic.
func (p *Provider) Complete(ctx context.Context, req types.CompletionRequest) (*types.CompletionResponse, error) {
	body, err := p.buildRequest(req, false)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, "POST", baseURL+"/messages", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	p.setHeaders(httpReq)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("anthropic: request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("anthropic: %d %s", resp.StatusCode, string(b))
	}

	var result messagesResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("anthropic: decode response: %w", err)
	}
	return p.convertResponse(&result), nil
}

// Stream sends a streaming request to Anthropic.
func (p *Provider) Stream(ctx context.Context, req types.CompletionRequest) (<-chan types.StreamEvent, error) {
	body, err := p.buildRequest(req, true)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, "POST", baseURL+"/messages", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	p.setHeaders(httpReq)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("anthropic: stream request failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return nil, fmt.Errorf("anthropic: %d %s", resp.StatusCode, string(b))
	}

	ch := make(chan types.StreamEvent, 64)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		p.readSSEStream(ctx, resp.Body, ch)
	}()
	return ch, nil
}

// --- internal types ---

type messagesRequest struct {
	Model     string        `json:"model"`
	Messages  []anthMessage `json:"messages"`
	System    string        `json:"system,omitempty"`
	Tools     []anthTool    `json:"tools,omitempty"`
	MaxTokens int           `json:"max_tokens"`
	Stream    bool          `json:"stream,omitempty"`
}

type anthMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"` // string or []contentBlock
}

type contentBlock struct {
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Input     any    `json:"input,omitempty"`
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
}

type anthTool struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	InputSchema types.JSONSchema `json:"input_schema"`
}

type messagesResponse struct {
	Content    []contentBlock `json:"content"`
	StopReason string         `json:"stop_reason"`
	Usage      struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

func (p *Provider) setHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", p.apiKey)
	req.Header.Set("anthropic-version", anthropicVersion)
}

func (p *Provider) buildRequest(req types.CompletionRequest, stream bool) ([]byte, error) {
	system, msgs := convertMessages(req.Messages)
	if req.SystemPrompt != "" && system == "" {
		system = req.SystemPrompt
	}

	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = 4096
	}

	body := messagesRequest{
		Model:     p.model,
		Messages:  msgs,
		System:    system,
		MaxTokens: maxTokens,
		Stream:    stream,
	}
	for _, t := range req.Tools {
		body.Tools = append(body.Tools, anthTool{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: t.Parameters,
		})
	}
	return json.Marshal(body)
}

// convertMessages maps the provider-neutral history onto Anthropic's format:
// assistant tool calls become tool_use blocks, and tool results become
// tool_result blocks inside a user turn (consecutive results share one turn).
func convertMessages(in []types.Message) (string, []anthMessage) {
	var system string
	var out []anthMessage
	for _, m := range in {
		switch m.Role {
		case types.RoleSystem:
			system = m.Content
		case types.RoleTool:
			block := contentBlock{Type: "tool_result", ToolUseID: m.ToolCallID, Content: m.Content}
			if n := len(out); n > 0 && out[n-1].Role == "user" {
				if blocks, ok := out[n-1].Content.([]contentBlock); ok && len(blocks) > 0 && blocks[0].Type == "tool_result" {
					out[n-1].Content = append(blocks, block)
					continue
				}
			}
			out = append(out, anthMessage{Role: "user", Content: []contentBlock{block}})
		case types.RoleAssistant:
			if len(m.ToolCalls) == 0 {
				// Anthropic rejects empty assistant turns (e.g. a cancelled stream).
				if strings.TrimSpace(m.Content) != "" {
					out = append(out, anthMessage{Role: "assistant", Content: m.Content})
				}
				continue
			}
			var blocks []contentBlock
			if m.Content != "" {
				blocks = append(blocks, contentBlock{Type: "text", Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				input := json.RawMessage(tc.Function.Arguments)
				if !json.Valid(input) || len(input) == 0 {
					input = json.RawMessage("{}")
				}
				blocks = append(blocks, contentBlock{Type: "tool_use", ID: tc.ID, Name: tc.Function.Name, Input: input})
			}
			out = append(out, anthMessage{Role: "assistant", Content: blocks})
		default:
			out = append(out, anthMessage{Role: string(m.Role), Content: m.Content})
		}
	}
	return system, out
}

func (p *Provider) convertResponse(r *messagesResponse) *types.CompletionResponse {
	msg := types.Message{Role: types.RoleAssistant}
	for _, block := range r.Content {
		switch block.Type {
		case "text":
			msg.Content += block.Text
		case "tool_use":
			argsJSON, _ := json.Marshal(block.Input)
			msg.ToolCalls = append(msg.ToolCalls, types.ToolCall{
				ID:   block.ID,
				Type: "function",
				Function: types.ToolCallFunction{
					Name:      block.Name,
					Arguments: string(argsJSON),
				},
			})
		}
	}
	return &types.CompletionResponse{
		Message:    msg,
		StopReason: r.StopReason,
		Usage: types.TokenUsage{
			InputTokens:  r.Usage.InputTokens,
			OutputTokens: r.Usage.OutputTokens,
			TotalTokens:  r.Usage.InputTokens + r.Usage.OutputTokens,
		},
	}
}

// SSE event types Anthropic uses.
type sseEvent struct {
	Type  string    `json:"type"`
	Index int       `json:"index"`
	Delta *sseDelta `json:"delta,omitempty"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type sseDelta struct {
	Type        string `json:"type"`
	Text        string `json:"text,omitempty"`
	PartialJSON string `json:"partial_json,omitempty"`
}

func (p *Provider) readSSEStream(ctx context.Context, body io.Reader, ch chan<- types.StreamEvent) {
	scanner := bufio.NewScanner(body)
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			ch <- types.StreamEvent{Err: ctx.Err()}
			return
		default:
		}

		line := scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			continue
		}
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")

		var evt sseEvent
		if err := json.Unmarshal([]byte(data), &evt); err != nil {
			continue
		}

		switch evt.Type {
		case "content_block_delta":
			if evt.Delta != nil && evt.Delta.Type == "text_delta" {
				ch <- types.StreamEvent{Delta: evt.Delta.Text}
			}
		case "message_stop":
			ch <- types.StreamEvent{Done: true}
			return
		case "error":
			msg := "unknown stream error"
			if evt.Error != nil {
				msg = evt.Error.Type + ": " + evt.Error.Message
			}
			ch <- types.StreamEvent{Err: fmt.Errorf("anthropic: %s", msg)}
			return
		}
	}
	if err := scanner.Err(); err != nil {
		ch <- types.StreamEvent{Err: fmt.Errorf("anthropic: stream read: %w", err)}
	}
}
