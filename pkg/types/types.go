// Package types defines shared public types used across aicli.
package types

// Role represents a conversation participant role.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is a single conversation turn.
type Message struct {
	Role       Role       `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

// ToolCall represents an LLM-requested tool invocation.
type ToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"` // always "function"
	Function ToolCallFunction `json:"function"`
}

// ToolCallFunction holds the function name and raw JSON arguments.
type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // raw JSON
}

// Tool defines a callable function the LLM can invoke.
type Tool struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Parameters  JSONSchema `json:"parameters"`
}

// JSONSchema is a simplified JSON Schema for tool parameters.
type JSONSchema struct {
	Type        string                `json:"type"`
	Properties  map[string]JSONSchema `json:"properties,omitempty"`
	Required    []string              `json:"required,omitempty"`
	Items       *JSONSchema           `json:"items,omitempty"`
	Enum        []any                 `json:"enum,omitempty"`
	Description string                `json:"description,omitempty"`
}

// StreamEvent is a single chunk from a streaming LLM response.
type StreamEvent struct {
	Delta    string    // text delta
	ToolCall *ToolCall // non-nil when a tool call chunk arrives
	Done     bool      // true on final event
	Err      error     // non-nil on stream error
}

// ToolResult holds the output of a tool execution.
type ToolResult struct {
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name"`
	Content    string `json:"content"`
	IsError    bool   `json:"is_error,omitempty"`
}

// TokenUsage tracks token consumption for a request.
type TokenUsage struct {
	InputTokens  int
	OutputTokens int
	TotalTokens  int
	CostUSD      float64
}

// ModelInfo describes an available model.
type ModelInfo struct {
	ID              string
	Name            string
	ContextLength   int
	InputCostPer1k  float64
	OutputCostPer1k float64
}

// CompletionRequest is the normalized request sent to any LLM provider.
type CompletionRequest struct {
	Messages    []Message
	Tools       []Tool
	MaxTokens   int
	Temperature float64
	// SystemPrompt is prepended as a system message if Messages[0].Role != system.
	SystemPrompt string
}

// CompletionResponse is the normalized response from any LLM provider.
type CompletionResponse struct {
	Message    Message
	Usage      TokenUsage
	StopReason string // "stop" | "tool_calls" | "length" | "error"
}
