package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	runtime "tianguan/internal/runtime"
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
	cmd := &cobra.Command{Use: "agent", Short: "Inspect YAML-defined agents"}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List loaded agents",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			services, err := runtime.OpenLocal(".")
			if err != nil {
				return err
			}
			defer services.Close()
			agents := services.Agents.List()
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"items": agents, "total": len(agents)})
				return nil
			}
			for _, a := range agents {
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
			services, err := runtime.OpenLocal(".")
			if err != nil {
				return err
			}
			defer services.Close()
			def, ok := services.Agents.Get(args[0])
			if !ok {
				return fmt.Errorf("agent %q not found", args[0])
			}
			writeJSON(def)
			return nil
		},
	})
	return cmd
}
