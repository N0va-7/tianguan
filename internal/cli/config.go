package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"tianguan/internal/config"
)

func configCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Read and write config.json",
	}

	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "Print the whole configuration",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.Resolve()
			if err != nil {
				return err
			}
			data, err := os.ReadFile(paths.Config)
			if err != nil {
				return err
			}
			fmt.Print(string(data))
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "get KEY",
		Short: "Read a dotted key, e.g. server.port",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.Resolve()
			if err != nil {
				return err
			}
			v, err := config.Get(paths.Config, args[0])
			if err != nil {
				return err
			}
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{args[0]: v})
				return nil
			}
			out, _ := json.Marshal(v)
			fmt.Println(string(out))
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "set KEY VALUE",
		Short: "Write a dotted key; VALUE is parsed as JSON when possible",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := config.Resolve()
			if err != nil {
				return err
			}
			var value any
			if err := json.Unmarshal([]byte(args[1]), &value); err != nil {
				value = args[1] // keep as plain string
			}
			if err := config.Set(paths.Config, args[0], value); err != nil {
				return err
			}
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{args[0]: value})
			} else {
				fmt.Printf("%s = %s\n", args[0], args[1])
			}
			return nil
		},
	})

	return cmd
}
