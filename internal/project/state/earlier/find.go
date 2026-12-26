package earlier

import (
	"context"
	"maps"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Hit is a conversation in which a text was found.
type Hit struct {
	Conversation
	Excerpt string // one line around the first place; "" when only the title has it
}

// Texts keeps what Find has read, so that the next search need not read it again. The
// zero value is ready.
type Texts struct {
	mu sync.Mutex
	of map[string]text // by the ID of a conversation
}

type text struct {
	last  time.Time // of the conversation when it was read
	turns []Turn
}

// Find looks for a text in the titles and the words of all that Read lists, without
// regard to capital letters. It is newest first, and ends early with ctx.
func (r Reader) Find(ctx context.Context, wanted string, kept *Texts) ([]Hit, []string) {
	wanted = lower(oneLine(wanted))
	if wanted == "" {
		return nil, nil
	}
	list, notes := r.Read()
	kept.mu.Lock()
	defer kept.mu.Unlock()
	read := r.reading()
	now := map[string]text{} // what is gone from the list is forgotten
	var hits []Hit
	for _, c := range list.Conversations {
		if ctx.Err() != nil {
			maps.Copy(now, kept.of) // so nothing is read twice
			kept.of = now
			return hits, notes
		}
		one, ok := kept.of[c.ID]
		if !ok || !one.last.Equal(c.Time) {
			turns, err := read(c.ID)
			if err != nil {
				notes = append(notes, "Some earlier conversations could not be searched.")
			}
			one = text{c.Time, turns}
			if err != nil {
				one.last = time.Time{} // read again the next time
			}
		}
		now[c.ID] = one
		if excerpt, ok := one.find(wanted); ok || strings.Contains(lower(c.Title), wanted) {
			hits = append(hits, Hit{c, excerpt})
		}
	}
	kept.of = now
	return hits, notes
}

// reading returns a Turns for many conversations in a row, that asks only once which
// files there are.
func (r Reader) reading() func(id string) ([]Turn, error) {
	st := r.state()
	files := map[string]map[string]string{} // by engine and name
	var open map[string][]Turn
	return func(id string) ([]Turn, error) {
		from, name, _ := strings.Cut(id, "/")
		if from == fromOpenCode {
			if open == nil {
				_, all, _, err := r.openCode(st, "")
				if err != nil {
					return nil, err
				}
				open = all
			}
			return open[name], nil
		}
		for _, e := range engines {
			if e.name != from {
				continue
			}
			if files[from] == nil {
				all, _, err := r.allowed(e, st)
				if err != nil {
					return nil, err
				}
				files[from] = map[string]string{}
				for _, file := range all {
					files[from][nameOf(file)] = file
				}
			}
			file, ok := files[from][name]
			if !ok {
				return nil, ErrGone
			}
			h, err := e.read(r, file, false)
			return h.turns, err
		}
		turns, _, err := r.Turns(id)
		return turns, err
	}
}

const around = 60 // letters before and after the found text

func (t text) find(wanted string) (excerpt string, ok bool) {
	for _, turn := range t.turns {
		line := oneLine(turn.Text)
		low := lower(line)
		at := strings.Index(low, wanted)
		if at < 0 {
			continue
		}
		letters := []rune(line)
		from := utf8.RuneCountInString(low[:at])
		to := min(from+utf8.RuneCountInString(wanted)+around, len(letters))
		from = max(from-around, 0)
		excerpt = strings.TrimSpace(string(letters[from:to]))
		if from > 0 {
			excerpt = "…" + excerpt
		}
		if to < len(letters) {
			excerpt += "…"
		}
		return excerpt, true
	}
	return "", false
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// lower keeps the number of letters, which strings.ToLower need not do.
func lower(s string) string { return strings.Map(unicode.ToLower, s) }
