// Package agents embeds the built-in agent definitions shipped in the binary.
package agents

import "embed"

// FS contains the built-in YAML definitions and prompt files.
//
//go:embed *.yaml *.md
var FS embed.FS
