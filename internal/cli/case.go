package cli

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"tianguan/internal/kase"
)

func splitCSV(value string) []string {
	out := []string{}
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func readTextFileOrStdin(path string) (string, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	return string(data), err
}

func caseCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "case", Short: "Investigation case archive"}

	list := &cobra.Command{
		Use: "list", Short: "List cases", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			status, _ := cmd.Flags().GetString("status")
			severity, _ := cmd.Flags().GetString("severity")
			query, _ := cmd.Flags().GetString("q")
			limit, _ := cmd.Flags().GetInt("limit")
			offset, _ := cmd.Flags().GetInt("offset")
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			q := url.Values{}
			for key, value := range map[string]string{"status": status, "severity": severity, "q": query} {
				if value != "" {
					q.Set(key, value)
				}
			}
			q.Set("limit", strconv.Itoa(limit))
			q.Set("offset", strconv.Itoa(offset))
			var out struct {
				Items []kase.Case `json:"items"`
				Total int         `json:"total"`
			}
			if err := cli.GetJSON(cmd.Context(), "/case?"+q.Encode(), &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
				return nil
			}
			for _, item := range out.Items {
				fmt.Printf("%s %-8s %-14s %-26s %s\n", item.DisplayID, item.Severity, item.Status, item.ID, item.Title)
			}
			fmt.Printf("total=%d\n", out.Total)
			return nil
		},
	}
	list.Flags().String("status", "", "filter status")
	list.Flags().String("severity", "", "filter severity")
	list.Flags().String("q", "", "substring search in title/summary")
	list.Flags().Int("limit", 50, "maximum cases")
	list.Flags().Int("offset", 0, "result offset")
	cmd.AddCommand(list)

	cmd.AddCommand(&cobra.Command{
		Use: "show ID", Short: "Show one case with links", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out kase.Details
			if err := cli.GetJSON(cmd.Context(), "/case/"+url.PathEscape(args[0]), &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
				return nil
			}
			fmt.Printf("%s %-8s %-14s %-26s %s\n", out.Case.DisplayID, out.Case.Severity, out.Case.Status, out.Case.ID, out.Case.Title)
			if out.Case.Summary != "" {
				fmt.Printf("\n%s\n", out.Case.Summary)
			}
			for _, link := range out.Links {
				fmt.Printf("link %-12s %s\n", link.Kind, link.RefID)
			}
			return nil
		},
	})

	create := &cobra.Command{
		Use: "create", Short: "Create a case", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			title, _ := cmd.Flags().GetString("title")
			severity, _ := cmd.Flags().GetString("severity")
			summary, _ := cmd.Flags().GetString("summary")
			tags, _ := cmd.Flags().GetString("tags")
			if strings.TrimSpace(title) == "" {
				return fmt.Errorf("--title is required")
			}
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out kase.Details
			if err := cli.PostJSON(cmd.Context(), "/case", map[string]any{"title": title, "severity": severity, "summary": summary, "tags": splitCSV(tags)}, &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
			} else {
				fmt.Printf("%s %s %s\n", out.Case.DisplayID, out.Case.ID, out.Case.Title)
			}
			return nil
		},
	}
	create.Flags().String("title", "", "case title")
	create.Flags().String("severity", "medium", "critical|high|medium|low|info")
	create.Flags().String("summary", "", "markdown summary")
	create.Flags().String("tags", "", "comma-separated tags")
	cmd.AddCommand(create)

	update := &cobra.Command{
		Use: "update ID", Short: "Update case fields", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			for _, key := range []string{"title", "status", "severity", "summary"} {
				if cmd.Flags().Changed(key) {
					value, _ := cmd.Flags().GetString(key)
					body[key] = value
				}
			}
			if cmd.Flags().Changed("tags") {
				value, _ := cmd.Flags().GetString("tags")
				body["tags"] = splitCSV(value)
			}
			if len(body) == 0 {
				return fmt.Errorf("at least one update flag is required")
			}
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out kase.Case
			if err := cli.DoJSON(cmd.Context(), http.MethodPatch, "/case/"+url.PathEscape(args[0]), body, &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
			} else {
				fmt.Printf("%s %-8s %-14s %-26s %s\n", out.DisplayID, out.Severity, out.Status, out.ID, out.Title)
			}
			return nil
		},
	}
	update.Flags().String("title", "", "new title")
	update.Flags().String("status", "", "open|investigating|resolved|false_positive")
	update.Flags().String("severity", "", "critical|high|medium|low|info")
	update.Flags().String("summary", "", "new summary")
	update.Flags().String("tags", "", "comma-separated replacement tags")
	cmd.AddCommand(update)

	comment := &cobra.Command{
		Use: "comment ID", Short: "Append a markdown comment/report", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			markdown, _ := cmd.Flags().GetString("markdown")
			file, _ := cmd.Flags().GetString("file")
			if file != "" {
				text, err := readTextFileOrStdin(file)
				if err != nil {
					return err
				}
				markdown = text
			}
			if strings.TrimSpace(markdown) == "" {
				return fmt.Errorf("--markdown or --file is required")
			}
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out kase.Event
			if err := cli.PostJSON(cmd.Context(), "/case/"+url.PathEscape(args[0])+"/comment", map[string]any{"markdown": markdown}, &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
			} else {
				fmt.Printf("comment %s case=%s\n", out.ID, out.CaseID)
			}
			return nil
		},
	}
	comment.Flags().String("markdown", "", "markdown text")
	comment.Flags().String("file", "", "read markdown from file, or - for stdin")
	cmd.AddCommand(comment)

	cmd.AddCommand(&cobra.Command{
		Use: "link ID KIND REF_ID", Short: "Link alert/session/workflow_run/ssh_audit to a case", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.PostJSON(cmd.Context(), "/case/"+url.PathEscape(args[0])+"/link", map[string]any{"kind": args[1], "ref_id": args[2]}, &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use: "timeline ID", Short: "Show case timeline", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out kase.Timeline
			if err := cli.GetJSON(cmd.Context(), "/case/"+url.PathEscape(args[0])+"/timeline", &out); err != nil {
				return classifyRemoteError(err)
			}
			if format(FormatText) == FormatJSON {
				writeJSON(out)
				return nil
			}
			for _, item := range out.Items {
				if item.Event != nil {
					fmt.Printf("%s event %-8s %-16s %s\n", item.CreatedAt.Format("15:04:05"), item.Event.Action, item.Event.Actor, item.Event.ID)
				} else if item.Link != nil {
					fmt.Printf("%s link   %-12s %s\n", item.CreatedAt.Format("15:04:05"), item.Link.Kind, item.Link.RefID)
				}
			}
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use: "delete ID", Short: "Delete a case archive", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			var out map[string]any
			if err := cli.DeleteJSON(cmd.Context(), "/case/"+url.PathEscape(args[0]), &out); err != nil {
				return classifyRemoteError(err)
			}
			writeJSON(out)
			return nil
		},
	})
	return cmd
}
