package cli

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"tianguan/internal/skill"
)

func skillCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "skill", Short: "Manage and inspect skills"}

	cmd.AddCommand(&cobra.Command{
		Use: "list", Short: "List skills", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out struct {
				Items []skill.Info `json:"items"`
				Total int          `json:"total"`
			}
			if err := cli.GetJSON(cmd.Context(), "/skill", &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
				return nil
			}
			for _, item := range out.Items {
				state := "ok"
				if item.Error != "" {
					state = "invalid"
				} else if len(item.MissingRequired) > 0 {
					state = "missing-deps"
				}
				fmt.Printf("%-28s %-12s %-9s %-8s %s\n", item.Name, state, skillSourceKind(item.Source), item.Group, item.Description)
			}
			fmt.Printf("total=%d\n", out.Total)
			return nil
		},
	})

	show := &cobra.Command{
		Use: "show NAME", Short: "Show one skill including SKILL.md body", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reference, _ := cmd.Flags().GetString("reference")
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			path := "/skill/" + url.PathEscape(args[0])
			if reference != "" {
				q := url.Values{}
				q.Set("reference", reference)
				path += "?" + q.Encode()
			}
			var out map[string]any
			if err := cli.GetJSON(cmd.Context(), path, &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	}
	show.Flags().String("reference", "", "print one reference/script file instead of SKILL.md body")
	cmd.AddCommand(show)

	cmd.AddCommand(&cobra.Command{
		Use: "install SRC", Short: "Install a skill from a local directory, git URL, or zip file", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out skill.InstallResult
			if err := cli.PostJSON(cmd.Context(), "/skill/install", map[string]any{"source": args[0]}, &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
				return nil
			}
			fmt.Printf("installed=%s\n", strings.Join(out.Installed, ","))
			for _, warning := range out.Warnings {
				fmt.Printf("warning: %s\n", warning)
			}
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use: "remove NAME", Short: "Remove a user-installed skill", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.DeleteJSON(cmd.Context(), "/skill/"+url.PathEscape(args[0]), &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use: "status", Short: "Check skill validity and dependencies", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out struct {
				Items []skill.Info `json:"items"`
			}
			if err := cli.GetJSON(cmd.Context(), "/skill", &out); err != nil {
				return classifyRemoteError(err)
			}
			status := skill.Status{Items: out.Items, Total: len(out.Items)}
			for _, item := range out.Items {
				if item.Error != "" {
					status.Invalid++
				} else {
					status.Valid++
				}
				if len(item.MissingRequired) > 0 {
					status.Missing++
				}
			}
			if format(FormatText) == FormatJSON {
				writeJSON(status)
			} else {
				fmt.Printf("total=%d valid=%d invalid=%d missing_dependencies=%d\n", status.Total, status.Valid, status.Invalid, status.Missing)
				for _, item := range out.Items {
					if item.Error != "" {
						fmt.Printf("invalid %-24s %s\n", item.Name, item.Error)
					}
					if len(item.MissingRequired) > 0 {
						fmt.Printf("missing %-24s requires %s\n", item.Name, strings.Join(item.MissingRequired, ","))
					}
				}
			}
			if status.Invalid > 0 || status.Missing > 0 {
				return withExitCode(ExitError, fmt.Errorf("skill dependency or validation problems found"))
			}
			return nil
		},
	})

	exportCmd := &cobra.Command{
		Use: "export-adapter", Short: "Export embedded adapter skill packages", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, _ := cmd.Flags().GetString("dir")
			if dir == "" {
				return fmt.Errorf("--dir is required")
			}
			exported, err := skill.ExportAdapters(dir)
			if err != nil {
				return err
			}
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"dir": dir, "exported": exported})
			} else {
				fmt.Printf("exported %d adapter skills to %s: %s\n", len(exported), dir, strings.Join(exported, ","))
			}
			return nil
		},
	}
	exportCmd.Flags().String("dir", "", "destination directory")
	cmd.AddCommand(exportCmd)
	return cmd
}

func skillSourceKind(source string) string {
	if strings.HasPrefix(source, "project") {
		return "project"
	}
	if strings.HasPrefix(source, "home") {
		return "home"
	}
	return "embedded"
}
