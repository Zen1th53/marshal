package remember

import (
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/remember/past"
)

// Where the memories of TakeIn come from.
const (
	TakenOver = past.TakenOver
	FromFile  = past.FromFile
)

// TakeIn adds memories from elsewhere with their own times, and says in their
// history what brought them. An empty ID gets a new one. Left out is what is
// there already, by its ID or its text, and an ID that the user forgot. But a
// candidate with the text of a kept one is kept then, and counts as added. What
// was added is returned also with an error.
func (b *Book) TakeIn(list []Memory, what string) (added []Memory, err error) {
	var known []Memory
	for _, kept := range []bool{true, false} {
		some, err := b.All(kept)
		if err != nil { // An unread record may have the same ID.
			return nil, err
		}
		known = append(known, some...)
	}
	gone, err := b.traces()
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, g := range gone {
		ids[g.ID] = true
	}
	for _, m := range known {
		ids[m.ID] = true
	}
next:
	for _, m := range list {
		if m.Title, m.Body, err = Clean(m.Title, m.Body, m.Kind); err != nil {
			return added, err
		}
		if ids[m.ID] {
			continue
		}
		if m.ID != "" {
			if _, archived, bad := b.Store.Get(archiveKind, m.ID); bad != nil {
				return added, errors.New("the earlier exclusions could not be read")
			} else if archived {
				continue
			}
		}
		now := time.Now().UTC()
		for i, k := range known {
			if !sameText(k, m.Title, m.Body, m.Kind) {
				continue
			}
			if m.Kept && !k.Kept {
				// The user said yes to the text, not to the place of another memory.
				k.Kept, k.Changed = true, after(k.Changed)
				k.Replaces, k.TargetChanged = "", time.Time{}
				action := past.Kept
				if what == TakenOver {
					action = past.TakenOver
				}
				k.record(past.Step{What: action, At: k.Changed})
				if err := b.save(k); err != nil {
					return added, err
				}
				known[i], added = k, append(added, k)
			}
			continue next
		}
		if m.ID == "" {
			m.ID = newID()
		}
		if m.Made.IsZero() || m.Made.After(now) {
			m.Made = now
		}
		m.Made = m.Made.UTC()
		m.Changed = m.Made
		m.Past = []past.Step{{What: what, At: now, By: m.By}}
		if err := b.save(m); err != nil {
			return added, err
		}
		ids[m.ID] = true
		known, added = append(known, m), append(added, m)
	}
	return added, nil
}
