package constitution

import (
	"slices"
	"strings"
	"testing"
)

// The exempt sentences are still what the protocols tell Marshal to say, and
// they are all that stops identifying a protocol.
func TestOwnerWordsComeFromTheProtocols(t *testing.T) {
	marshal, err := MarshalProtocol()
	if err != nil {
		t.Fatal(err)
	}
	manual, err := ManualPlanningProtocol()
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(marshal+" "+manual), " ")
	for _, words := range ownerWords {
		// The delivery card is named only where Marshal may mention it.
		if !strings.Contains(flat, words) && !(words == "card under From you on the Board." && projectArchitectureProtocol == "") {
			t.Errorf("no protocol says %q", words)
		}
		if ContainsMarshalProtocol(words) {
			t.Errorf("%q alone counts as the protocol", words)
		}
	}
	for _, text := range []string{marshal, manual} {
		excerpts := ProtocolExcerpts(text, 40, 32)
		dropped, longer := 0, 0
		for _, raw := range strings.Split(text, "\n") {
			line := strings.Join(strings.Fields(raw), " ")
			if len(line) < 40 {
				continue
			}
			if slices.ContainsFunc(excerpts, func(e string) bool { return e == line[:32] }) {
				continue
			}
			i := slices.IndexFunc(excerpts, func(e string) bool { return strings.HasPrefix(line, e) })
			if i < 0 {
				dropped++
				if !slices.ContainsFunc(ownerWords, func(w string) bool { return strings.Contains(w, line) }) {
					t.Errorf("a private line no longer identifies the protocol: %q", line)
				}
				continue
			}
			longer++
		}
		if dropped > 4 || longer > 6 {
			t.Errorf("%d lines dropped and %d lengthened", dropped, longer)
		}
	}
}
