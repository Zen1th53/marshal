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
	readAt  time.Time
	reading bool
	waiting int
	// putOff is the number the owner saw when they chose "Not now". The
	// question returns in this session only when there are more.
	putOff int
	seen   map[string]time.Time
}

// importedMemoriesNow is the open question. The count is read off the paint
// path.
func (w *Workspace) importedMemoriesNow(now time.Time) (v2Decision, bool) {
	s := w.v2CardState()
	s.mu.Lock()
	ask := &s.imported
	start := !ask.reading && w.store != nil && now.Sub(ask.readAt) >= importedMemoriesRead
	if start {
		ask.reading, ask.readAt = true, now
	}
	waiting, putOff := ask.waiting, ask.putOff
	s.mu.Unlock()
	if start && !w.startBackground(context.Background(), w.readImportedMemories) {
		s.mu.Lock()
		s.imported.reading = false
		s.mu.Unlock()
	}
	if waiting <= putOff {
		return v2Decision{}, false
	}
	return importedMemoriesDecision(waiting), true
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
	ask.reading = false
	before := ask.waiting
	if err == nil {
		seen := map[string]time.Time{}
		ask.waiting = 0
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

func importedMemoriesDecision(waiting int) v2Decision {
	c := vm.Decision{
		Kind:        decisionImportedMemories,
		Title:       count(waiting, "imported memory", "imported memories") + " to review",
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
