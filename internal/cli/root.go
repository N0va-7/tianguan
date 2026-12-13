// Package cli implements the tianguan command tree (cobra).
package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

// globalFlags are persistent flags shared by every command.
type globalFlags struct {
	server       string
	token        string
	outputFormat string
	verbose      bool
}

var gf globalFlags

func rootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "tianguan",
		Short: "天关 — personal security-analysis hub for agents",
		Long: "tianguan is a personal security-analysis hub: alert intake, threat intel,\n" +
			"agent-driven triage and incident response, all exposed through a machine-first CLI.",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if gf.outputFormat == "" {
				return nil
			}
			switch OutputFormat(gf.outputFormat) {
			case FormatText, FormatJSON, FormatStreamJSON:
				return nil
			default:
				return fmt.Errorf("invalid --output-format %q", gf.outputFormat)
			}
		},
	}

	pf := root.PersistentFlags()
	pf.StringVar(&gf.server, "server", "", "server URL (env TIANGUAN_SERVER, default http://127.0.0.1:7717)")
	pf.StringVar(&gf.token, "token", "", "API token (env TIANGUAN_API_TOKEN)")
	pf.StringVar(&gf.outputFormat, "output-format", "", "text|json|stream-json")
	pf.BoolVarP(&gf.verbose, "verbose", "v", false, "debug logging on stderr")

	root.AddCommand(
		versionCmd(),
		doctorCmd(),
		serveCmd(),
		configCmd(),
		execCmd(),
		agentCmd(),
		sessionCmd(),
		secretCmd(),
		adminCmd(),
		taskCmd(),
		eventsCmd(),
		workflowCmd(),
		alertCmd(),
		intelCmd(),
		iocCmd(),
		caseCmd(),
		hostCmd(),
		sshCmd(),
		skillCmd(),
		startCmd(),
		stopCmd(),
		restartCmd(),
		statusCmd(),
		logsCmd(),
	)
	return root
}

// Execute runs the root command and returns the process exit code.
func Execute() int {
	if err := rootCmd().Execute(); err != nil {
		code := ExitError
		var coded *codedError
		if errors.As(err, &coded) {
			code = coded.code
		}
		fatal(code, "%v", err)
	}
	return ExitOK
}

// format returns the effective output format for a command-specific default.
func format(def OutputFormat) OutputFormat {
	if gf.outputFormat != "" {
		return OutputFormat(gf.outputFormat)
	}
	return def
}
