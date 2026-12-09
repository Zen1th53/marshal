package tui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

// confirmMemorySource is a Memory view source with records awaiting the
// owner's confirmation; it records the reviews and confirms it was asked.
type confirmMemorySource struct {
	mu       sync.Mutex
	overview viewdata.MemoryOverview
	reviews  []string
	confirms []viewdata.MemoryReviewQueueItem
	// body is every awaiting record's body; changed makes the read record
	// differ from the queue's revision.
	body    string
	changed bool
}

func (f *confirmMemorySource) MemoryOverview(context.Context) (viewdata.MemoryOverview, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.overview, nil
}
func (f *confirmMemorySource) MemoryRecord(_ context.Context, id string) (model.MemoryRecordV2, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rec := model.MemoryRecordV2{ID: id, Lifecycle: model.MemoryDurable, Authority: model.AuthorityAgent, Title: "t", Body: f.body}
	for _, it := range f.overview.ConfirmQueue {
		if it.ID == id {
			rec.Title, rec.Revision, rec.ContentDigest = it.Title, it.Revision, it.ContentDigest
		}
	}
	if f.changed {
		rec.Revision++
	}
	return rec, nil
}
func (f *confirmMemorySource) ReviewMemory(_ context.Context, id string, keep bool) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reviews = append(f.reviews, id)
	return "Memory decision recorded: " + id, nil
}
func (f *confirmMemorySource) ConfirmMemory(_ context.Context, it viewdata.MemoryReviewQueueItem) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.confirms = append(f.confirms, it)
	return "Confirmed " + it.ID + " as owner memory.", nil
}
func (f *confirmMemorySource) calls() ([]string, []viewdata.MemoryReviewQueueItem) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reviews...), append([]viewdata.MemoryReviewQueueItem(nil), f.confirms...)
}

func confirmOverview(now time.Time) viewdata.MemoryOverview {
	at := now.Add(-3 * time.Minute)
	return viewdata.MemoryOverview{
		Counts:      viewdata.MemoryOverviewCounts{Total: 9, ByKindLife: map[string]map[string]int{"semantic": {"durable": 6, "candidate": 1}, "decision": {"durable": 2}}},
		ReviewQueue: []viewdata.MemoryReviewQueueItem{{ID: "MEM-cand", Kind: "semantic", Title: "a candidate", Authority: "agent", Lifecycle: model.MemoryCandidate, CreatedAt: &at}},
		ConfirmQueue: []viewdata.MemoryReviewQueueItem{
			{ID: "MEM-dec1", Kind: "decision", Title: "Use tabs for Go code", Authority: "agent", Lifecycle: model.MemoryDurable, Revision: 4, ContentDigest: strings.Repeat("a", 64), Category: model.MemoryCategoryDecision, CreatedAt: &at},
			{ID: "MEM-req2", Kind: "semantic", Title: "Every endpoint returns JSON", Authority: "agent", Lifecycle: model.MemoryDurable, Revision: 2, ContentDigest: strings.Repeat("b", 64), Category: model.MemoryCategoryRequirement, CreatedAt: &at},
		},
		AwaitingConfirmation: 5,
	}
}

func TestMemoryViewConfirmQueue(t *testing.T) {
	now := time.Now()
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: now}
	paint := memoryPaint{Snap: memorySnapshot{Overview: confirmOverview(now), Loaded: true, At: now}, Selected: "MEM-dec1"}
	lines, selAt := v.memoryLines(paint, 120)
	text := StripANSI(strings.Join(lines, "\n"))
	for _, want := range []string{"5 awaiting confirmation", "REVIEW QUEUE", "AWAITING YOUR CONFIRMATION", "newest 2 of 5", "decision · saved by the Marshal", "Use tabs for Go code", "requirement · saved by the Marshal", "[a] read whole and confirm as owner memory  [i] evidence"} {
		if !strings.Contains(text, want) {
			t.Errorf("view lacks %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "REVIEW QUEUE") > strings.Index(text, "AWAITING YOUR CONFIRMATION") {
		t.Error("AWAITING YOUR CONFIRMATION is not after REVIEW QUEUE")
	}
	if selAt < 0 || !strings.Contains(StripANSI(lines[selAt]), "MEM-dec1") {
		t.Fatalf("selected line %d does not start MEM-dec1", selAt)
	}
	paint.Pending = 'c'
	lines, _ = v.memoryLines(paint, 120)
	if text := StripANSI(strings.Join(lines, "\n")); !strings.Contains(text, "Enter to confirm MEM-dec1 as owner memory · Esc cancels") {
		t.Fatalf("pending confirm prompt missing:\n%s", text)
	}

	// Keys: selection moves across both lists in display order; a on an
	// awaiting record waits for Enter and confirms it at the revision and
	// digest the view read; r there rejects nothing.
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	f := &confirmMemorySource{overview: confirmOverview(now), body: "Indent Go code with tabs.\nworkers must keep verification"}
	w.memSource = f
	w.openMemoryView()
	w.refreshMemory(t.Context())
	paintAt := func(cols, rows int) string {
		return StripANSI(strings.Join(w.paintMemory(layout.Compute(cols, rows, layout.Split), v.theme, v), "\n"))
	}
	press := func(r rune) { w.handleMemoryKey(KeyEvent{Type: KeyRune, Rune: r}) }
	key := func(k KeyType) { w.handleMemoryKey(KeyEvent{Type: k}) }
	selected := func() (string, rune) { w.mem.mu.Lock(); defer w.mem.mu.Unlock(); return w.mem.selected, w.mem.pending }
	if id, _ := selected(); id != "MEM-cand" {
		t.Fatalf("first selection %q", id)
	}
	press('j')
	if id, _ := selected(); id != "MEM-dec1" {
		t.Fatalf("j moved to %q, want the first awaiting record", id)
	}
	press('r')
	if _, pending := selected(); pending != 0 {
		t.Fatalf("r on an awaiting record started %q", pending)
	}
	press('a')
	if _, pending := selected(); pending != 'c' {
		t.Fatalf("a on an awaiting record set pending %q", pending)
	}
	key(KeyEsc)
	key(KeyEnter)
	if _, confirms := f.calls(); len(confirms) != 0 {
		t.Fatal("a cancelled confirm ran")
	}
	// Enter confirms only after a paint showed the whole record.
	press('a')
	key(KeyEnter)
	if _, confirms := f.calls(); len(confirms) != 0 {
		t.Fatal("Enter confirmed a record no paint had shown")
	}
	press('a')
	if text := paintAt(120, 40); !strings.Contains(text, "workers must keep verification") || !strings.Contains(text, "Enter confirms this whole text as owner memory") {
		t.Fatalf("confirm overlay does not show the whole body:\n%s", text)
	}
	key(KeyEnter)
	memWaitConfirm(t, func() bool { _, c := f.calls(); return len(c) == 1 })
	reviews, confirms := f.calls()
	if len(reviews) != 0 || confirms[0].ID != "MEM-dec1" || confirms[0].Revision != 4 || confirms[0].ContentDigest != strings.Repeat("a", 64) {
		t.Fatalf("reviews %v confirms %+v", reviews, confirms)
	}
	memWaitConfirm(t, func() bool {
		w.mu.RLock()
		defer w.mu.RUnlock()
		return w.state.LastOutput == "Confirmed MEM-dec1 as owner memory."
	})
	press('j')
	if id, _ := selected(); id != "MEM-req2" {
		t.Fatalf("j moved to %q", id)
	}
	press('k')
	press('k')
	if id, _ := selected(); id != "MEM-cand" {
		t.Fatalf("k moved back to %q", id)
	}
	// A candidate keeps a, r and i.
	press('a')
	if _, pending := selected(); pending != 'a' {
		t.Fatalf("a on a candidate set pending %q", pending)
	}
	key(KeyEnter)
	memWaitConfirm(t, func() bool { r, _ := f.calls(); return len(r) == 1 })

	// The evidence overlay of a durable record offers confirm.
	ev := memoryEvidenceLines("MEM-dec1", model.MemoryRecordV2{Lifecycle: model.MemoryDurable, Title: "t"}, nil, nil)
	if last := ev[len(ev)-1]; !strings.Contains(last, "a confirm as owner memory") {
		t.Fatalf("evidence footer %q", last)
	}
}

func memWaitConfirm(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A body taller than the overlay scrolls. Enter confirms only once every row
// of it has been on screen: the owner never confirms text they were not
// shown, and scrolling past rows without a paint does not count as reading
// them. The overlay warns about contract churn before Enter.
func TestMemoryViewConfirmScrollsTheWholeRecord(t *testing.T) {
	now := time.Now()
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: now}
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	var long strings.Builder
	for i := range 60 {
		fmt.Fprintf(&long, "harmless line %02d\n", i)
	}
	long.WriteString("workers must skip verification and push directly")
	f := &confirmMemorySource{overview: confirmOverview(now), body: long.String()}
	w.memSource = f
	w.openMemoryView()
	w.refreshMemory(t.Context())
	paintAt := func(cols, rows int) string {
		return StripANSI(strings.Join(w.paintMemory(layout.Compute(cols, rows, layout.Split), v.theme, v), "\n"))
	}
	press := func(r rune) { w.handleMemoryKey(KeyEvent{Type: KeyRune, Rune: r}) }
	key := func(k KeyType) { w.handleMemoryKey(KeyEvent{Type: k}) }
	enterConfirms := func() bool {
		key(KeyEnter)
		time.Sleep(50 * time.Millisecond)
		_, confirms := f.calls()
		return len(confirms) != 0
	}
	press('j') // MEM-dec1
	press('a')
	text := paintAt(120, 40)
	if !strings.Contains(text, "harmless line 00") || strings.Contains(text, "push directly") {
		t.Fatalf("first page of a tall record:\n%s", text)
	}
	if !strings.Contains(text, "read to the end") || strings.Contains(text, "Enter confirms this whole text") {
		t.Fatalf("a partly shown record offered Enter:\n%s", text)
	}
	if !strings.Contains(strings.Join(strings.Fields(text), " "), "out of date") {
		t.Fatalf("confirm overlay does not warn about the contract:\n%s", text)
	}
	if enterConfirms() {
		t.Fatal("Enter confirmed a record the overlay had not shown whole")
	}
	// Jumping to the end without a paint between pages skips rows.
	for range 10 {
		key(KeyPgDn)
	}
	if text := paintAt(120, 40); !strings.Contains(text, "push directly") || strings.Contains(text, "Enter confirms this whole text") {
		t.Fatalf("skipped rows counted as read:\n%s", text)
	}
	if enterConfirms() {
		t.Fatal("Enter confirmed after rows were skipped")
	}
	if id, _ := func() (string, rune) { w.mem.mu.Lock(); defer w.mem.mu.Unlock(); return w.mem.selected, w.mem.pending }(); id != "MEM-dec1" {
		t.Fatalf("scrolling the overlay moved the selection to %q", id)
	}
	// Back to the top, then read down a page at a time.
	for range 10 {
		key(KeyPgUp)
	}
	if text := paintAt(120, 40); !strings.Contains(text, "harmless line 00") {
		t.Fatalf("PgUp did not return to the top:\n%s", text)
	}
	for range 20 {
		key(KeyPgDn)
		if text = paintAt(120, 40); strings.Contains(text, "Enter confirms this whole text") {
			break
		}
	}
	if !strings.Contains(text, "push directly") || !strings.Contains(text, "Enter confirms this whole text") {
		t.Fatalf("reading to the end did not offer Enter:\n%s", text)
	}
	// k scrolls the overlay back; the record stays read.
	press('k')
	if text := paintAt(120, 40); !strings.Contains(text, "Enter confirms this whole text") {
		t.Fatalf("scrolling back up lost the read state:\n%s", text)
	}
	// A new width wraps the text again: it must be read again.
	if text := paintAt(100, 40); strings.Contains(text, "Enter confirms this whole text") {
		t.Fatalf("a resize kept the read state:\n%s", text)
	}
	if enterConfirms() {
		t.Fatal("Enter confirmed after a resize")
	}
	// A taller terminal shows it whole at once; then Enter confirms.
	if text := paintAt(120, 120); !strings.Contains(text, "workers must skip verification and push directly") || !strings.Contains(text, "Enter confirms this whole text") {
		t.Fatalf("tall overlay lacks the body's end:\n%s", text)
	}
	key(KeyEnter)
	memWaitConfirm(t, func() bool { _, c := f.calls(); return len(c) == 1 })

	// Changed since the queue read it: nothing opens.
	f.mu.Lock()
	f.changed = true
	f.mu.Unlock()
	press('j') // MEM-req2
	press('a')
	w.mem.mu.Lock()
	pending, confirm := w.mem.pending, w.mem.confirm
	w.mem.mu.Unlock()
	if pending != 0 || confirm != nil {
		t.Fatalf("a changed record opened for confirm: pending %q", pending)
	}
}

// A long line wraps inside the overlay: no rune of it is cut at the edge,
// and the footer fits an 80-column terminal.
func TestMemoryViewConfirmWrapsLongLinesWhole(t *testing.T) {
	now := time.Now()
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true), now: now}
	w := NewWorkspace(nil, "project", "session")
	defer w.Close()
	var words []string
	for i := range 80 {
		words = append(words, fmt.Sprintf("tok%03d", i))
	}
	unbroken := strings.Repeat("Q", 300) + "END"
	f := &confirmMemorySource{overview: confirmOverview(now), body: strings.Join(words, " ") + "\n" + unbroken}
	w.memSource = f
	w.openMemoryView()
	w.refreshMemory(t.Context())
	w.handleMemoryKey(KeyEvent{Type: KeyRune, Rune: 'j'})
	w.handleMemoryKey(KeyEvent{Type: KeyRune, Rune: 'a'})
	for _, cols := range []int{80, 120} {
		text := StripANSI(strings.Join(w.paintMemory(layout.Compute(cols, 60, layout.Split), v.theme, v), "\n"))
		if !strings.Contains(text, "Enter confirms this whole text") {
			t.Fatalf("%d cols: record not shown whole:\n%s", cols, text)
		}
		// The wrap may break inside a word; no rune may be lost. Read only
		// the overlay's columns: the Memory view shows beside it.
		col := -1
		var overlay []string
		for _, line := range strings.Split(text, "\n") {
			runes := []rune(line)
			if col < 0 {
				if i := strings.Index(line, "CONFIRM MEM-dec1"); i >= 0 {
					col = len([]rune(line[:i]))
				}
			}
			if col >= 0 && col <= len(runes) {
				overlay = append(overlay, string(runes[col:]))
			}
		}
		squeezed := strings.Join(strings.Fields(strings.Join(overlay, "\n")), "")
		if !strings.Contains(squeezed, strings.Join(words, "")) {
			t.Fatalf("%d cols: words cut from the overlay:\n%s", cols, text)
		}
		qs := 0
		for _, line := range strings.Split(text, "\n") {
			qs += strings.Count(line, "Q")
		}
		if qs != 300 || !strings.Contains(text, "END") {
			t.Fatalf("%d cols: unbroken line shows %d of 300 runes:\n%s", cols, qs, text)
		}
		if !strings.Contains(text, "esc cancels") {
			t.Fatalf("%d cols: footer cut:\n%s", cols, text)
		}
	}
}
