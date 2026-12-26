package marshal

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// takeIn is the click that brings a branch in and the one that accepts it.
func takeIn(t *testing.T, r *root, p *page, branch string) {
	t.Helper()
	p.do("work", "bring", map[string]any{"id": branch})
	runs, err := r.work.Runs()
	if err != nil || len(runs) == 0 || runs[0].Branch != branch {
		t.Fatalf("not taken in: %+v %v", runs, err)
	}
	p.do("work", "accept", map[string]any{"id": runs[0].ID})
}

// twoWait is a project of 1.0.8 with finished work on two branches.
func twoWait(t *testing.T) oldProject {
	o := newOldProject(t)
	o.branch("marshal/RUN-1/hours", "hours.txt")
	o.branch("marshal/RUN-1/prices", "prices.txt")
	o.base(`{"work_mode":"manual"}`, `{"State":"closed","Settings":{"work_mode":"manual"},"Tasks":[]}`)
	return o
}

// Old work that was taken in is not said to wait any more in either window, at once and without a new start.
func TestTakenInWorkDoesNotWait(t *testing.T) {
	o := twoWait(t)
	r := o.opened(t.TempDir())
	defer r.close()
	p, says := visit(t, r), r.needsOfTerminal(nil).Says(t.Context())
	waits := func(f frame) (string, string) { return f.notice("Make ") }
	p.until("both", func(f frame) bool { text, _ := waits(f); return strings.Count(text, "Make ") >= 2 })
	<-r.before.over
	takeIn(t, r, p, "marshal/RUN-1/hours")
	p.until("the one that is left", func(f frame) bool {
		text, button := waits(f)
		return text == workIsLeft+"\nMake prices.txt" && button == "Look at it tasks/branches"
	})
	takeIn(t, r, p, "marshal/RUN-1/prices")
	p.until("none", func(f frame) bool { text, _ := waits(f); return text == "" && len(f.Told) > 0 })
	for s := next(t, says); s.ID != earlierWork+"/marshal/RUN-1/prices" || !s.Gone; s = next(t, says) {
	}
}

// A notice that was put away does not come back when a part of its work is taken in.
func TestPutAwayStaysAwayAfterTakingIn(t *testing.T) {
	o, state := twoWait(t), t.TempDir()
	r := o.opened(state)
	defer func() { r.close() }()
	p := visit(t, r)
	p.until("both", func(f frame) bool { text, _ := f.notice("Make "); return strings.Count(text, "Make ") >= 2 })
	<-r.before.over
	r.before.mu.Lock()
	at := slices.IndexFunc(r.before.notes, func(n notice) bool { return strings.HasPrefix(n.id, earlierWork+"/") })
	id := r.before.notes[at].id
	r.before.mu.Unlock()
	r.before.putAway(id, false)
	p.until("it is away", func(f frame) bool { text, _ := f.notice("Make "); return text == "" })
	takeIn(t, r, p, strings.TrimPrefix(id, earlierWork+"/")) // what is left would have another ID
	time.Sleep(500 * time.Millisecond)                       // nothing tells that nothing comes
	if all := r.before.said(); strings.Contains(all, workIsLeft) {
		t.Errorf("it came back: %q", all)
	}
	r.close()
	r = o.opened(state)
	<-r.before.over
	if all := r.before.said(); strings.Contains(all, workIsLeft) || strings.Contains(all, "waits to be merged") {
		t.Errorf("it came back at the next start: %q", all)
	}
}

// The work that waits stands before the settings and the memories, at every start.
func TestWaitingWorkComesFirst(t *testing.T) {
	o, state := twoWait(t), t.TempDir()
	for start := range 3 {
		r := o.opened(state)
		<-r.before.over
		r.before.mu.Lock()
		var ids []string
		for _, n := range r.before.notes {
			ids = append(ids, n.id)
		}
		r.before.mu.Unlock()
		if len(ids) != 3 || !strings.HasPrefix(ids[0], earlierWork+"/") {
			t.Errorf("start %d: %q", start, ids)
		}
		r.close()
	}
}
