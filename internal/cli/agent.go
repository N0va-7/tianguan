package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"tianguan/internal/agent"
)

func agentSourceKind(source string) string {
	if len(source) >= 7 && source[:7] == "project" {
		return "project"
	}
	if len(source) >= 4 && source[:4] == "home" {
		return "home"
	}
	return "embedded"
}

func agentCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "agent", Short: "Inspect YAML-defined agents on the server"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List loaded agents",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out struct {
				Items []agent.Info `json:"items"`
				Total int          `json:"total"`
			}
			if err := cli.GetJSON(cmd.Context(), "/agent", &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"items": out.Items, "total": out.Total})
				return nil
			}
			for _, a := range out.Items {
				fmt.Printf("%-24s %-8s %-12s %s\n", a.Name, a.Mode, agentSourceKind(a.Source), a.Description)
			}
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "show NAME",
		Short: "Show one agent definition",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var def agent.Definition
			if err := cli.GetJSON(cmd.Context(), "/agent/"+args[0], &def); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(def)
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "reload",
		Short: "Reload agent YAML files on the server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.PostJSON(cmd.Context(), "/agent/reload", map[string]any{}, &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})
	return cmd
}
