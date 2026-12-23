//go:build linux

package tui

import (
	"os"
	"strings"
	"testing"
)

// proposedRaise puts a raise of the rework limit, proposed in the chat, on the
// owner's card. It returns the request as the card names it.
func proposedRaise(t *testing.T, w *Workspace) string {
	t.Helper()
	p, err := parseMarshalProposal(`MARSHAL_PROPOSAL {"action":"setting","key":"rework-limit","value":"3"}`)
	if err != nil {
		t.Fatal(err)
	}
	p.who, p.occurrence = "Marshal", "runtime:raise-1"
	w.startPermissionQueue()
	w.enqueueValidatedMarshalProposal(p)
	object := "/marshal settings rework-limit 3"
	chatWaitFor(t, "the owner's card", func() bool {
		items := w.boardInbox()
		return len(items) == 1 && items[0].Request.Object == object
	})
	return object
}

// The No key on the card of a proposal refuses it: nothing is changed, the
// refusal is on record once, and the Marshal is told.
func TestNoKeyRefusesAProposal(t *testing.T) {
	w, _ := waitingConsole(t, true)
	before, err := w.store.GetMarshalSettings(t.Context(), w.projectID)
	if err != nil {
		t.Fatal(err)
	}
	object := proposedRaise(t, w)
	if text := waitingFrame(w, 120, 40); !strings.Contains(text, "n enter ") || !strings.Contains(text, "rework-limit") {
		t.Fatalf("the card is not on screen:\n%s", text)
	}
	waitingPress(w, "n")
	if len(w.boardInbox()) != 1 {
		t.Fatal("the key alone answered, without Enter")
	}
	waitingPress(w, "n\n")
	chatWaitFor(t, "the card to go", func() bool { return len(w.boardInbox()) == 0 })

	after, err := w.store.GetMarshalSettings(t.Context(), w.projectID)
	if err != nil || after != before {
		t.Fatalf("settings after a No: %+v, before %+v, %v", after, before, err)
	}
	events, err := w.store.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var decided []any
	for _, e := range events {
		if e.Type == "PERMISSION_DECIDED" && e.Data["object"] == object {
			decided = append(decided, e.Data["allow"])
		}
	}
	if len(decided) != 1 || decided[0] != false {
		t.Fatalf("decisions on record: %v", decided)
	}
	chatWaitFor(t, "the note to the Marshal", func() bool {
		told, _ := os.ReadFile(inboxPath(w.runtime.ProjectRoot(), "marshal"))
		return strings.Contains(string(told), "declined: "+object)
	})
}
