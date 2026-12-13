package builtin

import (
	"context"
	"strings"

	"tianguan/internal/tool"
)

type delegateTaskTool struct{}

func (delegateTaskTool) Info() tool.Info {
	return tool.Info{
		Name:        "delegate_task",
		Description: "Delegate an atomic security-analysis task to a registered subagent. Creates an independent child session and returns its final result.",
		Category:    "agent",
		Group:       "agent",
		Permission:  "safe",
	}
}

func (delegateTaskTool) Schema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"agent", "task"},
		"properties": map[string]any{
			"agent": map[string]any{
				"type":        "string",
				"description": "Delegatable subagent name, for example triage-analyst.",
			},
			"task": map[string]any{
				"type":        "string",
				"description": "Atomic objective for the subagent. Include concrete output requirements and success criteria.",
			},
			"context": map[string]any{
				"type":        "string",
				"description": "Relevant evidence, constraints, prior findings, and must-do/must-not-do requirements.",
			},
		},
	}
}

func (delegateTaskTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	rt, ok := tc.Runtime.(tool.DelegationRuntime)
	if !ok || rt == nil {
		return &tool.Result{Success: false, Error: "delegation runtime is unavailable"}, nil
	}
	req := tool.DelegateRequest{
		Agent:   strings.TrimSpace(argString(args, "agent")),
		Task:    strings.TrimSpace(argString(args, "task")),
		Context: strings.TrimSpace(argString(args, "context")),
	}
	if req.Agent == "" || req.Task == "" {
		return &tool.Result{Success: false, Error: "agent and task are required"}, nil
	}
	return rt.Delegate(ctx, tc, req)
}

func argString(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return v
}
