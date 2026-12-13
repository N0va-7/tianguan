package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"tianguan/internal/config"
	"tianguan/internal/secrets"
)

func secretCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "secret",
		Short: "Manage the local secret store without printing values",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List secret names (never values)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := openSecretStore()
			if err != nil {
				return err
			}
			keys := store.Keys()
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"items": keys, "total": len(keys)})
				return nil
			}
			for _, key := range keys {
				fmt.Println(key)
			}
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "set NAME [VALUE]",
		Short: "Set a secret; omit VALUE to read it safely from stdin",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := openSecretStore()
			if err != nil {
				return err
			}
			value := ""
			if len(args) == 2 {
				value = args[1]
			} else {
				stat, err := os.Stdin.Stat()
				if err != nil {
					return err
				}
				if stat.Mode()&os.ModeCharDevice != 0 {
					return fmt.Errorf("pipe the secret on stdin, for example: printf '%%s' \"$KEY\" | tianguan secret set %s", args[0])
				}
				data, err := io.ReadAll(os.Stdin)
				if err != nil {
					return err
				}
				value = strings.TrimRight(string(data), "\r\n")
			}
			if value == "" {
				return fmt.Errorf("secret value must not be empty")
			}
			if err := store.Set(args[0], value); err != nil {
				return err
			}
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"name": args[0], "stored": true})
			} else {
				fmt.Printf("secret %s stored\n", args[0])
			}
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a secret by name",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := openSecretStore()
			if err != nil {
				return err
			}
			deleted, err := store.Delete(args[0])
			if err != nil {
				return err
			}
			if !deleted {
				return fmt.Errorf("secret %q not found", args[0])
			}
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"name": args[0], "deleted": true})
			} else {
				fmt.Printf("secret %s deleted\n", args[0])
			}
			return nil
		},
	})
	return cmd
}

func openSecretStore() (*secrets.Store, error) {
	paths, err := config.Resolve()
	if err != nil {
		return nil, err
	}
	if err := paths.EnsureDirs(); err != nil {
		return nil, err
	}
	return secrets.Open(paths.Secrets)
}
