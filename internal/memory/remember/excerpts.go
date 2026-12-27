package remember

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/memory/remember/past"
)

// Exclusions lets a reader check an entire conversation before cutting excerpts.
type Exclusions map[string]bool

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// Keep word pairs, numbers and longer words. A short word counts on its
// own when it is the whole title, body or reply.
func scan(text string, visit func(string, bool) bool) bool {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.Is(unicode.So, r)
	})
	for i, w := range words {
		standalone := len(words) == 1 || utf8.RuneCountInString(w) >= 6 || strings.IndexFunc(w, unicode.IsNumber) >= 0
		if visit(w, standalone) || i > 0 && visit(words[i-1]+" "+w, true) {
			return true
		}
	}
	return false
}

func (e Exclusions) add(conversation, title, body string) {
	if conversation != "" {
		e[digest("conversation:"+conversation)] = true
	}
	for _, text := range []string{title, body} {
		scan(text, func(part string, save bool) bool {
			if !save {
				part = "short:" + part
			}
			e[digest(part)] = true
			return false
		})
	}
}

func (m *Memory) record(step past.Step) {
	var discarded []past.Step
	m.Past, discarded = past.Add(m.Past, step)
	if len(discarded) > 0 {
		m.include(nil, discarded)
	}
}

// Retain fingerprints when a replacement or the history limit removes steps.
func (m *Memory) include(earlier Exclusions, steps []past.Step) {
	if m.Earlier == nil {
		m.Earlier = Exclusions{}
	}
	maps.Copy(m.Earlier, earlier)
	for _, s := range steps {
		m.Earlier.add(s.Conversation, s.Title, s.Body)
	}
}

// Matches checks a source conversation or a copy of a removed wording.
func (e Exclusions) Matches(conversation, text string) bool {
	if conversation != "" && e[digest("conversation:"+conversation)] {
		return true
	}
	return scan(text, func(part string, standalone bool) bool {
		return e[digest(part)] || standalone && e[digest("short:"+part)]
	})
}

// Excluded returns the fingerprints without exposing the removed bodies.
func (b *Book) Excluded() (Exclusions, error) {
	// Read recent deletions first so concurrent pruning cannot skip a record.
	gone, err := b.Gone()
	if err != nil {
		return nil, err
	}
	e := Exclusions{}
	for _, g := range gone {
		e.add(g.Conversation, g.Title, "")
		maps.Copy(e, g.Excluded)
	}
	records, err := b.Store.List(archiveKind)
	if err != nil {
		return nil, errors.New("the earlier exclusions could not be read")
	}
	for _, r := range records {
		var saved Exclusions
		if json.Unmarshal(r.Bytes, &saved) != nil || saved == nil {
			return nil, errDamagedGone
		}
		maps.Copy(e, saved)
	}
	return e, nil
}

// Only fingerprints survive once a deletion leaves the visible history.
const archiveKind = "memory-excluded"

func (b *Book) archive(old past.Gone) error {
	e := Exclusions(old.Excluded)
	if e == nil {
		e = Exclusions{}
	}
	e.add(old.Conversation, old.Title, "")
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return b.Store.Put(Record{Kind: archiveKind, Key: old.ID, Bytes: data, Time: old.At})
}
