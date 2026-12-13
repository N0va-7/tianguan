package runtime

import (
	"context"
	"fmt"
	"time"

	"tianguan/internal/host"
	"tianguan/internal/tool"
)

func (s *Services) linkSSHAuditToCase(ctx context.Context, tc *tool.Context, result *host.ExecResult, explicitCaseID string) {
	caseID := explicitCaseID
	if caseID == "" && tc != nil && tc.CaseID != nil {
		caseID = *tc.CaseID
	}
	if result == nil || result.AuditID == "" || caseID == "" {
		return
	}
	_, _, _ = s.Cases.Link(ctx, caseID, "ssh_audit", result.AuditID, caseActor(tc))
}

func (s *Services) registerSSHTools() error {
	for _, t := range []tool.Tool{
		hostListTool{services: s}, hostGetTool{services: s}, sshExecTool{services: s}, sshRunScriptTool{services: s},
	} {
		if err := s.Tools.Register(t); err != nil {
			return err
		}
	}
	return nil
}

func sshCaller(tc *tool.Context) host.Caller {
	if tc == nil {
		return host.Caller{Kind: "cli", ID: "local"}
	}
	if tc.AgentName == "workflow" {
		return host.Caller{Kind: "workflow", ID: tc.SessionID}
	}
	if tc.AgentName != "" {
		id := tc.AgentName
		if tc.SessionID != "" {
			id += "/" + tc.SessionID
		}
		return host.Caller{Kind: "agent", ID: id}
	}
	return host.Caller{Kind: "cli", ID: "local"}
}

func sshToolTimeout(args map[string]any) time.Duration {
	seconds := intArg(args, "timeout_s", 0)
	if seconds <= 0 {
		seconds = intArg(args, "timeout", 0)
	}
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func sshResult(res *host.ExecResult) *tool.Result {
	out := objectResult(res)
	if res.Success {
		return out
	}
	message := res.Error
	if message == "" && res.ExitCode != nil {
		message = fmt.Sprintf("remote command exited with status %d", *res.ExitCode)
	}
	if message == "" {
		message = "ssh execution failed"
	}
	out.Success = false
	out.Error = message
	return out
}

type hostListTool struct{ services *Services }

func (hostListTool) Info() tool.Info {
	return tool.Info{Name: "host_list", Description: "List inventoried SSH hosts; secret references are shown but secret values are never resolved.", Category: "ssh", Permission: "safe"}
}
func (hostListTool) Schema() map[string]any { return objectSchema(map[string]any{}, nil) }
func (t hostListTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	items, err := t.services.Hosts.List()
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	return objectResult(map[string]any{"items": items, "total": len(items)}), nil
}

type hostGetTool struct{ services *Services }

func (hostGetTool) Info() tool.Info {
	return tool.Info{Name: "host_get", Description: "Show one inventoried SSH host.", Category: "ssh", Permission: "safe"}
}
func (hostGetTool) Schema() map[string]any {
	return objectSchema(map[string]any{"host": stringProp("inventory host name")}, []string{"host"})
}
func (t hostGetTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	item, err := t.services.Hosts.Get(stringArg(args, "host"))
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	return objectResult(item), nil
}

type sshExecTool struct{ services *Services }

func (sshExecTool) Info() tool.Info {
	return tool.Info{Name: "ssh_exec", Description: "Execute one command on an inventoried SSH host; high-risk execute permission and audited by digest.", Category: "ssh", Permission: "execute"}
}
func (sshExecTool) Schema() map[string]any {
	return objectSchema(map[string]any{
		"host": stringProp("inventory host name"), "command": stringProp("remote command"), "timeout_s": intProp("execution timeout seconds, default 30"), "case_id": stringProp("optional case id to link the ssh audit entry"),
	}, []string{"host", "command"})
}
func (t sshExecTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	res, err := t.services.SSH.Execute(ctx, host.ExecRequest{Host: stringArg(args, "host"), Command: stringArg(args, "command"), Timeout: sshToolTimeout(args), Caller: sshCaller(tc)})
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	t.services.linkSSHAuditToCase(ctx, tc, res, stringArg(args, "case_id"))
	return sshResult(res), nil
}

type sshRunScriptTool struct{ services *Services }

func (sshRunScriptTool) Info() tool.Info {
	return tool.Info{Name: "ssh_run_script", Description: "Run a script through stdin on an inventoried SSH host; high-risk execute permission and audited by digest.", Category: "ssh", Permission: "execute"}
}
func (sshRunScriptTool) Schema() map[string]any {
	return objectSchema(map[string]any{
		"host": stringProp("inventory host name"), "script": stringProp("script content sent to interpreter stdin"),
		"interpreter": stringProp("remote interpreter command, default /bin/sh -s"), "timeout_s": intProp("execution timeout seconds, default 30"), "case_id": stringProp("optional case id to link the ssh audit entry"),
	}, []string{"host", "script"})
}
func (t sshRunScriptTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	res, err := t.services.SSH.Execute(ctx, host.ExecRequest{Host: stringArg(args, "host"), Script: stringArg(args, "script"), Interpreter: stringArg(args, "interpreter"), Timeout: sshToolTimeout(args), Caller: sshCaller(tc)})
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	t.services.linkSSHAuditToCase(ctx, tc, res, stringArg(args, "case_id"))
	return sshResult(res), nil
}
