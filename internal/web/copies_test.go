package web_test

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// The saved copies: each press goes out, a file comes and goes as it is, and nothing
// is brought back while a reply runs.
func TestCopiesOfTheProject(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	did := make(chan string, 8)
	do := func(what string) func(string) error {
		return func(id string) error { did <- what + id; return nil }
	}
	needs.Copies = web.CopiesNeeds{
		List: func() ([]web.ProjectCopy, int, error) {
			return []web.ProjectCopy{{ID: "c1", Made: time.Now(), Name: "notes", Same: true, Size: 2e6}}, 1, nil
		},
		Save: func() error { return errors.New("The disk is full.") }, Check: do("check "), Remove: do("remove "),
		Restore: func(id string) (string, error) { did <- "restore " + id; return "Start Marshal again.", nil },
		Open: func(id string) (string, io.ReadCloser, error) {
			return "notes.bin", io.NopCloser(strings.NewReader("whole")), nil
		},
		Take: func(from io.Reader) error {
			all, err := io.ReadAll(from)
			did <- "take " + string(all)
			return err
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.copies.copies.0.name", "notes")
	p.says(p.do("copies", "save", nil), "refused", "The disk is full.")
	p.says(p.do("copies", "remove", fields{"id": "../c1"}), "refused")
	p.says(p.do("copies", "check", fields{"id": "c1"}), "done")
	if got := <-did; got != "check c1" {
		t.Error(got)
	}
	if code, text := p.raw("GET", "/api/places/copies?what=file&id=c1", ""); code != 200 || text != "whole" {
		t.Errorf("the file is %d %q", code, text)
	}
	if code, answer := p.ask("POST", "/api/copies", "application/octet-stream", "from outside", nil); code != 200 || answer.Status != "done" {
		t.Errorf("taken was %d %v", code, answer)
	}
	if got := <-did; got != "take from outside" {
		t.Error(got)
	}
	p.tell(map[string]any{"action": "send", "text": "wait"})
	p.until("the reply", func(f frame) bool { return f.Conversation.Facts.Turn != nil })
	p.says(p.do("copies", "restore", fields{"id": "c1"}), "refused", "still runs")
	p.tell(map[string]any{"action": "stop"})
	p.waitFor("the end of the reply", func() bool { return p.do("copies", "restore", fields{"id": "c1"})["status"] == "done" })
	if got := <-did; got != "restore c1" {
		t.Error(got)
	}
	p.shows("places.copies.then", "Start Marshal again.")

	b := newBrowser(t)
	b.section("settings", "console-settings.js")
	b.run(`show({copies: {ready: true, loaded: true, unreadable: 1, trouble: "", then: "", can: {save: true, check: true, restore: true, remove: true, open: true, take: true},
	  copies: [{id: "c1", made: "2026-01-02T09:00:00Z", name: "notes", same: true, size: 2000000}]}}); press(slot, "Bring it back")`)
	b.says(`slot.textContent`, "2 MB", "One copy cannot be read.", "is saved as a copy first")
	b.run(`press(slot, "Yes, bring it back")`)
	b.last(`"copies","restore",{"id":"c1"}`)
	b.run(`press(slot, "Save a copy now")`)
	b.last(`"save"`)
	b.says(`slot.textContent`, "The copy is in the list.")
	b.calm()
}
