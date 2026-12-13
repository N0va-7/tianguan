package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"tianguan/internal/agent"
	"tianguan/internal/provider"
	"tianguan/internal/tool"
)

type ProviderForFunc func(def *agent.Definition, override *agent.ModelRef) (provider.Provider, string, error)

type Runner struct {
	Store           *Store
	Agents          *agent.Registry
	Tools           *tool.Registry
	ProviderFor     ProviderForFunc
	MaxSteps        int
	ToolOutputBytes int
	// Runtime is exposed to tools that need runtime services (notably
	// delegate_task). It is intentionally typed as any to avoid package cycles.
	Runtime any

	mu       sync.Mutex
	runLocks map[string]*sync.Mutex
	agentMu  sync.RWMutex
}

type RunOptions struct {
	ModelOverride   *agent.ModelRef
	MaxSteps        int
	MaxBudgetUSD    float64
	Permission      *tool.PermissionChecker
	AllowedTools    []string
	DisallowedTools []string
	ResponseSchema  map[string]any
	Emit            func(Event)
	// Depth is internal delegation state. Root sessions are depth 0.
	Depth int
}

type Event struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

type RunResult struct {
	Success    bool                `json:"success"`
	Result     string              `json:"result"`
	SessionID  string              `json:"session_id"`
	Usage      provider.TokenUsage `json:"usage"`
	Steps      int                 `json:"steps"`
	StopReason string              `json:"stop_reason,omitempty"`
}

func NewRunner(store *Store, agents *agent.Registry, tools *tool.Registry, providerFor ProviderForFunc) *Runner {
	return &Runner{
		Store: store, Agents: agents, Tools: tools, ProviderFor: providerFor,
		MaxSteps: 40, ToolOutputBytes: 51200, runLocks: map[string]*sync.Mutex{},
	}
}

func (r *Runner) SetAgents(agents *agent.Registry) {
	r.agentMu.Lock()
	r.Agents = agents
	r.agentMu.Unlock()
}

func (r *Runner) lockFor(sessionID string) *sync.Mutex {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.runLocks == nil {
		r.runLocks = map[string]*sync.Mutex{}
	}
	lock, ok := r.runLocks[sessionID]
	if !ok {
		lock = &sync.Mutex{}
		r.runLocks[sessionID] = lock
	}
	return lock
}

func (r *Runner) Run(ctx context.Context, sessionID, prompt string, opts RunOptions) (*RunResult, error) {
	r.agentMu.RLock()
	agents := r.Agents
	r.agentMu.RUnlock()
	sess, err := r.Store.Get(sessionID)
	if err != nil {
		return nil, fmt.Errorf("load session: %w", err)
	}
	def, ok := agents.Get(sess.Agent)
	if !ok {
		return nil, fmt.Errorf("agent %q not found", sess.Agent)
	}
	lock := r.lockFor(sessionID)
	if !lock.TryLock() {
		return nil, fmt.Errorf("session %s is busy", sessionID)
	}
	defer lock.Unlock()

	if opts.Permission == nil {
		opts.Permission, _ = tool.NewPermissionChecker(tool.ModeDefault, nil, nil, true)
	}
	maxSteps := opts.MaxSteps
	if maxSteps <= 0 {
		maxSteps = r.MaxSteps
	}
	if maxSteps <= 0 {
		maxSteps = 40
	}
	prov, model, err := r.ProviderFor(def, opts.ModelOverride)
	if err != nil {
		return nil, err
	}
	toolSchemas, available := r.schemasFor(def, opts)

	if sess.Title == "" || strings.HasPrefix(sess.Title, "session ") {
		title := strings.TrimSpace(prompt)
		if len(title) > 60 {
			title = title[:60]
		}
		_ = r.Store.SetTitle(sessionID, title)
	}
	if _, err := r.Store.AppendMessage(sessionID, "user", []provider.Part{{Type: "text", Text: prompt}}); err != nil {
		return nil, err
	}

	usage := sess.Usage
	if err := r.Store.SetStatus(sessionID, StatusBusy, usage); err != nil {
		return nil, err
	}
	emit(opts.Emit, "session.status", map[string]any{"session_id": sessionID, "status": StatusBusy, "usage": usage})
	finish := func() {
		finalStatus := StatusIdle
		if errors.Is(ctx.Err(), context.Canceled) {
			finalStatus = StatusAborted
		}
		_ = r.Store.SetStatus(sessionID, finalStatus, usage)
		emit(opts.Emit, "session.status", map[string]any{"session_id": sessionID, "status": finalStatus, "usage": usage})
	}
	defer finish()

	var finalText, stopReason string
	steps := 0
	for step := 1; step <= maxSteps; step++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if opts.MaxBudgetUSD > 0 && usage.CostUSD >= opts.MaxBudgetUSD {
			return nil, fmt.Errorf("max budget %.4f USD reached", opts.MaxBudgetUSD)
		}
		stored, err := r.Store.Messages(sessionID)
		if err != nil {
			return nil, err
		}
		req := &provider.ChatRequest{
			Model:          model,
			System:         agent.BuildSystemPrompt(def, agents),
			Messages:       toProviderMessages(stored),
			Tools:          toolSchemas,
			MaxTokens:      4096,
			ResponseSchema: opts.ResponseSchema,
		}
		resp, err := prov.ChatStream(ctx, req, func(chunk provider.StreamChunk) {
			switch chunk.Type {
			case "text_delta":
				emit(opts.Emit, "session.delta", map[string]any{"session_id": sessionID, "delta": chunk.Delta})
			case "error":
				emit(opts.Emit, "error", map[string]any{"session_id": sessionID, "error": chunk.Err})
			}
		})
		if err != nil {
			return nil, fmt.Errorf("provider %s: %w", prov.ID(), err)
		}
		steps = step
		usage.Add(resp.Usage)
		_ = r.Store.SetStatus(sessionID, StatusBusy, usage)

		if len(resp.Message.Parts) > 0 {
			assistant, err := r.Store.AppendMessage(sessionID, "assistant", resp.Message.Parts)
			if err != nil {
				return nil, err
			}
			for _, part := range resp.Message.Parts {
				emit(opts.Emit, "session.part", map[string]any{"session_id": sessionID, "message_id": assistant.ID, "part": eventPart(part)})
			}
		}

		calls := resp.Message.ToolCalls()
		finalText = resp.Message.Text()
		stopReason = resp.StopReason
		if len(calls) == 0 {
			return &RunResult{Success: true, Result: finalText, SessionID: sessionID, Usage: deltaUsage(sess.Usage, usage), Steps: steps, StopReason: stopReason}, nil
		}

		resultParts := make([]provider.Part, 0, len(calls))
		for _, call := range calls {
			emit(opts.Emit, "tool.call", map[string]any{"session_id": sessionID, "tool": call.Name, "call_id": call.ID, "args_digest": toolArgsDigest(call.Args)})
			started := time.Now()
			res := r.executeCallWithRuntime(ctx, sess, def, available, call, opts)
			durationMS := time.Since(started).Milliseconds()
			part := provider.Part{Type: "tool_result", ToolResult: &provider.ToolResult{CallID: call.ID, Success: res.Success, Output: res.Output, Error: res.Error}}
			resultParts = append(resultParts, part)
			emit(opts.Emit, "tool.result", map[string]any{"session_id": sessionID, "tool": call.Name, "call_id": call.ID, "success": res.Success, "error": res.Error, "duration_ms": durationMS})
		}
		toolMsg, err := r.Store.AppendMessage(sessionID, "tool", resultParts)
		if err != nil {
			return nil, err
		}
		for _, part := range resultParts {
			emit(opts.Emit, "session.part", map[string]any{"session_id": sessionID, "message_id": toolMsg.ID, "part": eventPart(part)})
		}
	}
	return nil, fmt.Errorf("max steps %d reached", maxSteps)
}

func (r *Runner) schemasFor(def *agent.Definition, opts RunOptions) ([]provider.ToolSchema, map[string]tool.Tool) {
	selected := r.Tools.Select(def.Tools, opts.DisallowedTools)
	if len(opts.AllowedTools) > 0 {
		filtered := selected[:0]
		for _, t := range selected {
			if tool.MatchesAny(opts.AllowedTools, t.Info().Name) {
				filtered = append(filtered, t)
			}
		}
		selected = filtered
	}
	available := map[string]tool.Tool{}
	out := make([]provider.ToolSchema, 0, len(selected))
	for _, t := range selected {
		info := t.Info()
		available[info.Name] = t
		out = append(out, provider.ToolSchema{Name: info.Name, Description: info.Description, InputSchema: t.Schema()})
	}
	return out, available
}

func (r *Runner) executeCall(ctx context.Context, sess *Session, def *agent.Definition, available map[string]tool.Tool, call provider.ToolCall, perm *tool.PermissionChecker) *tool.Result {
	return r.executeCallWithRuntime(ctx, sess, def, available, call, RunOptions{Permission: perm})
}

func (r *Runner) executeCallWithRuntime(ctx context.Context, sess *Session, def *agent.Definition, available map[string]tool.Tool, call provider.ToolCall, opts RunOptions) *tool.Result {
	perm := opts.Permission
	if perm == nil {
		perm, _ = tool.NewPermissionChecker(tool.ModeDefault, nil, nil, true)
	}
	t, ok := available[call.Name]
	if !ok {
		if _, registered := r.Tools.Get(call.Name); registered {
			return &tool.Result{Success: false, Error: fmt.Sprintf("tool %q is not available to this agent or CLI tool selection", call.Name)}
		}
		return &tool.Result{Success: false, Error: fmt.Sprintf("unknown tool %q", call.Name)}
	}
	info := t.Info()
	if ok, reason := perm.Permitted(info); !ok {
		return &tool.Result{Success: false, Error: reason}
	}
	if err := tool.ValidateArgs(t.Schema(), call.Args); err != nil {
		return &tool.Result{Success: false, Error: err.Error()}
	}
	timeout := 90 * time.Second
	if call.Name == "delegate_task" {
		timeout = 10 * time.Minute
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	limit := r.ToolOutputBytes
	if limit <= 0 {
		limit = 51200
	}
	delegation := &tool.DelegationOptions{
		MaxSteps:        opts.MaxSteps,
		MaxBudgetUSD:    opts.MaxBudgetUSD,
		AllowedTools:    append([]string(nil), opts.AllowedTools...),
		DisallowedTools: append([]string(nil), opts.DisallowedTools...),
		Emit: func(ev tool.Event) {
			emit(opts.Emit, ev.Type, ev.Data)
		},
	}
	if opts.ModelOverride != nil {
		delegation.ModelProvider = opts.ModelOverride.Provider
		delegation.Model = opts.ModelOverride.Model
	}
	toolCtx := &tool.Context{
		SessionID:  sess.ID,
		AgentName:  def.Name,
		WorkDir:    sess.WorkDir,
		CaseID:     sess.CaseID,
		Perm:       perm,
		Runtime:    r.Runtime,
		Depth:      opts.Depth,
		Delegation: delegation,
	}
	toolCtx.Emit = func(ev tool.Event) {
		emit(opts.Emit, ev.Type, ev.Data)
	}
	res, err := t.Execute(execCtx, toolCtx, call.Args)
	if err != nil {
		return &tool.Result{Success: false, Error: err.Error()}
	}
	if res == nil {
		return &tool.Result{Success: false, Error: "tool returned nil result"}
	}
	if text, ok := res.Output.(string); ok {
		res.Output = tool.Truncate(text, limit)
	}
	return res
}

func toolArgsDigest(args map[string]any) string {
	data, err := json.Marshal(args)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:16]
}

func toProviderMessages(stored []StoredMessage) []provider.Message {
	out := make([]provider.Message, 0, len(stored))
	for _, msg := range stored {
		out = append(out, provider.Message{Role: msg.Role, Parts: msg.Parts})
	}
	return out
}

func emit(fn func(Event), typ string, data map[string]any) {
	if fn != nil {
		fn(Event{Type: typ, Data: data})
	}
}

func eventPart(p provider.Part) map[string]any {
	switch p.Type {
	case "text":
		return map[string]any{"type": "text", "text": p.Text}
	case "tool_call":
		if p.ToolCall != nil {
			return map[string]any{"type": "tool_call", "call_id": p.ToolCall.ID, "tool": p.ToolCall.Name, "args": p.ToolCall.Args}
		}
	case "tool_result":
		if p.ToolResult != nil {
			return map[string]any{"type": "tool_result", "call_id": p.ToolResult.CallID, "success": p.ToolResult.Success, "output": p.ToolResult.Output, "error": p.ToolResult.Error}
		}
	}
	return map[string]any{"type": p.Type}
}

func deltaUsage(base, current provider.TokenUsage) provider.TokenUsage {
	return provider.TokenUsage{
		InputTokens:  current.InputTokens - base.InputTokens,
		OutputTokens: current.OutputTokens - base.OutputTokens,
		CostUSD:      current.CostUSD - base.CostUSD,
	}
}
