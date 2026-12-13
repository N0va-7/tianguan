package runtime

import (
	"context"
	"fmt"
	"strings"

	"tianguan/internal/agent"
	"tianguan/internal/session"
	"tianguan/internal/tool"
)

const maxDelegationDepth = 3

// Delegate runs a synchronously awaited child agent session for delegate_task.
// The child is independent (own session row, messages, tool whitelist and token
// usage), while its events are forwarded to the parent event stream so CLI/SSE
// consumers can observe the delegation tree.
func (s *Services) Delegate(ctx context.Context, tc *tool.Context, req tool.DelegateRequest) (*tool.Result, error) {
	if tc == nil {
		return nil, fmt.Errorf("missing tool context")
	}
	target, ok := s.AgentsSnapshot().Get(req.Agent)
	if !ok {
		return tool.ErrorResult(fmt.Errorf("delegation target %q is not a registered agent", req.Agent)), nil
	}
	if target.Mode == "primary" || !target.Delegatable {
		return tool.ErrorResult(fmt.Errorf("agent %q is not delegatable", req.Agent)), nil
	}
	if req.Agent == tc.AgentName {
		return tool.ErrorResult(fmt.Errorf("agent %q cannot delegate to itself", req.Agent)), nil
	}
	if tc.Depth >= maxDelegationDepth {
		return tool.ErrorResult(fmt.Errorf("maximum delegation depth %d reached", maxDelegationDepth)), nil
	}

	title := truncateRunes(strings.TrimSpace(req.Task), 72)
	child, err := s.Session.Create(req.Agent, "delegate: "+title, tc.WorkDir, tc.CaseID)
	if err != nil {
		return nil, fmt.Errorf("create delegated session: %w", err)
	}
	if tc.CaseID != nil {
		_, _, _ = s.Cases.Link(ctx, *tc.CaseID, "session", child.ID, caseActor(tc))
	}
	delegationEvent := func(status, errText string) {
		if tc.Emit == nil {
			return
		}
		data := map[string]any{
			"status":            status,
			"parent_session_id": tc.SessionID,
			"child_session_id":  child.ID,
			"parent_agent":      tc.AgentName,
			"agent":             req.Agent,
			"depth":             tc.Depth + 1,
		}
		if errText != "" {
			data["error"] = errText
		}
		tc.Emit(tool.Event{Type: "agent.delegation", Data: data})
	}
	delegationEvent("started", "")

	delegation := tc.Delegation
	if delegation == nil {
		delegation = &tool.DelegationOptions{}
	}
	childOpts := session.RunOptions{
		Permission:      tc.Perm,
		AllowedTools:    append([]string(nil), delegation.AllowedTools...),
		DisallowedTools: append([]string(nil), delegation.DisallowedTools...),
		MaxSteps:        delegation.MaxSteps,
		MaxBudgetUSD:    delegation.MaxBudgetUSD,
		Depth:           tc.Depth + 1,
	}
	if delegation.ModelProvider != "" || delegation.Model != "" {
		childOpts.ModelOverride = &agent.ModelRef{Provider: delegation.ModelProvider, Model: delegation.Model}
	}
	if delegation.Emit != nil {
		childOpts.Emit = func(ev session.Event) {
			delegation.Emit(tool.Event{Type: ev.Type, Data: ev.Data})
		}
	}

	run, err := s.Runner.Run(ctx, child.ID, delegationPrompt(req), childOpts)
	if err != nil {
		delegationEvent("failed", err.Error())
		return tool.ErrorResult(fmt.Errorf("delegated agent %q failed: %w", req.Agent, err)), nil
	}
	delegationEvent("completed", "")

	obj := map[string]any{
		"success":           run.Success,
		"agent":             req.Agent,
		"child_session_id":  child.ID,
		"parent_session_id": tc.SessionID,
		"result":            run.Result,
		"steps":             run.Steps,
		"usage":             run.Usage,
	}
	output := fmt.Sprintf("delegation to %s completed in child session %s\n\n%s", req.Agent, child.ID, run.Result)
	return tool.ObjectResult(output, obj), nil
}

func delegationPrompt(req tool.DelegateRequest) string {
	var b strings.Builder
	b.WriteString("TASK:\n")
	b.WriteString(strings.TrimSpace(req.Task))
	b.WriteString("\n\n")
	if strings.TrimSpace(req.Context) != "" {
		b.WriteString("CONTEXT AND CONSTRAINTS:\n")
		b.WriteString(strings.TrimSpace(req.Context))
		b.WriteString("\n\n")
	}
	b.WriteString("OUTPUT:\nReturn the concrete deliverable requested by TASK. For security triage, follow your verdict output contract exactly. Do not narrate internal process or claim actions you did not perform.")
	return b.String()
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
