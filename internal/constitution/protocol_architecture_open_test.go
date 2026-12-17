package constitution

import (
	"strings"
	"testing"
)

// The protocol gives the owner the Board shortcut for opening a review.
func TestMarshalProtocolUsesBoardKeys(t *testing.T) {
	text, err := MarshalProtocol()
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(text), " ")
	if strings.Contains(flat, "The architecture is open in your browser") {
		t.Error("the protocol has the Marshal claim the architecture is already open")
	}
	if !strings.Contains(flat, "The architecture is ready. Press w on the Board to open the Web Board, then select Accept under Architecture.") {
		t.Error("the protocol does not say the page opens when the person presses w")
	}
	for _, want := range []string{
		"Give the terminal Board's Ctrl+K, then decide entry and the matching button on the current Web Board card.",
		"Never ask the person to change file permissions, ownership or ACLs, or to use sudo or pkexec, to satisfy MARSHAL. Report the MARSHAL error instead.",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("protocol is missing %q", want)
		}
	}
}
