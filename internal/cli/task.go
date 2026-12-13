package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"tianguan/internal/task"
)

func taskCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "task", Short: "Inspect and cancel asynchronous server tasks"}
	var limit int
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List recent tasks",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out struct {
				Items []task.Task `json:"items"`
				Total int         `json:"total"`
			}
			if err := cli.GetJSON(cmd.Context(), fmt.Sprintf("/task?limit=%d", limit), &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
				return nil
			}
			for _, item := range out.Items {
				fmt.Printf("%s %-10s %-16s %s\n", item.ID, item.Status, item.Kind, item.Error)
			}
			return nil
		},
	}
	listCmd.Flags().IntVar(&limit, "limit", 50, "maximum tasks")
	cmd.AddCommand(listCmd)

	cmd.AddCommand(&cobra.Command{
		Use:   "show ID",
		Short: "Show one task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out task.Task
			if err := cli.GetJSON(cmd.Context(), "/task/"+args[0], &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "cancel ID",
		Short: "Cancel a queued or running task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.PostJSON(cmd.Context(), "/task/"+args[0]+"/cancel", map[string]any{}, &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})
	return cmd
}
