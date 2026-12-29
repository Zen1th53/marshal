package web_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// Forget cleans the saved copies, but never what the engines keep, and may not be done yet.
func TestForgetSaysWhatIsNeverCleaned(t *testing.T) {
	b := askedToForget(t)
	b.run(`press(slot, "Forget it")`)
	b.says(staysWhy, "out of any saved copies of this project", "can still hold these words, and are not Marshal's to clean.")
	b.run(`answers = {"/api/places/memory?what=gone": {status: "done", gone: [{title: "Old", kind: "fact", kept: true, at: "2026-01-01T09:00:00Z"}]}}; press(slot, "What was forgotten")`)
	b.says(`slot.textContent`, "Saved copies that Marshal has not cleaned can still hold their words.", "the files that the engines keep on this computer, which are not Marshal's to clean.")
	b.calm()
}

// A list that could not be read does not say that nothing was forgotten.
func TestUnreadForgottenListClaimsNothing(t *testing.T) {
	b := askedToForget(t)
	b.run(`answers = {"/api/places/memory?what=gone": {status: "done", gone: [], trouble: "The list could not be read."}}; press(slot, "What was forgotten")`)
	if got := b.says(`slot.textContent`, "The list could not be read."); strings.Contains(got, "Nothing was forgotten") {
		t.Errorf("the page says %s", got)
	}
	b.calm()
}

// How the cleaning went takes the place of the sentence that it runs, with every copy that
// could not be cleaned and why, also after that sentence was closed.
func TestHowTheCopiesWereCleaned(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	notices := make(chan web.Notice)
	needs.Conversation.Told = func(context.Context) <-chan web.Notice { return notices }
	away := make(chan string, 1)
	needs.Conversation.PutAway = func(id string) { away <- id }
	_, p := openWith(t, needs)
	const runs = "Marshal is taking the forgotten memory out of the saved copies of this project."
	notices <- web.Notice{ID: "copies", Text: runs}
	p.shows("told.0.text", runs)
	b := newBrowser(t)
	feed := b.whole(p)
	feed()
	b.says(`document.querySelector("#console-told").textContent`, runs)

	// The window may hear the new one without the old one being taken back first.
	lines := []string{"The copy of 2 January 2026, 09:00: It still holds forgotten words. This copy is damaged.", "The copy old of 3 January 2026, 09:00: It can still hold forgotten words. It is of a newer Marshal."}
	notices <- web.Notice{ID: "copies", Text: "Forgotten memories were taken out of 2 saved copies.", Lines: lines}
	p.shows("told.0.text", "Forgotten memories were taken out of 2 saved copies.")
	feed()
	if got := b.says(`document.querySelector("#console-told").textContent`, "taken out of 2 saved copies.", lines[0], lines[1]); strings.Contains(got, runs) {
		t.Errorf("both stand there: %s", got)
	}

	// Closed, then taken back and said anew: it is new.
	b.run(`press(document.querySelector("#console-told"), "Dismiss")`)
	p.shows("told.0", nil)
	<-away
	notices <- web.Notice{ID: "copies"}
	notices <- web.Notice{ID: "copies", Text: "No saved copy of this project holds the forgotten memory."}
	p.shows("told.0.text", "No saved copy of this project holds the forgotten memory.")
	b.calm()
}
