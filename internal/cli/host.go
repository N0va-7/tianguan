package cli

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"tianguan/internal/host"
)

func hostCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "host", Short: "SSH host inventory"}

	cmd.AddCommand(&cobra.Command{
		Use: "list", Short: "List hosts", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out struct {
				Items []host.Host `json:"items"`
				Total int         `json:"total"`
			}
			if err := cli.GetJSON(cmd.Context(), "/host", &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
				return nil
			}
			for _, item := range out.Items {
				fmt.Printf("%-16s %-8s %s@%s:%d %-6s %s\n", item.Name, item.Group, item.User, item.Host, item.Port, item.Auth.Kind, strings.Join(item.Tags, ","))
			}
			fmt.Printf("total=%d\n", out.Total)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use: "show NAME", Short: "Show one host", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out host.Host
			if err := cli.GetJSON(cmd.Context(), "/host/"+url.PathEscape(args[0]), &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})

	add := &cobra.Command{
		Use: "add NAME", Short: "Add an SSH host", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			address, _ := cmd.Flags().GetString("host")
			user, _ := cmd.Flags().GetString("user")
			port, _ := cmd.Flags().GetInt("port")
			authKind, _ := cmd.Flags().GetString("auth")
			secretRef, _ := cmd.Flags().GetString("secret-ref")
			passphraseRef, _ := cmd.Flags().GetString("passphrase-secret-ref")
			group, _ := cmd.Flags().GetString("group")
			tags, _ := cmd.Flags().GetString("tags")
			note, _ := cmd.Flags().GetString("note")
			hostKey, _ := cmd.Flags().GetString("host-key")
			hostKeyFile, _ := cmd.Flags().GetString("host-key-file")
			if hostKey == "" && hostKeyFile != "" {
				data, err := os.ReadFile(hostKeyFile)
				if err != nil {
					return err
				}
				hostKey = strings.TrimSpace(string(data))
			}
			body := host.Host{
				Name: args[0], Host: address, Port: port, User: user, Group: group, Tags: splitCSV(tags), Note: note, HostKey: hostKey,
				Auth: host.Auth{Kind: authKind, SecretRef: secretRef, PassphraseSecretRef: passphraseRef},
			}
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out host.Host
			if err := cli.PostJSON(cmd.Context(), "/host", body, &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
			} else {
				fmt.Printf("host %s %s@%s:%d\n", out.Name, out.User, out.Host, out.Port)
			}
			return nil
		},
	}
	add.Flags().String("host", "", "host address")
	add.Flags().String("user", "", "ssh user")
	add.Flags().Int("port", 22, "ssh port")
	add.Flags().String("auth", "agent", "agent|key|password")
	add.Flags().String("secret-ref", "", "secret:// reference for key/password auth")
	add.Flags().String("passphrase-secret-ref", "", "secret:// reference for encrypted private key passphrase")
	add.Flags().String("group", "", "host group")
	add.Flags().String("tags", "", "comma-separated tags")
	add.Flags().String("note", "", "operator note")
	add.Flags().String("host-key", "", "pinned OpenSSH public host key")
	add.Flags().String("host-key-file", "", "file containing pinned OpenSSH public host key")
	cmd.AddCommand(add)

	cmd.AddCommand(&cobra.Command{
		Use: "remove NAME", Short: "Remove a host", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.DeleteJSON(cmd.Context(), "/host/"+url.PathEscape(args[0]), &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})
	return cmd
}

func sshCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "ssh", Short: "Audited SSH execution"}

	execCmd := &cobra.Command{
		Use: "exec HOST COMMAND", Short: "Execute one command on a host", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			timeout, _ := cmd.Flags().GetInt("timeout")
			caseID, _ := cmd.Flags().GetString("case")
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out host.ExecResult
			if err := cli.PostJSON(cmd.Context(), "/host/"+url.PathEscape(args[0])+"/exec", map[string]any{"command": args[1], "timeout_s": timeout, "case_id": caseID}, &out); err != nil {
				return classifyRemoteError(err)
			}
			return renderSSHResult(out)
		},
	}
	execCmd.Flags().Int("timeout", 30, "execution timeout seconds")
	execCmd.Flags().String("case", "", "case id to link the ssh audit entry")
	cmd.AddCommand(execCmd)

	scriptCmd := &cobra.Command{
		Use: "run-script HOST", Aliases: []string{"script"}, Short: "Run a script through stdin on a host", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			script, _ := cmd.Flags().GetString("script")
			file, _ := cmd.Flags().GetString("file")
			interpreter, _ := cmd.Flags().GetString("interpreter")
			timeout, _ := cmd.Flags().GetInt("timeout")
			caseID, _ := cmd.Flags().GetString("case")
			if file != "" {
				text, err := readTextFileOrStdin(file)
				if err != nil {
					return err
				}
				script = text
			}
			if strings.TrimSpace(script) == "" {
				return fmt.Errorf("--script or --file is required")
			}
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out host.ExecResult
			if err := cli.PostJSON(cmd.Context(), "/host/"+url.PathEscape(args[0])+"/script", map[string]any{"script": script, "interpreter": interpreter, "timeout_s": timeout, "case_id": caseID}, &out); err != nil {
				return classifyRemoteError(err)
			}
			return renderSSHResult(out)
		},
	}
	scriptCmd.Flags().String("script", "", "script text")
	scriptCmd.Flags().String("file", "", "read script from file, or - for stdin")
	scriptCmd.Flags().String("interpreter", "", "remote interpreter command (default /bin/sh -s)")
	scriptCmd.Flags().Int("timeout", 30, "execution timeout seconds")
	scriptCmd.Flags().String("case", "", "case id to link the ssh audit entry")
	cmd.AddCommand(scriptCmd)

	auditCmd := &cobra.Command{
		Use: "audit", Short: "List SSH audit entries", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			limit, _ := cmd.Flags().GetInt("limit")
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out struct {
				Items []host.AuditEntry `json:"items"`
				Total int               `json:"total"`
			}
			if err := cli.GetJSON(cmd.Context(), fmt.Sprintf("/admin/audit/ssh?limit=%d", limit), &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
				return nil
			}
			for _, item := range out.Items {
				exit := "-"
				if item.ExitCode != nil {
					exit = fmt.Sprintf("%d", *item.ExitCode)
				}
				fmt.Printf("%s %-16s %-9s %-24s exit=%-3s %dms %s\n", item.ID, item.Host, item.CallerKind, item.CallerID, exit, item.DurationMS, item.CommandDigest[:16])
			}
			fmt.Printf("total=%d\n", out.Total)
			return nil
		},
	}
	auditCmd.Flags().Int("limit", 100, "maximum entries")
	cmd.AddCommand(auditCmd)
	return cmd
}

func renderSSHResult(out host.ExecResult) error {
	if format(FormatText) == FormatJSON {
		writeJSON(out)
	} else {
		if out.Stdout != "" {
			fmt.Print(out.Stdout)
		}
		if out.Stderr != "" {
			fmt.Fprint(os.Stderr, out.Stderr)
		}
		exit := "-"
		if out.ExitCode != nil {
			exit = fmt.Sprintf("%d", *out.ExitCode)
		}
		fmt.Fprintf(os.Stderr, "ssh host=%s exit=%s duration=%dms audit=%s\n", out.Host, exit, out.DurationMS, out.AuditID)
	}
	if out.Success {
		return nil
	}
	message := out.Error
	if message == "" && out.ExitCode != nil {
		message = fmt.Sprintf("remote command exited with status %d", *out.ExitCode)
	}
	if message == "" {
		message = "ssh execution failed"
	}
	return withExitCode(ExitError, fmt.Errorf("%s", message))
}
