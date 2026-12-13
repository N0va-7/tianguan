package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	runtime "tianguan/internal/runtime"
	"tianguan/internal/server"
)

func serveCmd() *cobra.Command {
	var host string
	var port int
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the HTTP API/SSE server in the foreground",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			services, err := runtime.OpenLocal(".")
			if err != nil {
				return err
			}
			defer services.Close()
			if host == "" {
				host = services.Config.Server.Host
			}
			if port == 0 {
				port = services.Config.Server.Port
			}
			api := server.New(services)
			httpServer := &http.Server{
				Addr:              fmt.Sprintf("%s:%d", host, port),
				Handler:           api.Handler(),
				ReadHeaderTimeout: 10 * time.Second,
				// WriteTimeout must stay zero: SSE and synchronous LLM prompts are long-lived.
			}
			listener, err := net.Listen("tcp", httpServer.Addr)
			if err != nil {
				return err
			}
			errCh := make(chan error, 1)
			go func() {
				if gf.verbose {
					fmt.Fprintf(os.Stderr, "tianguan: serving API on http://%s\n", listener.Addr().String())
				} else {
					fmt.Fprintf(os.Stderr, "tianguan serve listening on http://%s\n", listener.Addr().String())
				}
				errCh <- httpServer.Serve(listener)
			}()

			signalCtx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			select {
			case <-signalCtx.Done():
				api.Close()
				shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				return httpServer.Shutdown(shutdownCtx)
			case err := <-errCh:
				if errors.Is(err, http.ErrServerClosed) {
					return nil
				}
				return err
			}
		},
	}
	cmd.Flags().StringVar(&host, "host", "", "listen host (default config server.host)")
	cmd.Flags().IntVar(&port, "port", 0, "listen port (default config server.port)")
	return cmd
}
