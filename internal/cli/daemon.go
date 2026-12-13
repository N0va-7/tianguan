package cli

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"tianguan/internal/config"
	"tianguan/internal/daemon"
)

func daemonPaths() (daemon.Paths, error) {
	paths, err := config.Resolve()
	if err != nil {
		return daemon.Paths{}, err
	}
	return daemon.DefaultPaths(paths.Home), nil
}

func serveBind(hostFlag string, portFlag int) (host string, port int, err error) {
	paths, err := config.Resolve()
	if err != nil {
		return "", 0, err
	}
	cfg, err := config.Load(paths.Config)
	if err != nil {
		return "", 0, err
	}
	host, port = cfg.Server.Host, cfg.Server.Port
	if hostFlag != "" {
		host = hostFlag
	}
	if portFlag != 0 {
		port = portFlag
	}
	return host, port, nil
}

func healthURL(host string, port int) string {
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	return fmt.Sprintf("http://%s:%d/api/health", host, port)
}

func startCmd() *cobra.Command {
	var host string
	var port int
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start the server detached in the background",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := daemonPaths()
			if err != nil {
				return err
			}
			bindHost, bindPort, err := serveBind(host, port)
			if err != nil {
				return err
			}
			argv0, err := os.Executable()
			if err != nil {
				return err
			}
			extra := []string{}
			if host != "" {
				extra = append(extra, "--host", host)
			}
			if port != 0 {
				extra = append(extra, "--port", fmt.Sprintf("%d", port))
			}
			st, err := daemon.Spawn(paths, argv0, extra, healthURL(bindHost, bindPort))
			if err != nil {
				return err
			}
			if format(FormatText) == FormatJSON {
				writeJSON(st)
			} else {
				fmt.Printf("tianguan server running pid=%d healthy=%v log=%s\n", st.Pid, st.Healthy, st.Log)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&host, "host", "", "bind host (default from config)")
	cmd.Flags().IntVar(&port, "port", 0, "bind port (default from config)")
	return cmd
}

func stopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Gracefully stop the background server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := daemonPaths()
			if err != nil {
				return err
			}
			if err := daemon.Stop(paths); err != nil {
				return err
			}
			if format(FormatText) == FormatJSON {
				writeJSON(map[string]any{"stopped": true})
			} else {
				fmt.Println("tianguan server stopped")
			}
			return nil
		},
	}
}

func restartCmd() *cobra.Command {
	var host string
	var port int
	cmd := &cobra.Command{
		Use:   "restart",
		Short: "Restart the background server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := daemonPaths()
			if err != nil {
				return err
			}
			if st := daemon.Probe(paths, ""); st.Running {
				if err := daemon.Stop(paths); err != nil {
					return err
				}
			}
			bindHost, bindPort, err := serveBind(host, port)
			if err != nil {
				return err
			}
			argv0, err := os.Executable()
			if err != nil {
				return err
			}
			extra := []string{}
			if host != "" {
				extra = append(extra, "--host", host)
			}
			if port != 0 {
				extra = append(extra, "--port", fmt.Sprintf("%d", port))
			}
			st, err := daemon.Spawn(paths, argv0, extra, healthURL(bindHost, bindPort))
			if err != nil {
				return err
			}
			if format(FormatText) == FormatJSON {
				writeJSON(st)
			} else {
				fmt.Printf("tianguan server running pid=%d healthy=%v log=%s\n", st.Pid, st.Healthy, st.Log)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&host, "host", "", "bind host (default from config)")
	cmd.Flags().IntVar(&port, "port", 0, "bind port (default from config)")
	return cmd
}

func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Report background server pid/health state",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := daemonPaths()
			if err != nil {
				return err
			}
			host, port, err := serveBind("", 0)
			if err != nil {
				return err
			}
			st := daemon.Probe(paths, healthURL(host, port))
			if format(FormatText) == FormatJSON {
				writeJSON(st)
			} else {
				state := "stopped"
				if st.Running {
					state = "running"
				}
				fmt.Printf("state=%s pid=%d healthy=%v log=%s\n", state, st.Pid, st.Healthy, st.Log)
				if st.Detail != "" {
					fmt.Printf("detail=%s\n", st.Detail)
				}
			}
			if !st.Running {
				return withExitCode(ExitError, fmt.Errorf("server not running"))
			}
			return nil
		},
	}
}

func logsCmd() *cobra.Command {
	var lines int
	var follow bool
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Print the background server log",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := daemonPaths()
			if err != nil {
				return err
			}
			tail, err := daemon.TailLog(paths, lines)
			if err != nil {
				return err
			}
			for _, line := range tail {
				fmt.Println(line)
			}
			if !follow {
				return nil
			}
			info, err := os.Stat(paths.Log)
			if err != nil {
				return err
			}
			ctx, stopSig := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stopSig()
			stop := make(chan struct{})
			go func() {
				<-ctx.Done()
				close(stop)
			}()
			return daemon.FollowLog(paths, cmd.OutOrStdout(), info.Size(), stop)
		},
	}
	cmd.Flags().IntVarP(&lines, "lines", "n", 50, "number of trailing lines to print")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "keep streaming appended log data")
	return cmd
}
