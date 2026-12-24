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
		for _, bytes := range h.Sizes {
			c.Bytes += int64(bytes)
		}
		if len(h.Turns) > 1 && n < len(all)-1 && !h.Pinned {
			c.Frees = c.Bytes - int64(h.Sizes[h.Turns[len(h.Turns)-1]])
		}
		sizes = append(sizes, c)
	}
	var cleared []Heading
	for _, id := range room.Choose(sizes, limit) {
		if keep(id) {
			continue // the next time there is another chance
		}
		h, err := b.clear(id)
		if err != nil {
			return cleared, err
		}
		cleared = append(cleared, h)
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
		r, _, err := b.store.Load(kindTurn, turnKey(h.ID, id))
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
	if err != nil || len(h.Turns) < 2 {
		return h, err
	}
	last := len(h.Turns) - 1
	// The turns go first. When it ends in the middle, the heading still names all
	// and the rest can be removed the next time.
	for _, id := range h.Turns[:last] {
		if b.store.Delete(kindTurn, turnKey(conversation, id)) != nil {
			return h, errWrite
		}
		delete(h.Sizes, id)
	}
	h.Turns, h.Cleared = h.Turns[last:], true
	return h, b.save(h)
}
