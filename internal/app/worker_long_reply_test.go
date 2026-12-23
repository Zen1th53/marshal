package app

import (
	"slices"
	"strings"
	"testing"
)

// A long reply is split at empty lines and list points. The points under the
// line that says the worker is blocked stay with it as its reasons.
func TestWorkerParagraphsOfALongReply(t *testing.T) {
	reply := strings.Join([]string{
		"I looked at the parser",
		"and at its tests.",
		"",
		"Done so far:",
		"- read `parse.go`",
		"  - the tokens",
		"  - the errors",
		"2. ran the tests",
		"",
		"```go",
		"func parse() {}",
		"```",
		"",
		"I cannot continue:",
		"- the folder is read-only",
		"  * and the tests write into it",
		"",
		"Tell me what to do.",
	}, "\n")
	want := []string{
		"I looked at the parser\nand at its tests.",
		"Done so far:",
		"read `parse.go`",
		"the tokens",
		"the errors",
		"ran the tests",
		"```go\nfunc parse() {}\n```",
		"I cannot continue:\n- the folder is read-only\n* and the tests write into it",
		"Tell me what to do.",
	}
	if got := workerParagraphs(reply); !slices.Equal(got, want) {
		t.Errorf("paragraphs:\n%q\nwant\n%q", got, want)
	}
}
