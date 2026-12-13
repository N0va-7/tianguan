package cli

import (
	"os"
	"strings"

	"github.com/spf13/cobra"

	"tianguan/internal/client"
)

func eventsCmd() *cobra.Command {
	var channels string
	var replay bool
	cmd := &cobra.Command{
		Use:   "events",
		Short: "Follow server events as JSON lines (SSE)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cli, err := newRemoteClient()
			if err != nil {
				return err
			}
			parts := []string{"*"}
			if strings.TrimSpace(channels) != "" {
				parts = nil
				for _, part := range strings.Split(channels, ",") {
					if part = strings.TrimSpace(part); part != "" {
						parts = append(parts, part)
					}
				}
			}
			resp, err := cli.ConnectEvents(cmd.Context(), parts, replay)
			if err != nil {
				return classifyRemoteError(err)
			}
			stream := client.NewSSEStream(resp)
			defer stream.Close()
			return stream.ReadLoop(cmd.Context(), func(eventType string, data []byte) {
				_, _ = os.Stdout.Write(append(data, '\n'))
			})
		},
	}
	cmd.Flags().StringVar(&channels, "channels", "*", "comma-separated channels such as session:<id>,workflow,case:<id>")
	cmd.Flags().BoolVar(&replay, "replay", true, "replay bounded recent history before live events")
	return cmd
}
