package app

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
)

// The owner reads which conversations lost their saved text, and that they can go on.
func TestLineAboutRemovedConversations(t *testing.T) {
	titled := func(titles ...string) (all []HostConversation) {
		for _, title := range titles {
			all = append(all, HostConversation{Title: title})
		}
		return all
	}
	for _, tc := range []struct {
		cut        []HostConversation
		what, have string
	}{
		{titled("A"), `an old conversation ("A")`, "It stays"},
		{titled(""), "an old conversation", "It stays"},
		{titled("A", "B", "C"), `3 old conversations ("A", "B", "C")`, "They stay"},
		{titled("", "", ""), "3 old conversations", "They stay"},
		{titled("A", "", "C"), `3 old conversations ("A", "C" and 1 more)`, "They stay"},
		{titled("A", "B", "C", "D", "E"), `5 old conversations ("A", "B", "C" and 2 more)`, "They stay"},
	} {
		want := "The saved conversations of this project were nearly full, so Marshal removed the saved text of " + tc.what + ". " +
			tc.have + " in the list and can go on as long as the provider keeps its own history."
		if got := cutLine(tc.cut); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	if got := cutLine(titled("a title\nof " + strings.Repeat("many words ", 20))); strings.Contains(got, "\n") || len(got) > 300 {
		t.Errorf("a long title makes the line %q", got)
	}
}

// Only a full journal is answered with the way out.
func TestFullJournalSaysWhatTheOwnerCanDo(t *testing.T) {
	err := fullHelp(fmt.Errorf("save the message: %w", hostlog.ErrFull))
	if !errors.Is(err, model.ErrUnavailable) || !errors.Is(err, hostlog.ErrFull) || !strings.Contains(err.Error(), "type /sessions new to begin a new conversation") {
		t.Errorf("a full journal: %v", err)
	}
	other := errors.New("another cause")
	if got := fullHelp(other); got != other {
		t.Errorf("another cause: %v", got)
	}
	if got := fullHelp(nil); got != nil {
		t.Errorf("no error: %v", got)
	}
}
