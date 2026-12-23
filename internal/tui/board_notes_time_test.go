package tui

import (
	"testing"
	"time"
)

// What the background Marshal said before this window opened is older than the
// window's own notice, which therefore leads Activity.
func TestHostNotesKeepTheirTime(t *testing.T) {
	w := &Workspace{}
	w.SetWorkspaceNotice("This project's background Marshal is still v1.0.9.")
	for _, text := range []string{"first", "second"} {
		w.addHostNote(hostedNote{At: time.Now().Add(-time.Minute), Text: text})
	}
	if notes, folded := w.noteList(), w.foldedNotes(); len(notes) != 3 || notes[0].Text != w.workspaceNotice || len(folded) != 3 || folded[0].Text != w.workspaceNotice {
		t.Fatalf("notes %+v, folded %+v", notes, folded)
	}
	if w.answer != w.workspaceNotice {
		t.Errorf("the notice is not shown: %q", w.answer)
	}
}
