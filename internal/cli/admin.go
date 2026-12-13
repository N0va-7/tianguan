package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"tianguan/internal/client"
	"tianguan/internal/config"
	"tianguan/internal/secrets"
)

func writeAPITokenSecret(token string) error {
	paths, err := config.Resolve()
	if err != nil {
		return err
	}
	store, err := secrets.Open(paths.Secrets)
	if err != nil {
		return err
	}
	return store.Set("api_token", token)
}

func adminCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "admin", Short: "Bootstrap users and manage local API token configuration"}

	bootstrap := &cobra.Command{
		Use:   "bootstrap USERNAME PASSWORD",
		Short: "Create the first server user, then create/store a local CLI API token",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			anonymous, err := client.New(remoteServerURL(), "")
			if err != nil {
				return err
			}
			var created map[string]any
			if err := anonymous.PostJSON(cmd.Context(), "/auth/bootstrap", map[string]any{"username": args[0], "password": args[1]}, &created); err != nil {
				return classifyRemoteError(err)
			}
			var login struct {
				Token string `json:"token"`
			}
			if err := anonymous.PostJSON(cmd.Context(), "/auth/login", map[string]any{"username": args[0], "password": args[1]}, &login); err != nil {
				return classifyRemoteError(err)
			}
			loginClient, err := client.New(remoteServerURL(), login.Token)
			if err != nil {
				return err
			}
			var tokenResponse struct {
				Token string `json:"token"`
			}
			if err := loginClient.PostJSON(cmd.Context(), "/admin/api-token", map[string]any{"name": "local-cli"}, &tokenResponse); err != nil {
				return classifyRemoteError(err)
			}
			if err := writeAPITokenSecret(tokenResponse.Token); err != nil {
				return err
			}
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"created": true, "token": tokenResponse.Token, "stored_secret": "api_token"})
			} else {
				fmt.Printf("bootstrap complete; API token stored as secret api_token\n%s\n", tokenResponse.Token)
			}
			return nil
		},
	}
	cmd.AddCommand(bootstrap)

	generate := &cobra.Command{
		Use:   "generate-api-token NAME",
		Short: "Generate a server API token using existing authentication",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out struct {
				Token string `json:"token"`
			}
			if err := cli.PostJSON(cmd.Context(), "/admin/api-token", map[string]any{"name": args[0]}, &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"token": out.Token})
			} else {
				fmt.Println(out.Token)
			}
			return nil
		},
	}
	cmd.AddCommand(generate)

	setToken := &cobra.Command{
		Use:   "set-api-token TOKEN",
		Short: "Store an API token in the local secret store without printing it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := writeAPITokenSecret(args[0]); err != nil {
				return err
			}
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"stored": true, "name": "api_token"})
			} else {
				fmt.Println("stored secret api_token")
			}
			return nil
		},
	}
	cmd.AddCommand(setToken)

	cmd.AddCommand(&cobra.Command{
		Use:   "tokens",
		Short: "List API token metadata (never token values)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.GetJSON(cmd.Context(), "/admin/api-token", &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "revoke-token NAME",
		Short: "Revoke an API token by name",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.DeleteJSON(cmd.Context(), "/admin/api-token/"+args[0], &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})
	return cmd
}
