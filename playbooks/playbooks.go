// Package playbooks embeds the built-in workflow definitions.
package playbooks

import "embed"

//go:embed */workflow.json */workflow.md
var FS embed.FS
