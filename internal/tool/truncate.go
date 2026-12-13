package tool

import (
	"fmt"
	"strings"
)

// Truncate keeps the beginning and end of large tool output. The byte limit is
// configurable; the 2000-line cap is part of the platform's stable tool contract.
func Truncate(s string, limit int) string {
	s = truncateLines(s, 2000)
	if limit <= 0 || len(s) <= limit {
		return s
	}
	keep := limit / 2
	if keep < 1 {
		keep = 1
	}
	omitted := len(s) - keep*2
	return s[:keep] + fmt.Sprintf("\n... [truncated %d bytes] ...\n", omitted) + s[len(s)-keep:]
}

func truncateLines(s string, maxLines int) string {
	if maxLines <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	head := maxLines / 2
	tail := maxLines - head
	omitted := len(lines) - head - tail
	out := append([]string{}, lines[:head]...)
	out = append(out, fmt.Sprintf("... [truncated %d lines] ...", omitted))
	out = append(out, lines[len(lines)-tail:]...)
	return strings.Join(out, "\n")
}
