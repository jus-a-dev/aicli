// Package openai implements the OpenAI (and OpenAI-compatible) provider.
package openai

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

const defaultBaseURL = "https://api.openai.com/v1"

// Provider implements providers.Provider for OpenAI-compatible APIs.
type Provider struct {
	name    string
	apiKey  string
	baseURL string
	model   string
	maxCtx  int
	client  *http.Client
}

// New creates a new OpenAI provider.
func New(name, apiKey, baseURL, model string) *Provider {
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	return &Provider{
		name:    name,
		apiKey:  apiKey,
		baseURL: strings.TrimRight(baseURL, "/"),
		model:   model,
		maxCtx:  128000,
		client:  &http.Client{Timeout: 120 * time.Second},
	}
}

func (p *Provider) Name() string          { return p.name }
func (p *Provider) MaxContextLength() int { return p.maxCtx }
func (p *Provider) TokenCount(text string) int {
	// Rough approximation: 1 token ≈ 4 chars
	return len(text) / 4
}

func (p *Provider) Models(ctx context.Context) ([]types.ModelInfo, error) {
	return []types.ModelInfo{
		{ID: "gpt-4o", Name: "GPT-4o", ContextLength: 128000, InputCostPer1k: 0.005, OutputCostPer1k: 0.015},
		{ID: "gpt-4o-mini", Name: "GPT-4o mini", ContextLength: 128000, InputCostPer1k: 0.00015, OutputCostPer1k: 0.0006},
		{ID: "o3", Name: "o3", ContextLength: 200000, InputCostPer1k: 0.01, OutputCostPer1k: 0.04},
	}, nil
}

func (p *Provider) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, "GET", p.baseURL+"/models", nil)
	if err != nil {
		return err
	}
	p.setHeaders(req)
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("openai: ping failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("openai: ping returned %d", resp.StatusCode)
	}
	return nil
}

// Complete sends a non-streaming chat completion request.
func (p *Provider) Complete(ctx context.Context, req types.CompletionRequest) (*types.CompletionResponse, error) {
	body, err := p.buildRequest(req, false)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, "POST", p.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	p.setHeaders(httpReq)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("openai: request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("openai: %d %s", resp.StatusCode, string(b))
	}

	var result chatCompletionResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("openai: decode response: %w", err)
	}
	return p.convertResponse(&result), nil
}

// Stream sends a streaming chat completion request and emits events on the returned channel.
func (p *Provider) Stream(ctx context.Context, req types.CompletionRequest) (<-chan types.StreamEvent, error) {
	body, err := p.buildRequest(req, true)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, "POST", p.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	p.setHeaders(httpReq)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("openai: stream request failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return nil, fmt.Errorf("openai: %d %s", resp.StatusCode, string(b))
	}

	ch := make(chan types.StreamEvent, 64)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		p.readSSEStream(ctx, resp.Body, ch)
	}()
	return ch, nil
}

// --- internal helpers ---

func (p *Provider) setHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
}

// chatRequest is the OpenAI request body.
type chatRequest struct {
	Model       string       `json:"model"`
	Messages    []oaiMessage `json:"messages"`
	Tools       []oaiTool    `json:"tools,omitempty"`
	Stream      bool         `json:"stream,omitempty"`
	MaxTokens   int          `json:"max_tokens,omitempty"`
	Temperature float64      `json:"temperature,omitempty"`
}

type oaiMessage struct {
	Role       string        `json:"role"`
	Content    any           `json:"content"` // string or null
	ToolCalls  []oaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	Name       string        `json:"name,omitempty"`
}

type oaiToolCall struct {
	ID       string              `json:"id"`
	Type     string              `json:"type"`
	Function oaiToolCallFunction `json:"function"`
}

type oaiToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type oaiTool struct {
	Type     string      `json:"type"`
	Function oaiFunction `json:"function"`
}

type oaiFunction struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Parameters  types.JSONSchema `json:"parameters"`
}

type chatCompletionResponse struct {
	Choices []struct {
		Message      oaiMessage `json:"message"`
		FinishReason string     `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

func (p *Provider) buildRequest(req types.CompletionRequest, stream bool) ([]byte, error) {
	msgs := p.convertMessages(req)
	tools := p.convertTools(req.Tools)

	body := chatRequest{
		Model:       p.model,
		Messages:    msgs,
		Stream:      stream,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
	}
	if len(tools) > 0 {
		body.Tools = tools
	}
	return json.Marshal(body)
}

func (p *Provider) convertMessages(req types.CompletionRequest) []oaiMessage {
	var msgs []oaiMessage

	if req.SystemPrompt != "" {
		if len(req.Messages) == 0 || req.Messages[0].Role != types.RoleSystem {
			msgs = append(msgs, oaiMessage{Role: "system", Content: req.SystemPrompt})
		}
	}

	for _, m := range req.Messages {
		om := oaiMessage{
			Role:       string(m.Role),
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
			Name:       m.Name,
		}
		for _, tc := range m.ToolCalls {
			om.ToolCalls = append(om.ToolCalls, oaiToolCall{
				ID:   tc.ID,
				Type: tc.Type,
				Function: oaiToolCallFunction{
					Name:      tc.Function.Name,
					Arguments: tc.Function.Arguments,
				},
			})
		}
		msgs = append(msgs, om)
	}
	return msgs
}

func (p *Provider) convertTools(tools []types.Tool) []oaiTool {
	out := make([]oaiTool, len(tools))
	for i, t := range tools {
		out[i] = oaiTool{
			Type: "function",
			Function: oaiFunction{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.Parameters,
			},
		}
	}
	return out
}

func (p *Provider) convertResponse(r *chatCompletionResponse) *types.CompletionResponse {
	if len(r.Choices) == 0 {
		return &types.CompletionResponse{}
	}
	ch := r.Choices[0]
	text, _ := ch.Message.Content.(string) // null on tool-call turns
	msg := types.Message{
		Role:    types.RoleAssistant,
		Content: text,
	}
	for _, tc := range ch.Message.ToolCalls {
		msg.ToolCalls = append(msg.ToolCalls, types.ToolCall{
			ID:   tc.ID,
			Type: tc.Type,
			Function: types.ToolCallFunction{
				Name:      tc.Function.Name,
				Arguments: tc.Function.Arguments,
			},
		})
	}
	return &types.CompletionResponse{
		Message:    msg,
		StopReason: ch.FinishReason,
		Usage: types.TokenUsage{
			InputTokens:  r.Usage.PromptTokens,
			OutputTokens: r.Usage.CompletionTokens,
			TotalTokens:  r.Usage.TotalTokens,
		},
	}
}

// streamDelta is the SSE chunk format for streaming.
type streamDelta struct {
	Choices []struct {
		Delta struct {
			Content   string        `json:"content"`
			ToolCalls []oaiToolCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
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
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if data == "[DONE]" {
			ch <- types.StreamEvent{Done: true}
			return
		}

		var delta streamDelta
		if err := json.Unmarshal([]byte(data), &delta); err != nil {
			continue
		}
		if len(delta.Choices) == 0 {
			continue
		}
		d := delta.Choices[0].Delta
		if d.Content != "" {
			ch <- types.StreamEvent{Delta: d.Content}
		}
		for i, tc := range d.ToolCalls {
			_ = i
			ch <- types.StreamEvent{
				ToolCall: &types.ToolCall{
					ID:   tc.ID,
					Type: tc.Type,
					Function: types.ToolCallFunction{
						Name:      tc.Function.Name,
						Arguments: tc.Function.Arguments,
					},
				},
			}
		}
	}
	if err := scanner.Err(); err != nil {
		ch <- types.StreamEvent{Err: fmt.Errorf("openai: stream read: %w", err)}
	}
}
