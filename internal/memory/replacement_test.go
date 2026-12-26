package memory

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDuplicateProposalLeavesTheUsersAnswerAlone(t *testing.T) {
	window := connected()
	old := kept(t, window, "Port", "8080")
	next := Text{"Port", "9090", Fact}
	c := must[Memory](t)(window.Propose(next, Agent, ""))
	store := window.needs.Store
	// Let the engine see the waiting proposal even after the window keeps it.
	snapshot := must[[]Record](t)(store.List("memory"))
	store.List = func(kind string) ([]Record, error) {
		if kind != "memory" {
			return window.needs.Store.List(kind)
		}
		return snapshot, nil
	}
	if err := window.ChooseSeen(c.ID, keep, c.Changed); err != nil {
		t.Fatal(err)
	}
	engine := New()
	engine.Connect(Needs{Store: store})
	said := must[string](t)(engine.proposeForEngine(next, "", old.Title))
	if len(must[[]Candidate](t)(window.Waiting())) != 0 || len(must[[]Memory](t)(window.Search(""))) != 2 || strings.Contains(said, "takes the place") {
		t.Fatal(said)
	}
}

func replacement(t *testing.T, h *Head) Candidate {
	t.Helper()
	kept(t, h, "Port", "8080")
	must[string](t)(h.proposeForEngine(Text{"Port", "9090", Fact}, "", "Port"))
	return must[[]Candidate](t)(h.Waiting())[0]
}

func TestKeepChecksTheDisplayedMemory(t *testing.T) {
	h := connected()
	c := replacement(t, h)
	old := c.Replaces
	if err := h.EditSeen(old.ID, Text{"Port", "8888", Fact}, old.Changed); err != nil {
		t.Fatal(err)
	}
	if h.ChooseSeen(c.ID, keep, c.Changed) == nil || h.KeepSeen(c.ID, c.Changed, old.ID, old.Changed) == nil || one(t, h).Body != "8888" {
		t.Fatal("a late answer overwrote the edit")
	}
	now := must[[]Candidate](t)(h.Waiting())[0].Replaces
	if h.KeepSeen(c.ID, c.Changed, "", now.Changed) == nil {
		t.Fatal("wrong target accepted")
	}
	if err := h.KeepSeen(c.ID, c.Changed, now.ID, now.Changed); err != nil || one(t, h).Body != "9090" {
		t.Fatal(err)
	}
}

func TestKeepChecksForAForgottenMemory(t *testing.T) {
	h := connected()
	c := replacement(t, h)
	if err := h.Forget(c.Replaces.ID, "", c.Replaces.Changed); err != nil {
		t.Fatal(err)
	}
	if h.ChooseSeen(c.ID, keep, c.Changed) == nil || h.KeepSeen(c.ID, c.Changed, c.Replaces.ID, c.Replaces.Changed) == nil {
		t.Fatal("the replacement silently became a new note")
	}
	if err := h.KeepSeen(c.ID, c.Changed, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
}

func TestReplacementSurvivesFailedCleanup(t *testing.T) {
	store := inMemory()
	remove := store.Delete
	store.Delete = func(kind, key string) error { return errors.New("cannot remove") }
	h := New()
	h.Connect(Needs{Store: store})
	c := replacement(t, h)
	if err := h.ChooseSeen(c.ID, keep, c.Changed); err != nil {
		t.Error(err)
	}
	store.Delete = remove
	get := store.Get
	store.Get = func(kind, key string) (Record, bool, error) { return Record{}, false, errors.New("cannot read") }
	h.Connect(Needs{Store: store})
	if h.Forget(c.Replaces.ID, "", time.Time{}) == nil {
		t.Fatal("forgot the answer without checking for the proposal")
	}
	store.Get = get
	h = New()
	h.Connect(Needs{Store: store})
	if one(t, h).Body != "9090" || len(must[[]Candidate](t)(h.Waiting())) != 0 {
		t.Error("accepted proposal still waits")
	}
	for _, choice := range []string{drop, keep} {
		if err := h.ChooseSeen(c.ID, choice, c.Changed); err == nil || !strings.Contains(err.Error(), "already answered") {
			t.Errorf("%s: %v", choice, err)
		}
	}
	if err := h.Forget(c.Replaces.ID, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if len(must[[]Candidate](t)(h.Waiting())) != 0 || len(must[[]Gone](t)(h.Gone())) != 1 {
		t.Fatal("proposal returned or counted as refused")
	}
}

func TestCorrectionsPreserveCaseAndKind(t *testing.T) {
	h := connected()
	kept(t, h, "Package", "Use Foo")
	for _, note := range []Text{{"Package", "Use foo", Fact}, {"package", "Use Foo", Fact}, {"Package", "Use Foo", Warning}} {
		said := must[string](t)(h.proposeForEngine(note, "", "Package"))
		if !strings.Contains(said, "takes the place") {
			t.Error(note, said)
		}
	}
	if len(must[[]Candidate](t)(h.Waiting())) != 3 {
		t.Fatal("missing corrections")
	}
}
