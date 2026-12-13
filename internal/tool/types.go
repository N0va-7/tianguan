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
	Perm      *PermissionChecker
	Emit      func(Event)
	Runtime   any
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
