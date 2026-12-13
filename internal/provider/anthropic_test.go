package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAnthropicChatMapsToolsMessagesAndResponse(t *testing.T) {
	var request map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path: %s", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "test-key" {
			t.Errorf("missing api key header")
		}
		if r.Header.Get("anthropic-version") == "" {
			t.Errorf("missing anthropic version")
		}
		data, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(data, &request); err != nil {
			t.Errorf("request json: %v", err)
		}
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{
			"content":[
				{"type":"text","text":"I will inspect it."},
				{"type":"tool_use","id":"toolu_1","name":"file_read","input":{"path":"a.txt"}}
			],
			"stop_reason":"tool_use",
			"usage":{"input_tokens":10,"output_tokens":5}
		}`))
	}))
	defer server.Close()

	p := NewAnthropic("anthropic", "test-key", server.URL)
	resp, err := p.Chat(context.Background(), &ChatRequest{
		Model:  "claude-sonnet-4-5",
		System: "system prompt",
		Messages: []Message{
			{Role: "user", Parts: []Part{{Type: "text", Text: "inspect a.txt"}}},
			{Role: "assistant", Parts: []Part{{Type: "tool_call", ToolCall: &ToolCall{ID: "old", Name: "file_read", Args: map[string]any{"path": "a.txt"}}}}},
			{Role: "tool", Parts: []Part{{Type: "tool_result", ToolResult: &ToolResult{CallID: "old", Success: true, Output: "contents"}}}},
		},
		Tools: []ToolSchema{{Name: "file_read", Description: "read", InputSchema: map[string]any{"type": "object"}}},
	})
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if resp.Message.Text() != "I will inspect it." {
		t.Fatalf("text: %q", resp.Message.Text())
	}
	calls := resp.Message.ToolCalls()
	if len(calls) != 1 || calls[0].Name != "file_read" || calls[0].Args["path"] != "a.txt" {
		t.Fatalf("calls: %+v", calls)
	}
	if resp.Usage.InputTokens != 10 || resp.Usage.OutputTokens != 5 || resp.Usage.CostUSD == 0 {
		t.Fatalf("usage: %+v", resp.Usage)
	}

	if request["system"] != "system prompt" {
		t.Fatalf("system missing: %v", request)
	}
	tools := request["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["input_schema"] == nil {
		t.Fatalf("tools mapping: %#v", request["tools"])
	}
	messages := request["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("want 3 messages, got %#v", messages)
	}
	toolMsg := messages[2].(map[string]any)
	if toolMsg["role"] != "user" {
		t.Fatalf("tool results must be user role for anthropic: %#v", toolMsg)
	}
	content := toolMsg["content"].([]any)[0].(map[string]any)
	if content["type"] != "tool_result" || content["tool_use_id"] != "old" {
		t.Fatalf("tool_result mapping: %#v", content)
	}
}

func TestAnthropicChatStreamParsesSSEAndToolInput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]any
		data, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(data, &request); err != nil {
			t.Errorf("request json: %v", err)
		}
		if request["stream"] != true {
			t.Errorf("stream flag missing: %#v", request["stream"])
		}
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(`event: message_start
data: {"message":{"usage":{"input_tokens":11,"output_tokens":0}}}

event: content_block_start
data: {"index":0,"content_block":{"type":"text","text":"hel"}}

event: content_block_delta
data: {"index":0,"delta":{"type":"text_delta","text":"lo"}}

event: content_block_stop
data: {"index":0}

event: content_block_start
data: {"index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"file_read","input":{}}}

event: content_block_delta
data: {"index":1,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"a"}}

event: content_block_delta
data: {"index":1,"delta":{"type":"input_json_delta","partial_json":".txt\"}"}}

event: content_block_stop
data: {"index":1}

event: message_delta
data: {"delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":7}}

event: message_stop
data: {}

`))
	}))
	defer server.Close()

	p := NewAnthropic("anthropic", "test-key", server.URL)
	var chunks []StreamChunk
	resp, err := p.ChatStream(context.Background(), &ChatRequest{Model: "claude-sonnet-4-5", Messages: []Message{{Role: "user", Parts: []Part{{Type: "text", Text: "hi"}}}}}, func(c StreamChunk) {
		chunks = append(chunks, c)
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if resp.Message.Text() != "hello" {
		t.Fatalf("text: %q", resp.Message.Text())
	}
	calls := resp.Message.ToolCalls()
	if len(calls) != 1 || calls[0].Args["path"] != "a.txt" {
		t.Fatalf("calls: %+v", calls)
	}
	if resp.StopReason != "tool_use" || resp.Usage.InputTokens != 11 || resp.Usage.OutputTokens != 7 {
		t.Fatalf("response: %+v", resp)
	}
	if len(chunks) == 0 || chunks[0].Type != "text_delta" || chunks[0].Delta != "lo" {
		t.Fatalf("chunks: %+v", chunks)
	}
	if chunks[len(chunks)-1].Type != "done" {
		t.Fatalf("last chunk: %+v", chunks[len(chunks)-1])
	}
}
