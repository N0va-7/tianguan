package tool

import (
	"strings"
	"testing"
)

func TestTruncateBytesAndLines(t *testing.T) {
	long := strings.Repeat("x", 200)
	out := Truncate(long, 100)
	if len(out) >= len(long) || !strings.Contains(out, "truncated") {
		t.Fatalf("byte truncation: %q", out)
	}
	lines := make([]string, 2100)
	for i := range lines {
		lines[i] = "line"
	}
	out = Truncate(strings.Join(lines, "\n"), 51200)
	if !strings.Contains(out, "truncated 100 lines") {
		t.Fatalf("line truncation missing marker")
	}
}
