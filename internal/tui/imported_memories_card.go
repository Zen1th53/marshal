package tui

import (
	"context"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/viewdata"
)

// decisionImportedMemories says that memories imported from earlier chats wait
// for a review. It only opens the Memory view: each memory is decided there.
const decisionImportedMemories = "imported-memories"

const (
	importedMemoryPrefix = "MEM-IMPORT-"
	importedMemoriesRead = 20 * time.Second
	// importedMemoriesMost bounds the list that is counted.
	importedMemoriesMost = 10000
	// importedMemoriesGrace leaves a memory to the review that is already
	// under way before the owner is asked.
	importedMemoriesGrace = 20 * time.Minute
)

type importedMemoriesAsk struct {
	following bool
	waiting   int
	more      bool // the list was longer than what is counted
	// putOff is the number the owner saw when they chose "Not now". The
	// question returns in this session only when there are more.
	putOff int
	seen   map[string]time.Time
}

// importedMemoriesNow is the open question. The first call starts the count,
// which goes on by itself: an idle screen is not painted again, so a new or a
// cleared question must ask for the paint.
func (w *Workspace) importedMemoriesNow() (v2Decision, bool) {
	s := w.v2CardState()
	s.mu.Lock()
	ask := &s.imported
	start := !ask.following && w.store != nil
	if start {
		ask.following = true
	}
	waiting, putOff, more := ask.waiting, ask.putOff, ask.more
	s.mu.Unlock()
	if start && !w.startBackground(context.Background(), w.followImportedMemories) {
		s.mu.Lock()
		s.imported.following = false
		s.mu.Unlock()
	}
	if waiting <= putOff {
		return v2Decision{}, false
	}
	return importedMemoriesDecision(waiting, more), true
}

func (w *Workspace) followImportedMemories(ctx context.Context) {
	tick := time.NewTicker(importedMemoriesRead)
	defer tick.Stop()
	for {
		w.readImportedMemories(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (w *Workspace) readImportedMemories(ctx context.Context) {
	project := workspaceMemory{w}.projectID()
	overview, err := w.queryReads().MemoryOverview(ctx, control.MemoryOverview{ProjectID: project, Limits: viewdata.MemoryOverviewLimits{Queue: importedMemoriesMost, Recalls: 1}})
	reviewed := map[string]bool{}
	w.permissions.mu.Lock()
	for key := range w.permissions.outstanding {
		if i := strings.Index(key, importedMemoryPrefix); i >= 0 {
			id, _, _ := strings.Cut(key[i:], "\x00")
			reviewed[id] = true
		}
	}
	w.permissions.mu.Unlock()
	now := time.Now()
	s := w.v2CardState()
	s.mu.Lock()
	ask := &s.imported
	before := ask.waiting
	if err == nil {
		seen := map[string]time.Time{}
		ask.waiting, ask.more = 0, len(overview.ReviewQueue) >= importedMemoriesMost
		for _, item := range overview.ReviewQueue {
			if !strings.HasPrefix(item.ID, importedMemoryPrefix) {
				continue
			}
			first, ok := ask.seen[item.ID]
			if !ok {
				first = now
			}
			seen[item.ID] = first
			if !reviewed[item.ID] || now.Sub(first) >= importedMemoriesGrace {
				ask.waiting++
			}
		}
		ask.seen = seen
		ask.putOff = min(ask.putOff, ask.waiting)
	}
	changed := ask.waiting != before
	s.mu.Unlock()
	if changed {
		w.requestRepaint()
	}
}

func importedMemoriesDecision(waiting int, more bool) v2Decision {
	title := count(waiting, "imported memory", "imported memories") + " to review"
	if more {
		title = "At least " + title
	}
	c := vm.Decision{
		Kind:        decisionImportedMemories,
		Title:       title,
		Summary:     "They come from earlier chats. None becomes project memory until it is reviewed.",
		ChangedNote: "Nothing is kept or removed by opening the list.",
		Actions:     fromYouActions("Review", "Not now"),
	}
	return v2Decision{kind: decisionImportedMemories, key: decisionImportedMemories, card: c}
}

// decideImportedMemories decides no memory. The screen that was used opens its
// own Memory page.
func (w *Workspace) decideImportedMemories(review bool) string {
	if review {
		return "The imported memories are listed under Memory."
	}
	s := w.v2CardState()
	s.mu.Lock()
	s.imported.putOff = s.imported.waiting
	s.mu.Unlock()
	return "Set aside for this session. The memories stay listed under Memory."
}
