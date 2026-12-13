package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"

	"tianguan/internal/agent"
	"tianguan/internal/provider"
	runtime "tianguan/internal/runtime"
	"tianguan/internal/session"
	"tianguan/internal/tool"
)

type execFlags struct {
	workdir         string
	model           string
	agent           string
	sessionID       string
	last            bool
	caseID          string
	jsonSchema      string
	permissionMode  string
	allowedTools    []string
	disallowedTools []string
	maxSteps        int
	maxBudget       float64
	wait            bool
	outputFile      string
	local           bool
}

func execCmd() *cobra.Command {
	var ef execFlags
	cmd := &cobra.Command{
		Use:   "exec [prompt]",
		Short: "Run one agent prompt (external-agent main entrypoint)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runExec(cmd, args, ef)
		},
	}
	f := cmd.Flags()
	f.StringVar(&ef.workdir, "workdir", "", "working directory for tools and session affinity")
	f.StringVarP(&ef.workdir, "cd", "C", "", "alias for --workdir")
	f.StringVar(&ef.model, "model", "", "override model as provider/model")
	f.StringVar(&ef.agent, "agent", "sentinel", "agent name")
	f.StringVar(&ef.sessionID, "session", "", "continue an existing session ID")
	f.BoolVar(&ef.last, "last", false, "continue the most recent session in this workdir")
	f.StringVar(&ef.caseID, "case", "", "associate with a case ID")
	f.StringVar(&ef.jsonSchema, "json-schema", "", "JSON schema file constraining the final response")
	f.StringVar(&ef.permissionMode, "permission-mode", "default", "default|dontAsk|acceptEdits|bypassPermissions")
	f.StringArrayVar(&ef.allowedTools, "allowed-tools", nil, "tool glob to expose and pre-authorize (repeatable or comma-separated)")
	f.StringArrayVar(&ef.disallowedTools, "disallowed-tools", nil, "tool glob to deny (repeatable or comma-separated)")
	f.IntVar(&ef.maxSteps, "max-steps", 0, "maximum model/tool loop steps (default from config, initially 40)")
	f.Float64Var(&ef.maxBudget, "max-budget", 0, "maximum estimated LLM cost in USD")
	f.BoolVar(&ef.wait, "wait", true, "wait for completion; with --wait=false return a server task_id for polling")
	f.StringVarP(&ef.outputFile, "output", "o", "", "write final text to file")
	f.BoolVar(&ef.local, "local", false, "run embedded local runtime instead of connecting to a server")
	return cmd
}

func runExec(cmd *cobra.Command, args []string, ef execFlags) error {
	if !ef.local {
		return runRemoteExec(cmd, args, ef)
	}
	if !ef.wait {
		return fmt.Errorf("--wait=false requires the API server; use remote mode or --wait")
	}
	if ef.sessionID != "" && ef.last {
		return fmt.Errorf("--session and --last are mutually exclusive")
	}
	prompt, err := readPromptArgument(args)
	if err != nil {
		return err
	}
	if strings.TrimSpace(prompt) == "" {
		return fmt.Errorf("prompt must not be empty")
	}
	workdir := ef.workdir
	if workdir == "" {
		workdir = "."
	}
	absWorkdir, err := filepath.Abs(workdir)
	if err != nil {
		return err
	}

	services, err := runtime.OpenLocal(absWorkdir)
	if err != nil {
		return err
	}
	defer services.Close()

	var sess *session.Session
	switch {
	case ef.sessionID != "":
		sess, err = services.Session.Get(ef.sessionID)
	case ef.last:
		sess, err = services.Session.LatestForWorkdir(absWorkdir)
	default:
		var caseID *string
		if ef.caseID != "" {
			resolvedCase, caseErr := services.Cases.Get(cmd.Context(), ef.caseID)
			if caseErr != nil {
				return fmt.Errorf("case %q: %w", ef.caseID, caseErr)
			}
			resolved := resolvedCase.ID
			caseID = &resolved
		}
		sess, err = services.Session.Create(ef.agent, "", absWorkdir, caseID)
	}
	if err != nil {
		return err
	}
	if sess.CaseID != nil {
		_, _, _ = services.Cases.Link(cmd.Context(), *sess.CaseID, "session", sess.ID, "user:local")
	}

	allowed := tool.SplitGlobs(ef.allowedTools)
	disallowed := tool.SplitGlobs(ef.disallowedTools)
	perm, err := tool.NewPermissionChecker(tool.PermissionMode(ef.permissionMode), allowed, disallowed, true)
	if err != nil {
		return err
	}
	var modelOverride *agent.ModelRef
	if ef.model != "" {
		modelOverride = &agent.ModelRef{}
		if strings.Contains(ef.model, "/") {
			parts := strings.SplitN(ef.model, "/", 2)
			modelOverride.Provider = parts[0]
			modelOverride.Model = parts[1]
		} else {
			modelOverride.Model = ef.model
		}
	}
	var responseSchema map[string]any
	if ef.jsonSchema != "" {
		data, err := os.ReadFile(ef.jsonSchema)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &responseSchema); err != nil {
			return fmt.Errorf("parse --json-schema: %w", err)
		}
	}

	outFormat := format(FormatText)
	var seq atomic.Uint64
	emit := func(ev session.Event) {
		if outFormat != FormatStreamJSON {
			return
		}
		writeJSONLine(map[string]any{
			"type":    ev.Type,
			"ts":      time.Now().UTC().Format(time.RFC3339),
			"channel": "session:" + sess.ID,
			"data":    ev.Data,
			"seq":     seq.Add(1),
		})
	}

	result, runErr := services.Runner.Run(cmd.Context(), sess.ID, prompt, session.RunOptions{
		ModelOverride:   modelOverride,
		MaxSteps:        ef.maxSteps,
		MaxBudgetUSD:    ef.maxBudget,
		Permission:      perm,
		AllowedTools:    allowed,
		DisallowedTools: disallowed,
		ResponseSchema:  responseSchema,
		Emit:            emit,
	})

	if runErr != nil {
		if outFormat == FormatJSON || outFormat == FormatStreamJSON {
			writeFailure(outFormat, sess.ID, runErr, &seq)
		}
		return runErr
	}
	if ef.outputFile != "" {
		if err := os.WriteFile(ef.outputFile, []byte(result.Result), 0o600); err != nil {
			return err
		}
	}
	writeSuccess(outFormat, result, &seq)
	return nil
}

type execJSONResult struct {
	Success   bool                `json:"success"`
	Result    string              `json:"result"`
	SessionID string              `json:"session_id"`
	Error     any                 `json:"error"`
	Usage     provider.TokenUsage `json:"usage"`
	Steps     int                 `json:"steps"`
}

func writeSuccess(outFormat OutputFormat, result *session.RunResult, seq *atomic.Uint64) {
	doc := execJSONResult{
		Success: true, Result: result.Result, SessionID: result.SessionID,
		Error: nil, Usage: result.Usage, Steps: result.Steps,
	}
	switch outFormat {
	case FormatJSON:
		writeJSON(doc)
	case FormatStreamJSON:
		writeJSONLine(map[string]any{
			"type": "result", "ts": time.Now().UTC().Format(time.RFC3339),
			"channel": "session:" + result.SessionID, "data": doc, "seq": seq.Add(1),
		})
	default:
		if result.Result != "" {
			fmt.Println(result.Result)
		}
	}
}

func writeFailure(outFormat OutputFormat, sessionID string, runErr error, seq *atomic.Uint64) {
	doc := execJSONResult{
		Success: false, Result: "", SessionID: sessionID,
		Error: map[string]any{"code": execErrorCode(runErr), "message": runErr.Error()},
		Usage: provider.TokenUsage{}, Steps: 0,
	}
	if outFormat == FormatJSON {
		writeJSON(doc)
		return
	}
	writeJSONLine(map[string]any{
		"type": "result", "ts": time.Now().UTC().Format(time.RFC3339),
		"channel": "session:" + sessionID, "data": doc, "seq": seq.Add(1),
	})
}

func execErrorCode(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "no model configured"), strings.Contains(msg, "not configured"), strings.Contains(msg, "unknown permission mode"), strings.Contains(msg, "mutually exclusive"), strings.Contains(msg, "prompt"):
		return "invalid_argument"
	case strings.Contains(msg, "provider "):
		return "upstream_error"
	default:
		return "internal"
	}
}
