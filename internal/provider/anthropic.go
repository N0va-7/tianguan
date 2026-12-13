package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

const anthropicAPIVersion = "2023-06-01"

// Anthropic implements Provider against the Anthropic Messages API.
type Anthropic struct {
	id      string
	apiKey  string
	baseURL string
	client  *http.Client
}

func NewAnthropic(id, apiKey, baseURL string) *Anthropic {
	if baseURL == "" {
		baseURL = "https://api.anthropic.com"
	}
	return &Anthropic{
		id:      id,
		apiKey:  apiKey,
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 120 * time.Second},
	}
}

func (p *Anthropic) ID() string { return p.id }

func (p *Anthropic) messagesURL() string {
	if strings.HasSuffix(p.baseURL, "/v1") {
		return p.baseURL + "/messages"
	}
	return p.baseURL + "/v1/messages"
}

func (p *Anthropic) Models(ctx context.Context) ([]ModelInfo, error) {
	return []ModelInfo{
		{ID: "claude-sonnet-4-5", DisplayName: "Claude Sonnet 4.5"},
		{ID: "claude-haiku-4-5", DisplayName: "Claude Haiku 4.5"},
		{ID: "claude-opus-4-1", DisplayName: "Claude Opus 4.1"},
	}, nil
}

func (p *Anthropic) Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error) {
	resp, err := p.send(ctx, req, false)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	return decodeAnthropicResponse(data, req.Model)
}

func (p *Anthropic) ChatStream(ctx context.Context, req *ChatRequest, emit func(StreamChunk)) (*ChatResponse, error) {
	resp, err := p.send(ctx, req, true)
	if err != nil {
		if emit != nil {
			emit(StreamChunk{Type: "error", Err: err.Error()})
		}
		return nil, err
	}
	defer resp.Body.Close()

	contentType := resp.Header.Get("content-type")
	if !strings.Contains(contentType, "text/event-stream") {
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return nil, err
		}
		decoded, err := decodeAnthropicResponse(data, req.Model)
		if err == nil && emit != nil {
			if text := decoded.Message.Text(); text != "" {
				emit(StreamChunk{Type: "text_delta", Delta: text})
			}
			emit(StreamChunk{Type: "usage", Usage: decoded.Usage})
			emit(StreamChunk{Type: "done"})
		}
		return decoded, err
	}
	return p.readSSE(ctx, resp.Body, req.Model, emit)
}

func (p *Anthropic) send(ctx context.Context, req *ChatRequest, stream bool) (*http.Response, error) {
	if p.apiKey == "" {
		return nil, fmt.Errorf("anthropic provider %q has no API key", p.id)
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	body := map[string]any{
		"model":      req.Model,
		"max_tokens": maxTokens,
		"messages":   anthropicMessages(req.Messages),
	}
	if stream {
		body["stream"] = true
	}
	if req.System != "" {
		body["system"] = req.System
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			tools = append(tools, map[string]any{
				"name":         t.Name,
				"description":  t.Description,
				"input_schema": t.InputSchema,
			})
		}
		body["tools"] = tools
		body["tool_choice"] = map[string]any{"type": "auto"}
	}

	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.messagesURL(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("content-type", "application/json")
	httpReq.Header.Set("x-api-key", p.apiKey)
	httpReq.Header.Set("anthropic-version", anthropicAPIVersion)
	if stream {
		httpReq.Header.Set("accept", "text/event-stream")
	}

	httpResp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		defer httpResp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(httpResp.Body, 4<<20))
		return nil, fmt.Errorf("anthropic API %s: %s", httpResp.Status, strings.TrimSpace(string(data)))
	}
	return httpResp, nil
}

type anthropicUsageWire struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type anthropicBlockState struct {
	typeName  string
	text      strings.Builder
	id        string
	name      string
	startJSON string
	jsonDelta strings.Builder
}

func (p *Anthropic) readSSE(ctx context.Context, body io.Reader, model string, emit func(StreamChunk)) (*ChatResponse, error) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	blocks := map[int]*anthropicBlockState{}
	var usage anthropicUsageWire
	var stopReason string
	var streamErr error

	eventName := ""
	var eventData strings.Builder
	dispatch := func() bool {
		data := eventData.String()
		name := eventName
		eventName = ""
		eventData.Reset()
		if data == "" {
			return true
		}
		switch name {
		case "message_start":
			var ev struct {
				Message struct {
					Usage anthropicUsageWire `json:"usage"`
				} `json:"message"`
			}
			if json.Unmarshal([]byte(data), &ev) == nil {
				usage.InputTokens = ev.Message.Usage.InputTokens
				usage.OutputTokens = ev.Message.Usage.OutputTokens
			}
		case "content_block_start":
			var ev struct {
				Index        int `json:"index"`
				ContentBlock struct {
					Type  string          `json:"type"`
					Text  string          `json:"text"`
					ID    string          `json:"id"`
					Name  string          `json:"name"`
					Input json.RawMessage `json:"input"`
				} `json:"content_block"`
			}
			if err := json.Unmarshal([]byte(data), &ev); err == nil {
				block := &anthropicBlockState{typeName: ev.ContentBlock.Type, id: ev.ContentBlock.ID, name: ev.ContentBlock.Name}
				block.text.WriteString(ev.ContentBlock.Text)
				if len(ev.ContentBlock.Input) > 0 {
					block.startJSON = string(ev.ContentBlock.Input)
				}
				blocks[ev.Index] = block
			}
		case "content_block_delta":
			var ev struct {
				Index int `json:"index"`
				Delta struct {
					Type        string `json:"type"`
					Text        string `json:"text"`
					PartialJSON string `json:"partial_json"`
				} `json:"delta"`
			}
			if err := json.Unmarshal([]byte(data), &ev); err == nil {
				block := blocks[ev.Index]
				if block == nil {
					block = &anthropicBlockState{typeName: "text"}
					blocks[ev.Index] = block
				}
				switch ev.Delta.Type {
				case "text_delta":
					block.text.WriteString(ev.Delta.Text)
					if emit != nil && ev.Delta.Text != "" {
						emit(StreamChunk{Type: "text_delta", Delta: ev.Delta.Text})
					}
				case "input_json_delta":
					block.jsonDelta.WriteString(ev.Delta.PartialJSON)
				}
			}
		case "message_delta":
			var ev struct {
				Delta struct {
					StopReason string `json:"stop_reason"`
				} `json:"delta"`
				Usage anthropicUsageWire `json:"usage"`
			}
			if json.Unmarshal([]byte(data), &ev) == nil {
				if ev.Delta.StopReason != "" {
					stopReason = ev.Delta.StopReason
				}
				if ev.Usage.InputTokens != 0 {
					usage.InputTokens = ev.Usage.InputTokens
				}
				if ev.Usage.OutputTokens != 0 {
					usage.OutputTokens = ev.Usage.OutputTokens
				}
			}
		case "error":
			var ev struct {
				Error struct {
					Type    string `json:"type"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(data), &ev) == nil && ev.Error.Message != "" {
				streamErr = fmt.Errorf("anthropic stream %s: %s", ev.Error.Type, ev.Error.Message)
			} else {
				streamErr = fmt.Errorf("anthropic stream error: %s", data)
			}
			if emit != nil {
				emit(StreamChunk{Type: "error", Err: streamErr.Error()})
			}
			return false
		}
		return true
	}

	for scanner.Scan() {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		line := scanner.Text()
		if line == "" {
			if !dispatch() {
				return nil, streamErr
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if value, ok := strings.CutPrefix(line, "event: "); ok {
			eventName = value
			continue
		}
		if value, ok := strings.CutPrefix(line, "data: "); ok {
			if eventData.Len() > 0 {
				eventData.WriteByte('\n')
			}
			eventData.WriteString(value)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if eventData.Len() > 0 && !dispatch() {
		return nil, streamErr
	}
	if streamErr != nil {
		return nil, streamErr
	}

	indexes := make([]int, 0, len(blocks))
	for index := range blocks {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	msg := Message{Role: "assistant"}
	for _, index := range indexes {
		block := blocks[index]
		switch block.typeName {
		case "text":
			if block.text.Len() > 0 {
				msg.Parts = append(msg.Parts, Part{Type: "text", Text: block.text.String()})
			}
		case "tool_use":
			raw := block.jsonDelta.String()
			if raw == "" {
				raw = block.startJSON
			}
			args := map[string]any{}
			if raw != "" && raw != "{}" {
				if err := json.Unmarshal([]byte(raw), &args); err != nil {
					return nil, fmt.Errorf("decode streamed tool input for %s: %w", block.name, err)
				}
			}
			msg.Parts = append(msg.Parts, Part{Type: "tool_call", ToolCall: &ToolCall{ID: block.id, Name: block.name, Args: args}})
		}
	}
	finalUsage := TokenUsage{InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens}
	finalUsage.CostUSD = estimateAnthropicCost(model, finalUsage)
	if emit != nil {
		emit(StreamChunk{Type: "usage", Usage: finalUsage})
		emit(StreamChunk{Type: "done"})
	}
	return &ChatResponse{Message: msg, StopReason: stopReason, Usage: finalUsage}, nil
}

func decodeAnthropicResponse(data []byte, model string) (*ChatResponse, error) {
	var wire struct {
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
		StopReason string             `json:"stop_reason"`
		Usage      anthropicUsageWire `json:"usage"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return nil, fmt.Errorf("decode anthropic response: %w", err)
	}

	msg := Message{Role: "assistant"}
	for _, block := range wire.Content {
		switch block.Type {
		case "text":
			msg.Parts = append(msg.Parts, Part{Type: "text", Text: block.Text})
		case "tool_use":
			args := map[string]any{}
			if len(block.Input) > 0 {
				if err := json.Unmarshal(block.Input, &args); err != nil {
					return nil, fmt.Errorf("decode tool input for %s: %w", block.Name, err)
				}
			}
			msg.Parts = append(msg.Parts, Part{Type: "tool_call", ToolCall: &ToolCall{ID: block.ID, Name: block.Name, Args: args}})
		}
	}
	usage := TokenUsage{InputTokens: wire.Usage.InputTokens, OutputTokens: wire.Usage.OutputTokens}
	usage.CostUSD = estimateAnthropicCost(model, usage)
	return &ChatResponse{Message: msg, StopReason: wire.StopReason, Usage: usage}, nil
}

func anthropicMessages(messages []Message) []map[string]any {
	out := make([]map[string]any, 0, len(messages))
	for _, msg := range messages {
		role := msg.Role
		if role == "tool" {
			role = "user"
		}
		if role == "system" {
			continue
		}
		content := make([]map[string]any, 0, len(msg.Parts))
		for _, part := range msg.Parts {
			switch part.Type {
			case "text":
				if part.Text != "" {
					content = append(content, map[string]any{"type": "text", "text": part.Text})
				}
			case "tool_call":
				if part.ToolCall != nil {
					content = append(content, map[string]any{
						"type": "tool_use", "id": part.ToolCall.ID,
						"name": part.ToolCall.Name, "input": part.ToolCall.Args,
					})
				}
			case "tool_result":
				if part.ToolResult != nil {
					text := resultText(part.ToolResult)
					content = append(content, map[string]any{
						"type": "tool_result", "tool_use_id": part.ToolResult.CallID,
						"content": text, "is_error": !part.ToolResult.Success,
					})
				}
			}
		}
		if len(content) > 0 {
			out = append(out, map[string]any{"role": role, "content": content})
		}
	}
	return out
}

func resultText(r *ToolResult) string {
	if !r.Success {
		if r.Error != "" {
			return "error: " + r.Error
		}
		return "error: tool failed"
	}
	switch v := r.Output.(type) {
	case nil:
		return "success"
	case string:
		return v
	default:
		data, err := json.Marshal(v)
		if err != nil {
			return fmt.Sprint(v)
		}
		return string(data)
	}
}

func estimateAnthropicCost(model string, u TokenUsage) float64 {
	type price struct{ in, out float64 }
	prices := map[string]price{
		"claude-sonnet-4-5": {3, 15},
		"claude-haiku-4-5":  {1, 5},
		"claude-opus-4-1":   {15, 75},
	}
	p, ok := prices[model]
	if !ok {
		return 0
	}
	return float64(u.InputTokens)*p.in/1_000_000 + float64(u.OutputTokens)*p.out/1_000_000
}
