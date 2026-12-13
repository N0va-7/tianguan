package cli

import (
	"fmt"
	"net/url"
	"strconv"

	"github.com/spf13/cobra"

	"tianguan/internal/alert"
	"tianguan/internal/client"
)

func alertCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "alert", Short: "Query local security alerts (fast path, no LLM)"}
	addList := func(use, short string) *cobra.Command {
		var severity, verdict, ioc, caseID, query string
		var unhandled bool
		var limit, offset int
		c := &cobra.Command{
			Use: use, Short: short, Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				cli, err := newRemoteClient()
				if err != nil {
					return err
				}
				items, total, err := queryAlerts(cmd, cli, severity, verdict, ioc, caseID, query, unhandled, limit, offset)
				if err != nil {
					return err
				}
				if format(FormatText) == FormatJSON {
					writeJSON(map[string]any{"items": items, "total": total})
					return nil
				}
				for _, item := range items {
					verdictText := item.Verdict
					if verdictText == "" {
						verdictText = "-"
					}
					fmt.Printf("%s %-9s %-10s %-6d %s\n", item.ID, item.Severity, verdictText, len(item.IOCs), item.Title)
				}
				fmt.Printf("total=%d\n", total)
				return nil
			},
		}
		c.Flags().StringVar(&severity, "severity", "", "filter severity")
		c.Flags().StringVar(&verdict, "verdict", "", "filter verdict")
		c.Flags().StringVar(&ioc, "ioc", "", "filter exact IOC value")
		c.Flags().StringVar(&caseID, "case-id", "", "filter linked case id")
		c.Flags().StringVar(&query, "q", "", "substring search in title/raw")
		c.Flags().BoolVar(&unhandled, "unhandled", false, "only alerts without verdict")
		c.Flags().IntVar(&limit, "limit", 50, "maximum alerts")
		c.Flags().IntVar(&offset, "offset", 0, "result offset")
		return c
	}
	cmd.AddCommand(addList("list", "List alerts"))
	cmd.AddCommand(addList("search", "Search alerts"))
	cmd.AddCommand(&cobra.Command{
		Use: "get ID", Short: "Show one alert", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var item alert.Alert
			if err := cli.GetJSON(cmd.Context(), "/alert/"+url.PathEscape(args[0]), &item); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(item)
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "stats", Short: "Alert count summary", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var stats alert.Stats
			if err := cli.GetJSON(cmd.Context(), "/alert/stats", &stats); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(stats)
				return nil
			}
			fmt.Printf("total=%d unhandled=%d\n", stats.Total, stats.Unhandled)
			fmt.Printf("severity=%v\nverdict=%v\nsource=%v\n", stats.BySeverity, stats.ByVerdict, stats.BySource)
			return nil
		},
	})
	return cmd
}

func queryAlerts(cmd *cobra.Command, cli *client.Client, severity, verdict, ioc, caseID, query string, unhandled bool, limit, offset int) ([]alert.Alert, int, error) {
	q := url.Values{}
	for key, value := range map[string]string{"severity": severity, "verdict": verdict, "ioc": ioc, "case_id": caseID, "q": query} {
		if value != "" {
			q.Set(key, value)
		}
	}
	if unhandled {
		q.Set("unhandled", "1")
	}
	q.Set("limit", strconv.Itoa(limit))
	q.Set("offset", strconv.Itoa(offset))
	var out struct {
		Items []alert.Alert `json:"items"`
		Total int           `json:"total"`
	}
	if err := cli.GetJSON(cmd.Context(), "/alert?"+q.Encode(), &out); err != nil {
		return nil, 0, classifyRemoteError(err)
	}
	return out.Items, out.Total, nil
}
