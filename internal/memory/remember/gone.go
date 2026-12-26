package remember

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/memory/remember/past"
)

// goneKind is the kind of record that stays of a memory that went.
const goneKind = "memory-gone"

// Delete removes a candidate or a kept memory with every text it ever had. Its
// title stays in Gone, with the reason when there is one. One that is gone is no
// error. seen is as in Keep.
func (b *Book) Delete(id, why string, seen time.Time) error {
	why = strings.Join(strings.Fields(visible(why)), " ")
	if utf8.RuneCountInString(why) > longestWhy {
		return fmt.Errorf("the reason is longer than %d characters", longestWhy)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r, there, err := b.Store.Get(recordKind, id)
	if err != nil {
		return fmt.Errorf("the memory could not be read: %w", err)
	}
	if !there {
		return nil
	}
	m, err := read(r)
	if err != nil {
		return b.remove(id)
	}
	if _, err := b.target(m); err != nil {
		return err
	}
	if stale(m, seen) {
		return errStale
	}
	return b.forget(m, why)
}

// forget writes down that a memory goes and removes it. Gone leaves out one that
// is still there, so it does not matter when only the first half happens.
func (b *Book) forget(m Memory, why string) error {
	if err := b.cleanup(m); err != nil {
		return err
	}
	g := past.Gone{ID: m.ID, Title: m.Title, Kind: m.Kind, By: m.By, Conversation: m.Conversation, Kept: m.Kept, Why: why, At: after(m.Changed)}
	data, err := json.Marshal(g)
	if err == nil {
		err = b.Store.Put(Record{Kind: goneKind, Key: m.ID, Bytes: data, Time: g.At})
	}
	if err != nil {
		return fmt.Errorf("the memory could not be removed: %w", err)
	}
	if err := b.remove(m.ID); err != nil {
		return err
	}
	all, _ := b.traces()
	for _, old := range past.TooMany(all) {
		_ = b.Store.Delete(goneKind, old.ID) // the next one tries again
	}
	return nil
}

// Gone returns what stays of the memories that went, the last one first. Those
// that could be read are returned also with an error.
func (b *Book) Gone() ([]past.Gone, error) {
	all, err := b.traces()
	var gone []past.Gone
	for _, g := range all {
		if _, there, _ := b.Store.Get(recordKind, g.ID); !there {
			gone = append(gone, g)
		}
	}
	slices.SortStableFunc(gone, func(x, y past.Gone) int { return y.At.Compare(x.At) })
	return gone, err
}

// wasForgotten tells a memory that was dropped or forgotten from a proposal that is
// not there because it took the place of another memory: that one leaves no trace.
func (b *Book) wasForgotten(id string) bool {
	_, there, err := b.Store.Get(goneKind, id)
	return there || err != nil
}

func (b *Book) traces() ([]past.Gone, error) {
	records, err := b.Store.List(goneKind)
	if err != nil {
		err = fmt.Errorf("the list of forgotten memories could not all be read: %w", err)
	}
	var all []past.Gone
	for _, r := range records {
		var g past.Gone
		if json.Unmarshal(r.Bytes, &g) == nil && g.ID == r.Key {
			all = append(all, g)
		} else if err == nil {
			err = errors.New("a part of the list of forgotten memories is damaged and cannot be read")
		}
	}
	return all, err
}

// History returns what happened to a memory, the oldest first.
func (b *Book) History(id string) ([]past.Step, error) {
	m, err := b.get(id)
	if err != nil {
		return nil, err
	}
	origins := []string{past.Proposed, past.TakenOver, past.FromFile}
	if len(m.Past) == 0 || !slices.Contains(origins, m.Past[0].What) { // it was saved before there was a history
		first := past.Step{What: past.Proposed, At: m.Made, By: m.By, Conversation: m.Conversation}
		return append([]past.Step{first}, m.Past...), nil
	}
	return m.Past, nil
}
