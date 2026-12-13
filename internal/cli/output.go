package cli

import (
	"encoding/json"
	"fmt"
	"os"
)

// Exit codes, docs/SPEC.md §4.1.
const (
	ExitOK           = 0
	ExitError        = 1 // business failure
	ExitUsage        = 2 // bad arguments
	ExitUnauthorized = 3 // authentication failed
	ExitUnreachable  = 4 // server unreachable
)

// OutputFormat selects how command results are rendered.
type OutputFormat string

const (
	FormatText       OutputFormat = "text"
	FormatJSON       OutputFormat = "json"
	FormatStreamJSON OutputFormat = "stream-json"
)

// writeJSON marshals v as the single stdout document.
func writeJSON(v any) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fatal(ExitError, "marshal output: %v", err)
	}
	os.Stdout.Write(append(data, '\n'))
}

// writeJSONLine appends one JSON object per line (stream-json).
func writeJSONLine(v any) {
	data, err := json.Marshal(v)
	if err != nil {
		fatal(ExitError, "marshal output: %v", err)
	}
	os.Stdout.Write(append(data, '\n'))
}

// fatal prints a human-readable message to stderr and exits.
// stdout stays clean per the output protocol.
func fatal(code int, format string, args ...any) {
	fmt.Fprintf(os.Stderr, "tianguan: "+format+"\n", args...)
	os.Exit(code)
}
