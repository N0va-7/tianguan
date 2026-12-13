package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"sync/atomic"

	"tianguan/internal/session"
)

func sessionCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "session", Short: "Inspect and control remote agent sessions"}

	var limit int
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List recent sessions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out struct {
				Items []session.Session `json:"items"`
				Total int               `json:"total"`
			}
			if err := cli.GetJSON(cmd.Context(), fmt.Sprintf("/session?limit=%d", limit), &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"items": out.Items, "total": out.Total, "limit": limit, "offset": 0})
				return nil
			}
			for _, s := range out.Items {
				fmt.Printf("%s %-8s %-18s %s\n", s.ID, s.Status, s.Agent, s.Title)
			}
			return nil
		},
	}
	listCmd.Flags().IntVar(&limit, "limit", 50, "maximum sessions")
	cmd.AddCommand(listCmd)

	cmd.AddCommand(&cobra.Command{
		Use:   "show ID",
		Short: "Show a session and its messages",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out struct {
				Session  session.Session         `json:"session"`
				Messages []session.StoredMessage `json:"messages"`
			}
			if err := cli.GetJSON(cmd.Context(), "/session/"+args[0]+"/messages", &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
				return nil
			}
			sess := out.Session
			fmt.Printf("%s %s agent=%s status=%s usage=%d/%d\n", sess.ID, sess.Title, sess.Agent, sess.Status, sess.Usage.InputTokens, sess.Usage.OutputTokens)
			for _, msg := range out.Messages {
				fmt.Printf("\n[%s]\n", msg.Role)
				for _, part := range msg.Parts {
					if part.Type == "text" {
						fmt.Println(part.Text)
					} else if part.Type == "tool_call" && part.ToolCall != nil {
						fmt.Printf("tool_call %s %v\n", part.ToolCall.Name, part.ToolCall.Args)
					} else if part.Type == "tool_result" && part.ToolResult != nil {
						fmt.Printf("tool_result success=%v output=%v error=%s\n", part.ToolResult.Success, part.ToolResult.Output, part.ToolResult.Error)
					}
				}
			}
			return nil
		},
	})

	var agentName, title, workdir, caseID string
	createCmd := &cobra.Command{
		Use:   "create",
		Short: "Create a remote session",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			body := map[string]any{"agent": agentName, "title": title, "workdir": workdir}
			if caseID != "" {
				body["case_id"] = caseID
			}
			var sess session.Session
			if err := cli.PostJSON(cmd.Context(), "/session", body, &sess); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(sess)
			} else {
				fmt.Println(sess.ID)
			}
			return nil
		},
	}
	createCmd.Flags().StringVar(&agentName, "agent", "sentinel", "agent name")
	createCmd.Flags().StringVar(&title, "title", "", "session title")
	createCmd.Flags().StringVar(&workdir, "workdir", "", "working directory")
	createCmd.Flags().StringVar(&caseID, "case", "", "case id")
	cmd.AddCommand(createCmd)

	var wait bool
	promptCmd := &cobra.Command{
		Use:   "prompt ID TEXT",
		Short: "Send a prompt to an existing remote session",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			path := "/session/" + args[0] + "/prompt"
			if !wait {
				path += "?wait=false"
			}
			if wait {
				var result session.RunResult
				if err := cli.PostJSON(cmd.Context(), path, map[string]any{"text": args[1]}, &result); err != nil {
					return classifyRemoteError(err)
				}
				writeSuccess(format(FormatText), &result, &atomic.Uint64{})
				return nil
			}
			var out map[string]any
			if err := cli.PostJSON(cmd.Context(), path, map[string]any{"text": args[1]}, &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	}
	promptCmd.Flags().BoolVar(&wait, "wait", true, "wait for completion")
	cmd.AddCommand(promptCmd)

	cmd.AddCommand(&cobra.Command{
		Use:   "delete ID",
		Short: "Delete a remote session and its messages",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.DeleteJSON(cmd.Context(), "/session/"+args[0], &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "abort ID",
		Short: "Abort a running session prompt",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.PostJSON(cmd.Context(), "/session/"+args[0]+"/abort", map[string]any{}, &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})
	return cmd
}
