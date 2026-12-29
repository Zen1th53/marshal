package remember

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/memory/remember/past"
)

// goneKind is the kind of record that stays of a memory that went.
const goneKind = "memory-gone"

// Delete removes a candidate or a kept memory with every text it ever had, its title too.
// Gone still says that there was one, with the reason when there is one. One that is gone
// is no error. seen is as in Keep.
func (b *Book) Delete(id, why string, seen time.Time) error {
	why = strings.Join(strings.Fields(visible(why)), " ")
	if utf8.RuneCountInString(why) > longestWhy {
		return fmt.Errorf("the reason is longer than %d characters", longestWhy)
	}
	m, err := b.load(id)
	if errors.Is(err, errGone) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := b.target(m); err != nil {
		return err
	}
	if stale(m, seen) {
		return errStale
	}
	return b.removeWithTrace(m, why, true)
}

// removeWithTrace writes down that a memory goes and removes it. Gone leaves out one that
// is still there, so it does not matter when only the first half happens.
func (b *Book) removeWithTrace(m Memory, why string, forget bool) error {
	// A previous attempt can have stopped before removing the note.
	r, found, err := b.Store.Get(goneKind, m.ID)
	if err != nil {
		return errors.New("the earlier deletion could not be read")
	}
	if found {
		if _, ok := readGone(r); !ok || r.Key != m.ID {
			return errDamagedGone
		}
	}
	if err := b.cleanup(m); err != nil {
		return err
	}
	g := past.Gone{ID: m.ID, Title: m.Title, Kind: m.Kind, By: m.By, Conversation: m.Conversation, Kept: m.Kept, Why: why, At: after(m.Changed)}
	if forget {
		g.Forgotten = true
		m.include(nil, m.Past)
		m.Earlier.add(m.Title, m.Body)
		for _, key := range m.Sources {
			m.Earlier[key] = true
		}
		g.Excluded = m.Earlier
		g.Title = ""
	}
	if err := b.saveGone(g); err != nil {
		return errors.New("the memory could not be removed")
	}
	if err := b.remove(m.ID); err != nil {
		return err
	}
	all, _ := b.traces()
	for _, old := range past.TooMany(all) {
		// Do not archive a deletion interrupted before the note went away.
		if _, there, bad := b.Store.Get(recordKind, old.ID); bad != nil || there {
			continue
		}
		if b.archive(old) == nil { // retry at the next deletion on failure
			_ = b.Store.Delete(goneKind, old.ID)
		}
	}
	return nil
}

func (b *Book) saveGone(g past.Gone) error {
	data, err := json.Marshal(g)
	if err == nil {
		data, err = json.Marshal(savedGone{g, digest(string(data))})
	}
	if err != nil {
		return err
	}
	return b.Store.Put(Record{Kind: goneKind, Key: g.ID, Bytes: data, Time: g.At})
}

// Gone returns what stays of the memories that went, the last one first. Those
// that could be read are returned also with an error.
func (b *Book) Gone() ([]past.Gone, error) {
	all, err := b.traces()
	var gone []past.Gone
	for _, g := range all {
		if _, there, bad := b.Store.Get(recordKind, g.ID); bad != nil {
			err = errors.New("the list of forgotten memories could not all be read")
		} else if !there {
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

var errDamagedGone = errors.New("a part of the list of forgotten memories is damaged and cannot be read")

// Earlier deletion records have no checksum.
type savedGone struct {
	past.Gone
	Sum string `json:"sum,omitempty"`
}

func readGone(r Record) (past.Gone, bool) {
	var saved struct {
		savedGone
		Kept *bool `json:"kept"`
	}
	g := &saved.Gone
	if r.Kind != goneKind || !utf8.Valid(r.Bytes) || json.Unmarshal(r.Bytes, &saved) != nil || saved.Kept == nil || g.ID == "" || g.ID != r.Key || g.At.IsZero() {
		return past.Gone{}, false
	}
	g.Kept = *saved.Kept
	if saved.Sum != "" {
		data, err := json.Marshal(g)
		if err != nil || digest(string(data)) != saved.Sum {
			return past.Gone{}, false
		}
	}
	g.Forgotten = wasForget(*g)
	return *g, (g.Forgotten && g.Title == "" || validTitle(g.Title)) && slices.Contains(kinds, g.Kind) && visible(g.Why) == g.Why
}

// Earlier records distinguished dropped proposals by Kept alone.
func wasForget(g past.Gone) bool { return g.Forgotten || g.Kept || g.Why != "" }

// TellsTitle reports whether a record of goneKind still has the title of a forgotten memory.
// A wrong checksum does not take the title away, so it is not looked at.
func TellsTitle(record []byte) bool {
	var g past.Gone
	return json.Unmarshal(record, &g) == nil && g.Title != "" && wasForget(g)
}

// Titled reports whether a forgotten memory still has its title in the list, as versions
// up to 1.1.2 wrote it.
func (b *Book) Titled() bool {
	all, _ := b.traces()
	return slices.ContainsFunc(all, titled)
}

func titled(g past.Gone) bool { return g.Forgotten && g.Title != "" }

// DropTitles takes those titles out. Their fingerprints stay, so that nothing is told again.
// Each record is replaced in one step, so this can end anywhere and be done again.
func (b *Book) DropTitles() error {
	all, err := b.traces()
	for _, g := range all {
		if !titled(g) {
			continue
		}
		e := Exclusions{}
		maps.Copy(e, g.Excluded)
		e.add(g.Title, "")
		g.Excluded, g.Title = e, ""
		err = errors.Join(err, b.saveGone(g))
	}
	return err
}

func (b *Book) traces() ([]past.Gone, error) {
	records, err := b.Store.List(goneKind)
	if err != nil {
		err = errors.New("the list of forgotten memories could not all be read")
	}
	var all []past.Gone
	for _, r := range records {
		if g, ok := readGone(r); ok {
			all = append(all, g)
		} else if err == nil {
			err = errDamagedGone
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
