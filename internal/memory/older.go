package memory

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/earlier"
	"github.com/Zen1th53/marshal/internal/memory/remember"
)

// Older is a memory that an older Marshal kept for this project.
type Older struct {
	ID        string // the same each time
	Title     string // may be empty
	Body      string // may be longer than a memory here
	Category  string // "decision", "requirement", "preference", "architecture", "done" or "note"
	Confirmed bool   // false: it still waited for the user
	Time      time.Time
}

// OlderTaken says what TakeOlder did. Sentence is for the user, "" when nothing new came.
type OlderTaken struct {
	Kept, Waiting int
	Sentence      string
}

const (
	olderKind = "memory-older"
	olderKey  = "taken"
)

// TakeOlder takes the memories of an older Marshal over, each only once: one that
// the user changes or forgets here does not come back. It can be called at every
// start. A confirmed one is kept, another waits for the user. Nothing of a long
// text is lost; it becomes several memories.
func (h *Head) TakeOlder(all []Older) (OlderTaken, error) {
	var taken OlderTaken
	release, lockErr := h.beginChange()
	if lockErr != nil {
		return taken, lockErr
	}
	defer release()

	if len(all) == 0 {
		return taken, nil
	}
	saved, found, err := h.needs.Store.Get(olderKind, olderKey)
	if err != nil || found && len(saved.Bytes) == 0 {
		return taken, errors.New("it cannot be read which memories of an older Marshal are here already")
	}
	var old []earlier.Memory
	for _, m := range all {
		old = append(old, earlier.Memory(m))
	}
	marks := earlier.Marks(saved.Bytes)
	fresh, err := marks.Fresh(old)
	if err != nil || len(fresh) == 0 {
		return taken, err
	}
	var list []remember.Memory
	for _, m := range fresh {
		for _, p := range earlier.Pieces(m) {
			by := Agent
			if p.Kept {
				by = User
			}
			// What a window would not show is taken out, and sometimes nothing is left.
			title, body, err := remember.Clean(p.Title, p.Body, p.Kind)
			if err != nil {
				continue
			}
			list = append(list, remember.Memory{ID: p.ID, Title: title, Body: body, Kind: p.Kind, By: string(by), Kept: p.Kept, Made: p.Made})
		}
	}
	// The kept ones first, so that one is not added as waiting and then kept.
	slices.SortStableFunc(list, func(a, b remember.Memory) int {
		switch {
		case a.Kept && !b.Kept:
			return -1
		case b.Kept && !a.Kept:
			return 1
		}
		return 0
	})
	added, err := h.book.TakeIn(list, remember.TakenOver)
	for _, m := range added {
		if m.Kept {
			taken.Kept++
		} else {
			taken.Waiting++
		}
	}
	if len(added) > 0 {
		taken.Sentence = fmt.Sprintf("The memories of an older Marshal are here now: %d kept, %d waiting for your word.", taken.Kept, taken.Waiting)
	}
	if err != nil { // the IDs keep the next try from taking one twice
		return taken, err
	}
	marks, err = marks.With(fresh)
	if err == nil {
		err = h.needs.Store.Put(Record{Kind: olderKind, Key: olderKey, Bytes: marks, Time: time.Now().UTC()})
	}
	if err != nil {
		err = errors.New("it could not be saved which memories of an older Marshal are here now")
	}
	return taken, err
}
