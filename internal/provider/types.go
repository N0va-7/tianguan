// Package provider defines the vendor-neutral LLM interface used by sessions.
package provider

import (
	"context"
	"encoding/json"
)

// Provider is the single abstraction every model backend implements.
type Provider interface {
	ID() string
	Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error)
	ChatStream(ctx context.Context, req *ChatRequest, emit func(StreamChunk)) (*ChatResponse, error)
	Models(ctx context.Context) ([]ModelInfo, error)
}

type ChatRequest struct {
	Model          string         `json:"model"`
	System         string         `json:"system,omitempty"`
	Messages       []Message      `json:"messages"`
	Tools          []ToolSchema   `json:"tools,omitempty"`
	MaxTokens      int            `json:"max_tokens,omitempty"`
	Temperature    *float64       `json:"temperature,omitempty"`
	ResponseSchema map[string]any `json:"response_schema,omitempty"`
}

type ChatResponse struct {
	Message    Message    `json:"message"`
	StopReason string     `json:"stop_reason"`
	Usage      TokenUsage `json:"usage"`
}

type Message struct {
	Role  string `json:"role"`
	Parts []Part `json:"parts"`
}

type Part struct {
	Type       string      `json:"type"` // text|tool_call|tool_result
	Text       string      `json:"text,omitempty"`
	ToolCall   *ToolCall   `json:"tool_call,omitempty"`
	ToolResult *ToolResult `json:"tool_result,omitempty"`
}

type ToolCall struct {
	ID   string         `json:"id"`
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

type ToolResult struct {
	CallID  string `json:"call_id"`
	Success bool   `json:"success"`
	Output  any    `json:"output,omitempty"`
	Error   string `json:"error,omitempty"`
}

type ToolSchema struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"input_schema"`
}

type TokenUsage struct {
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
}

func (u *TokenUsage) Add(v TokenUsage) {
	u.InputTokens += v.InputTokens
	u.OutputTokens += v.OutputTokens
	u.CostUSD += v.CostUSD
}

type StreamChunk struct {
	Type  string     `json:"type"` // text_delta|tool_use_delta|usage|error|done
	Delta string     `json:"delta,omitempty"`
	Err   string     `json:"error,omitempty"`
	Usage TokenUsage `json:"usage,omitempty"`
}

type ModelInfo struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name,omitempty"`
}

// Text concatenates all text parts in a message.
func (m Message) Text() string {
	out := ""
	for _, p := range m.Parts {
		if p.Type == "text" {
			out += p.Text
		}
	}
	return out
}

// ToolCalls extracts tool call parts in order.
func (m Message) ToolCalls() []ToolCall {
	calls := make([]ToolCall, 0)
	for _, p := range m.Parts {
		if p.Type == "tool_call" && p.ToolCall != nil {
			calls = append(calls, *p.ToolCall)
		}
	}
	return calls
}

// MarshalObject normalizes arbitrary JSON-like data for persistence.
func MarshalObject(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return `{"error":"unserializable"}`
	}
	return string(data)
}
