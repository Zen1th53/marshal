package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

// The Memory view counts and lists owner-confirmed memory, so the owner can
// check it after a restart; the list is read-only and the keys keep moving
// across the candidates and awaiting records only.
func TestMemoryViewListsConfirmedMemory(t *testing.T) {
	now := time.Now()
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: now}
	o := confirmOverview(now)
	o.ConfirmedCount = 3
	o.Confirmed = []viewdata.MemoryReviewQueueItem{
		{ID: "MEM-ok1", Title: "Reports stream to stdout", Authority: "operator", Lifecycle: model.MemoryDurable, Revision: 3, Category: model.MemoryCategoryDecision},
		{ID: "MEM-ok2", Title: "Keep the zebra note", Authority: "operator", Lifecycle: model.MemoryDurable, Revision: 2, Category: model.MemoryCategoryNote},
	}
	lines, _ := v.memoryLines(memoryPaint{Snap: memorySnapshot{Overview: o, Loaded: true, At: now}, Selected: "MEM-cand"}, 120)
	text := StripANSI(strings.Join(lines, "\n"))
	for _, want := range []string{"3 confirmed", "CONFIRMED BY YOU", "newest 2 of 3", "MEM-ok1", "Reports stream to stdout", "decision · authority operator · revision 3", "MEM-ok2", "note · authority operator"} {
		if !strings.Contains(text, want) {
			t.Errorf("view lacks %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "AWAITING YOUR CONFIRMATION") > strings.Index(text, "CONFIRMED BY YOU") {
		t.Error("CONFIRMED BY YOU is not after AWAITING YOUR CONFIRMATION")
	}
	if items := memoryItems(o); slices.ContainsFunc(items, func(it viewdata.MemoryReviewQueueItem) bool { return strings.HasPrefix(it.ID, "MEM-ok") }) {
		t.Fatal("confirmed records became selectable")
	}
	// No confirmed memory: the header still says 0 confirmed, no section.
	empty := confirmOverview(now)
	lines, _ = v.memoryLines(memoryPaint{Snap: memorySnapshot{Overview: empty, Loaded: true, At: now}}, 120)
	if text := StripANSI(strings.Join(lines, "\n")); !strings.Contains(text, "0 confirmed") || strings.Contains(text, "CONFIRMED BY YOU") {
		t.Fatalf("no confirmed memory:\n%s", text)
	}
}

// The footer offers keep and reject only on a candidate; a record awaiting
// confirmation is offered confirm, never reject.
func TestMemoryViewFooterOffersRejectOnlyForCandidates(t *testing.T) {
	now := time.Now()
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	w.memSource = &confirmMemorySource{overview: confirmOverview(now), body: "b"}
	w.openMemoryView()
	w.refreshMemory(t.Context())
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: now, memView: true}
	hints := func() []string { return w.boardHints(v) }
	w.mem.mu.Lock()
	w.mem.selected = "MEM-cand"
	w.mem.mu.Unlock()
	if h := hints(); !slices.Contains(h, "memory.reject") || !slices.Contains(h, "memory.keep") || slices.Contains(h, "memory.confirm") {
		t.Fatalf("candidate hints %v", h)
	}
	w.mem.mu.Lock()
	w.mem.selected = "MEM-dec1"
	w.mem.mu.Unlock()
	if h := hints(); slices.Contains(h, "memory.reject") || slices.Contains(h, "memory.keep") || !slices.Contains(h, "memory.confirm") {
		t.Fatalf("awaiting hints %v", h)
	}
}

// The confirm overlay says before Enter that a confirmed note does not bind
// workers; a decision carries no such line.
func TestMemoryConfirmOverlaySaysNotesDoNotBindWorkers(t *testing.T) {
	it := viewdata.MemoryReviewQueueItem{ID: "MEM-n", Revision: 1}
	note := memoryConfirmContent(it, model.MemoryRecordV2{ID: "MEM-n", Title: "t", Body: "b"}, nil)
	if !strings.Contains(strings.Join(note.header, "\n"), "not sent to workers") {
		t.Fatalf("note overlay header %q", note.header)
	}
	decision := memoryConfirmContent(it, model.MemoryRecordV2{ID: "MEM-n", Title: "t", Body: "b", ExtMeta: map[string]any{model.MemoryExtMetaCategory: "decision"}}, nil)
	if strings.Contains(strings.Join(decision.header, "\n"), "not sent to workers") {
		t.Fatalf("decision overlay header %q", decision.header)
	}
}
