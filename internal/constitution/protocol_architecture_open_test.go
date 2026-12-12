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
	if !strings.Contains(flat, "The architecture is ready. Press a on the Board to open Architecture, then select Accept in the Web Board.") {
		t.Error("the protocol does not say the page opens when the person presses a")
	}
	for _, want := range []string{
		"On the Board, w opens the Web Board and o lets the person decide here.",
		"Never ask the person to change file permissions, ownership or ACLs, or to use sudo or pkexec, to satisfy MARSHAL. Report the MARSHAL error instead.",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("protocol is missing %q", want)
		}
	}
}
