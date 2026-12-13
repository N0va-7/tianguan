package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"

	"tianguan/internal/client"
	"tianguan/internal/session"
	"tianguan/internal/tool"
)

func readPromptArgument(args []string) (string, error) {
	if len(args) == 1 && args[0] != "-" {
		return args[0], nil
	}
	stat, err := os.Stdin.Stat()
	if err != nil {
		return "", err
	}
	if stat.Mode()&os.ModeCharDevice != 0 {
		return "", fmt.Errorf("prompt argument required when stdin is a terminal")
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func runRemoteExec(cmd *cobra.Command, args []string, ef execFlags) error {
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
	cli, err := newRemoteClient()
	if err != nil {
		return err
	}

	sessionID := ef.sessionID
	if sessionID == "" && ef.last {
		var listed struct {
			Items []session.Session `json:"items"`
		}
		if err := cli.GetJSON(cmd.Context(), "/session?limit=200", &listed); err != nil {
			return classifyRemoteError(err)
		}
		for _, item := range listed.Items {
			if item.WorkDir == absWorkdir {
				sessionID = item.ID
				break
			}
		}
		if sessionID == "" {
			return fmt.Errorf("no session found for %s", absWorkdir)
		}
	}
	if sessionID == "" {
		var created session.Session
		body := map[string]any{"agent": ef.agent, "workdir": absWorkdir}
		if ef.caseID != "" {
			body["case_id"] = ef.caseID
		}
		if err := cli.PostJSON(cmd.Context(), "/session", body, &created); err != nil {
			return classifyRemoteError(err)
		}
		sessionID = created.ID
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
	allowed := tool.SplitGlobs(ef.allowedTools)
	disallowed := tool.SplitGlobs(ef.disallowedTools)
	promptBody := map[string]any{
		"text":             prompt,
		"json_schema":      responseSchema,
		"max_steps":        ef.maxSteps,
		"max_budget":       ef.maxBudget,
		"permission_mode":  ef.permissionMode,
		"allowed_tools":    allowed,
		"disallowed_tools": disallowed,
		"model":            ef.model,
	}

	outFormat := format(FormatText)
	var seq atomic.Uint64
	var outputMu sync.Mutex
	writeLineLocked := func(v any) {
		outputMu.Lock()
		defer outputMu.Unlock()
		writeJSONLine(v)
	}
	writeRawLocked := func(data []byte) {
		outputMu.Lock()
		defer outputMu.Unlock()
		_, _ = os.Stdout.Write(append(data, '\n'))
	}

	var sseCancel context.CancelFunc
	var sseDone chan struct{}
	var rootIdleDone chan struct{}
	var closeIdleOnce sync.Once
	if outFormat == FormatStreamJSON && ef.wait {
		sseCtx, cancel := context.WithCancel(cmd.Context())
		sseCancel = cancel
		resp, err := cli.ConnectEvents(sseCtx, []string{"session:" + sessionID}, false)
		if err != nil {
			cancel()
			return classifyRemoteError(err)
		}
		stream := client.NewSSEStream(resp)
		sseDone = make(chan struct{})
		rootIdleDone = make(chan struct{})
		sawBusy := atomic.Bool{}
		go func() {
			defer close(sseDone)
			_ = stream.ReadLoop(sseCtx, func(eventType string, data []byte) {
				if eventType == "heartbeat" {
					return
				}
				writeRawLocked(data)
				var env struct {
					Type string `json:"type"`
					Seq  uint64 `json:"seq"`
					Data struct {
						SessionID string `json:"session_id"`
						Status    string `json:"status"`
					} `json:"data"`
				}
				if json.Unmarshal(data, &env) == nil {
					for {
						current := seq.Load()
						if env.Seq <= current || seq.CompareAndSwap(current, env.Seq) {
							break
						}
					}
					if env.Type == "session.status" && env.Data.SessionID == sessionID {
						if env.Data.Status == string(session.StatusBusy) {
							sawBusy.Store(true)
						}
						if env.Data.Status == string(session.StatusIdle) && sawBusy.Load() {
							closeIdleOnce.Do(func() { close(rootIdleDone) })
						}
					}
				}
			})
			_ = stream.Close()
		}()
		defer func() {
			if sseCancel != nil {
				sseCancel()
			}
			if sseDone != nil {
				<-sseDone
			}
		}()
	}

	path := "/session/" + sessionID + "/prompt"
	if !ef.wait {
		path += "?wait=false"
	}
	if !ef.wait {
		var accepted struct {
			TaskID string `json:"task_id"`
			Status string `json:"status"`
		}
		if err := cli.PostJSON(cmd.Context(), path, promptBody, &accepted); err != nil {
			return classifyRemoteError(err)
		}
		doc := map[string]any{"success": true, "task_id": accepted.TaskID, "status": accepted.Status, "session_id": sessionID}
		if outFormat == FormatJSON || outFormat == FormatStreamJSON {
			writeJSON(doc)
		} else {
			fmt.Printf("task %s queued for session %s\n", accepted.TaskID, sessionID)
		}
		return nil
	}

	var result session.RunResult
	promptErr := cli.PostJSON(cmd.Context(), path, promptBody, &result)
	if outFormat == FormatStreamJSON && rootIdleDone != nil {
		select {
		case <-rootIdleDone:
		case <-time.After(1200 * time.Millisecond):
		}
	}
	if sseCancel != nil {
		sseCancel()
	}
	if sseDone != nil {
		<-sseDone
		sseDone = nil
	}
	if promptErr != nil {
		err := classifyRemoteError(promptErr)
		if outFormat == FormatJSON || outFormat == FormatStreamJSON {
			writeFailure(outFormat, sessionID, promptErr, &seq)
		}
		return err
	}
	if ef.outputFile != "" {
		if err := os.WriteFile(ef.outputFile, []byte(result.Result), 0o600); err != nil {
			return err
		}
	}
	if outFormat == FormatStreamJSON {
		writeLineLocked(map[string]any{
			"type": "result", "ts": time.Now().UTC().Format(time.RFC3339),
			"channel": "session:" + result.SessionID,
			"data":    execJSONResult{Success: true, Result: result.Result, SessionID: result.SessionID, Error: nil, Usage: result.Usage, Steps: result.Steps},
			"seq":     seq.Add(1),
		})
		return nil
	}
	writeSuccess(outFormat, &result, &seq)
	return nil
}
