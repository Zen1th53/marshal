//go:build linux && !governed

package tui

import (
	"errors"
	"strings"
	"testing"
)

// Earlier work that cannot be loaded reads as such, not as a Marshal decision
// that "could not be applied".
func TestEarlierWorkFailedLineIsPlain(t *testing.T) {
	got := earlierWorkFailedLine("codex", errors.New("decode provider history: bufio.Scanner: token too long"))
	if !strings.HasPrefix(got, "Couldn't load earlier Codex work for this project (") || !strings.HasSuffix(got, "The run does not need it.") || strings.Contains(got, "decision") {
		t.Fatalf("line: %q", got)
	}
}
