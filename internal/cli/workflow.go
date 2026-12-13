package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"tianguan/internal/client"
	"tianguan/internal/workflow"
)

func workflowCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "workflow", Short: "Manage and execute workflow playbooks"}

	var limit int
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List workflows visible to the server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out struct {
				Items []workflow.Info `json:"items"`
				Total int             `json:"total"`
			}
			if err := cli.GetJSON(cmd.Context(), fmt.Sprintf("/workflow?limit=%d", limit), &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
				return nil
			}
			for _, item := range out.Items {
				fmt.Printf("%-28s nodes=%d %-20s %s\n", item.ID, item.Nodes, item.Source, item.Description)
			}
			return nil
		},
	}
	listCmd.Flags().IntVar(&limit, "limit", 100, "maximum workflows")
	cmd.AddCommand(listCmd)

	cmd.AddCommand(&cobra.Command{
		Use:   "show ID",
		Short: "Show a workflow definition and runtime trigger state",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.GetJSON(cmd.Context(), "/workflow/"+args[0], &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "validate FILE",
		Short: "Validate workflow.json through the server (including Starlark compile)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wf, err := readWorkflowFile(args[0])
			if err != nil {
				return err
			}
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out struct {
				Valid  bool     `json:"valid"`
				Errors []string `json:"errors"`
			}
			if err := cli.PostJSON(cmd.Context(), "/workflow/validate", map[string]any{"workflow": wf}, &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
			} else if out.Valid {
				fmt.Println("valid")
			} else {
				for _, item := range out.Errors {
					fmt.Fprintf(os.Stderr, "error: %s\n", item)
				}
			}
			if !out.Valid {
				return &codedError{code: ExitError, err: fmt.Errorf("workflow validation failed")}
			}
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "create FILE",
		Short: "Create or replace a workflow from workflow.json",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wf, err := readWorkflowFile(args[0])
			if err != nil {
				return err
			}
			id := workflow.EffectiveID(&wf)
			if id == "" {
				id = wf.Name
			}
			if id == "" {
				return fmt.Errorf("workflow name or id is required")
			}
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.PutJSON(cmd.Context(), "/workflow/"+id, map[string]any{"workflow": wf}, &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})

	var inputsJSON, inputsFile string
	var wait bool
	runCmd := &cobra.Command{
		Use:   "run ID",
		Short: "Trigger a manual workflow run",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			inputs, err := parseInputs(inputsJSON, inputsFile)
			if err != nil {
				return err
			}
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var started struct {
				RunID      string `json:"run_id"`
				WorkflowID string `json:"workflow_id"`
				Status     string `json:"status"`
			}
			if err := cli.PostJSON(cmd.Context(), "/workflow/"+args[0]+"/run", map[string]any{"inputs": inputs}, &started); err != nil {
				return classifyRemoteError(err)
			}
			if !wait {
				writeJSON(started)
				return nil
			}
			ex, err := waitWorkflowRun(cmd, cli, started.RunID)
			if err != nil {
				return err
			}
			writeJSON(ex)
			if ex.Status != workflow.RunSuccess {
				return &codedError{code: ExitError, err: fmt.Errorf("workflow run finished with status %s: %s", ex.Status, ex.Error)}
			}
			return nil
		},
	}
	runCmd.Flags().StringVar(&inputsJSON, "inputs", "{}", "workflow inputs as JSON object")
	runCmd.Flags().StringVar(&inputsFile, "inputs-file", "", "read workflow inputs JSON object from file")
	runCmd.Flags().BoolVar(&wait, "wait", true, "wait for completion")
	cmd.AddCommand(runCmd)

	cmd.AddCommand(&cobra.Command{
		Use:   "run-status RUN_ID",
		Short: "Show workflow execution details and node runs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out workflow.Execution
			if err := cli.GetJSON(cmd.Context(), "/workflow/run/"+args[0], &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "runs ID",
		Short: "List execution history for a workflow",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out struct {
				Items []workflow.Execution `json:"items"`
				Total int                  `json:"total"`
			}
			if err := cli.GetJSON(cmd.Context(), "/workflow/"+args[0]+"/runs", &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
				return nil
			}
			for _, item := range out.Items {
				fmt.Printf("%s %-8s %-8s %s %s\n", item.ID, item.Status, item.Trigger, item.StartedAt.Format(time.RFC3339), item.Error)
			}
			return nil
		},
	})

	var testInputs string
	testCmd := &cobra.Command{
		Use:   "test-node FILE NODE",
		Short: "Execute one workflow node synchronously without execution history",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			wf, err := readWorkflowFile(args[0])
			if err != nil {
				return err
			}
			inputs, err := parseInputs(testInputs, "")
			if err != nil {
				return err
			}
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out workflow.TestNodeResult
			if err := cli.PostJSON(cmd.Context(), "/workflow/test-node", map[string]any{"workflow": wf, "node_id": args[1], "inputs": inputs}, &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			if out.Error != "" {
				return &codedError{code: ExitError, err: fmt.Errorf("node failed: %s", out.Error)}
			}
			return nil
		},
	}
	testCmd.Flags().StringVar(&testInputs, "inputs", "{}", "node inputs as JSON object")
	cmd.AddCommand(testCmd)

	cmd.AddCommand(&cobra.Command{
		Use:   "listeners",
		Short: "List syslog listener state (empty until M5)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.GetJSON(cmd.Context(), "/workflow/listeners", &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})
	return cmd
}

func readWorkflowFile(path string) (workflow.Workflow, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return workflow.Workflow{}, err
	}
	var wf workflow.Workflow
	if err := json.Unmarshal(data, &wf); err != nil {
		return workflow.Workflow{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return wf, nil
}

func parseInputs(raw, file string) (map[string]any, error) {
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		raw = string(data)
	}
	if raw == "" {
		raw = "{}"
	}
	out := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("inputs must be a JSON object: %w", err)
	}
	return out, nil
}

func waitWorkflowRun(cmd *cobra.Command, cli *client.Client, runID string) (*workflow.Execution, error) {
	deadline := time.Now().Add(10 * time.Minute)
	for {
		var ex workflow.Execution
		if err := cli.GetJSON(cmd.Context(), "/workflow/run/"+runID, &ex); err != nil {
			return nil, classifyRemoteError(err)
		}
		switch ex.Status {
		case workflow.RunSuccess, workflow.RunError, workflow.RunCancelled:
			return &ex, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timed out waiting for workflow run %s", runID)
		}
		select {
		case <-cmd.Context().Done():
			return nil, cmd.Context().Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
