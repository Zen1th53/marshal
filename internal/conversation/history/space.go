package history

import (
	"slices"

	"github.com/Zen1th53/marshal/internal/conversation/history/room"
)

func (h *Heading) measure(turn string, bytes int) {
	if h.Sizes == nil {
		h.Sizes = map[string]int{}
	}
	h.Sizes[turn] = bytes
}

// MakeRoom removes the text of the oldest conversations when all together come
// near limit bytes, and returns those. The last turn stays, so that the
// conversation can go on. The newest one, the pinned ones and those that keep
// names lose nothing.
func (b *Book) MakeRoom(limit int64, keep func(conversation string) bool) ([]Heading, error) {
	all, err := b.List()
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(all, func(a, b Heading) int { return a.Last.Compare(b.Last) })
	var sizes []room.Conversation
	for n, h := range all {
		if h, err = b.measured(h); err != nil {
			return nil, err
		}
		c := room.Conversation{ID: h.ID}
		for id, bytes := range h.Sizes {
			for _, line := range h.After[id] {
				bytes += len(line)
			}
			c.Bytes += int64(bytes)
			if len(h.Turns) > 1 && n < len(all)-1 && !h.Pinned && id != h.Turns[len(h.Turns)-1] {
				c.Frees += int64(bytes)
			}
		}
		sizes = append(sizes, c)
	}
	var cleared []Heading
	for _, id := range room.Choose(sizes, limit) {
		if keep(id) {
			continue // the next time there is another chance
		}
		h, err := b.clear(id)
		if h.ID != "" {
			cleared = append(cleared, h)
		}
		if err != nil {
			return cleared, err
		}
	}
	return cleared, nil
}

// measured fills in the sizes that an earlier version did not write down.
func (b *Book) measured(h Heading) (Heading, error) {
	if len(h.Sizes) >= len(h.Turns) {
		return h, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.heading(h.ID)
	if err != nil {
		return h, err
	}
	for _, id := range h.Turns {
		if _, known := h.Sizes[id]; known {
			continue
		}
		r, err := b.readTurn(h, id)
		if err != nil {
			return h, errRead
		}
		h.measure(id, len(r.Data))
	}
	return h, b.save(h)
}

func (b *Book) clear(conversation string) (Heading, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	h, err := b.heading(conversation)
	if err != nil || h.Pinned || len(h.Turns) < 2 {
		return Heading{}, err
	}
	last := len(h.Turns) - 1
	// Publish the shorter list before removing any bodies.
	removed := h.Turns[:last]
	for _, id := range removed {
		delete(h.After, id)
		delete(h.Sizes, id)
		delete(h.Pending, id)
	}
	h.Turns, h.Cleared = h.Turns[last:], true
	if err := b.save(h); err != nil {
		return Heading{}, err
	}
	for _, id := range removed {
		if b.store.Delete(kindTurn, turnKey(conversation, id)) != nil {
			return h, errWrite
		}
	}
	return h, nil
}
