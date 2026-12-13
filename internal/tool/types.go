// Package tool defines the registry, execution context and permission model
// shared by agent sessions and future workflow nodes.
package tool

import (
	"context"
	"encoding/json"
)

type Tool interface {
	Info() Info
	Schema() map[string]any
	Execute(ctx context.Context, tc *Context, args map[string]any) (*Result, error)
}

type Info struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Group       string `json:"group,omitempty"`
	// Permission is the intrinsic risk class: safe|edit|execute.
	Permission string `json:"permission"`
}

type Context struct {
	SessionID string
	AgentName string
	WorkDir   string
	CaseID    *string
	Perm      *PermissionChecker
	Emit      func(Event)
	Runtime   any
	// Depth is the delegation depth of the session executing this tool. The
	// root session is depth 0; delegate_task increments it for child sessions.
	Depth int
	// Delegation carries the effective run limits/tool selection into child
	// sessions. It is populated by the session runner for delegate_task.
	Delegation *DelegationOptions
}

type DelegateRequest struct {
	Agent   string `json:"agent"`
	Task    string `json:"task"`
	Context string `json:"context,omitempty"`
}

type DelegationOptions struct {
	ModelProvider   string
	Model           string
	MaxSteps        int
	MaxBudgetUSD    float64
	AllowedTools    []string
	DisallowedTools []string
	Emit            func(Event)
}

// DelegationRuntime is implemented by the local runtime. Keeping the narrow
// interface here lets delegate_task live in the builtin tool group without an
// import cycle into session/runtime.
type DelegationRuntime interface {
	Delegate(ctx context.Context, tc *Context, req DelegateRequest) (*Result, error)
}

type Result struct {
	Success bool   `json:"success"`
	Output  any    `json:"output,omitempty"`
	Obj     any    `json:"obj,omitempty"`
	Error   string `json:"error,omitempty"`
}

type Event struct {
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

func ErrorResult(err error) *Result {
	return &Result{Success: false, Error: err.Error()}
}

func TextResult(text string) *Result {
	return &Result{Success: true, Output: text}
}

func ObjectResult(text string, obj any) *Result {
	return &Result{Success: true, Output: text, Obj: obj}
}

func Marshal(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return `{"error":"unserializable"}`
	}
	return string(data)
}
