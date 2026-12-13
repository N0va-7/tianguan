package cli

import (
	"fmt"
	"net/url"

	"github.com/spf13/cobra"
)

func intelCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "intel", Short: "Threat-intelligence lookup (fast path, no LLM)"}
	var provider string
	var refresh bool
	lookup := &cobra.Command{
		Use: "lookup TYPE VALUE", Short: "Lookup ip/domain/hash/url IOC", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			q := url.Values{}
			if provider != "" {
				q.Set("provider", provider)
			}
			if refresh {
				q.Set("refresh", "1")
			}
			path := "/intel/" + url.PathEscape(args[0]) + "/" + url.PathEscape(args[1])
			if encoded := q.Encode(); encoded != "" {
				path += "?" + encoded
			}
			var out map[string]any
			if err := cli.GetJSON(cmd.Context(), path, &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
				return nil
			}
			merged, _ := out["merged"].(map[string]any)
			fmt.Printf("%s %s verdict=%v score=%v\n", args[0], args[1], merged["verdict"], merged["score"])
			if results, ok := out["results"].([]any); ok {
				for _, raw := range results {
					item, _ := raw.(map[string]any)
					if item["error"] != nil && item["error"] != "" {
						fmt.Printf("  %s error=%v\n", item["provider"], item["error"])
					} else {
						fmt.Printf("  %s %v score=%v cached=%v\n", item["provider"], item["verdict"], item["score"], item["cached"])
					}
				}
			}
			return nil
		},
	}
	lookup.Flags().StringVar(&provider, "provider", "", "provider filter virustotal|threatbook")
	lookup.Flags().BoolVar(&refresh, "refresh", false, "bypass cache and query providers")
	cmd.AddCommand(lookup)
	return cmd
}

func iocCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "ioc", Short: "IOC correlation"}
	cmd.AddCommand(&cobra.Command{
		Use: "correlate VALUE", Short: "Correlate IOC across intel cache, alerts and cases", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.GetJSON(cmd.Context(), "/ioc/"+url.PathEscape(args[0])+"/correlate", &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})
	return cmd
}
