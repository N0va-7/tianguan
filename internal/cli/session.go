package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	runtime "tianguan/internal/runtime"
)

func sessionCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "session", Short: "Inspect persisted agent sessions"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List recent sessions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			services, err := runtime.OpenLocal(".")
			if err != nil {
				return err
			}
			defer services.Close()
			items, err := services.Session.List(50, 0)
			if err != nil {
				return err
			}
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"items": items, "total": len(items), "limit": 50, "offset": 0})
				return nil
			}
			for _, s := range items {
				fmt.Printf("%s %-8s %-18s %s\n", s.ID, s.Status, s.Agent, s.Title)
			}
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "show ID",
		Short: "Show a session and its messages",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			services, err := runtime.OpenLocal(".")
			if err != nil {
				return err
			}
			defer services.Close()
			sess, err := services.Session.Get(args[0])
			if err != nil {
				return err
			}
			messages, err := services.Session.Messages(sess.ID)
			if err != nil {
				return err
			}
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"session": sess, "messages": messages})
				return nil
			}
			fmt.Printf("%s %s agent=%s status=%s usage=%d/%d\n", sess.ID, sess.Title, sess.Agent, sess.Status, sess.Usage.InputTokens, sess.Usage.OutputTokens)
			for _, msg := range messages {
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
	return cmd
}
