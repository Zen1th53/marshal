package constitution

import (
	"strings"
	"testing"
)

func TestProtocolNoPollingAndSingleReturnPackage(t *testing.T) {
	text, err := MarshalProtocol()
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"Do not poll in a loop inside one turn", "run_digest", "since the last next_cursor", "then end the turn", "Cite the relevant file:line or command for each blocker and", "give all blockers together"} {
		if !strings.Contains(text, rule) {
			t.Fatal(rule)
		}
	}
}
