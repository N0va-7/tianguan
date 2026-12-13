package builtin

import (
	"bytes"
	"context"
	"fmt"
	osexec "os/exec"
	"time"

	"tianguan/internal/tool"
)

type bashTool struct{}

func (bashTool) Info() tool.Info {
	return tool.Info{Name: "bash", Description: "Run a shell command in the session workdir. Requires approval by default.", Category: "code", Permission: "execute"}
}
func (bashTool) Schema() map[string]any {
	return schema(map[string]any{
		"command":         stringProp("shell command to execute"),
		"timeout_seconds": intProp("timeout in seconds, default 30, maximum 300"),
	}, []string{"command"})
}
func (bashTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	command, err := stringArg(args, "command", true)
	if err != nil {
		return nil, err
	}
	timeout, err := intArg(args, "timeout_seconds", 30)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = 30
	}
	if timeout > 300 {
		timeout = 300
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	cmd := osexec.CommandContext(runCtx, "/bin/sh", "-c", command)
	cmd.Dir = tc.WorkDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	exitCode := 0
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	out := stdout.String()
	if stderr.Len() > 0 {
		if out != "" {
			out += "\n"
		}
		out += "[stderr]\n" + stderr.String()
	}
	out = tool.Truncate(out, 51200)
	obj := map[string]any{"exit_code": exitCode, "stdout": stdout.String(), "stderr": stderr.String(), "timed_out": runCtx.Err() == context.DeadlineExceeded}
	if err != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			return &tool.Result{Success: false, Output: out, Obj: obj, Error: fmt.Sprintf("command timed out after %ds", timeout)}, nil
		}
		return &tool.Result{Success: false, Output: out, Obj: obj, Error: err.Error()}, nil
	}
	if out == "" {
		out = fmt.Sprintf("command completed with exit code %d", exitCode)
	}
	return tool.ObjectResult(out, obj), nil
}
