package remember

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/memory/remember/past"
)

// Exclusions holds fingerprints of earlier wordings and their source turns.
type Exclusions map[string]bool

// A duplicate or replacement may bring another source for the same fact.
// Keep every known ID even if one version cannot be traced.
func (m *Memory) addSources(keys []string, oldest time.Time) bool {
	if len(keys) == 0 && len(m.Sources) == 0 {
		return false
	}
	earlier := oldest.Before(m.Oldest)
	if earlier {
		m.Oldest = oldest
	}
	before := len(m.Sources)
	if before == 0 || len(keys) == 0 {
		keys = append(slices.Clone(keys), "unknown")
	}
	for _, key := range keys {
		if !slices.Contains(m.Sources, key) {
			m.Sources = append(m.Sources, key)
		}
	}
	return earlier || before != len(m.Sources)
}

func sourceKeys(ids []string) []string {
	var keys []string
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return nil
		}
		keys = append(keys, "turn:"+digest(id))
	}
	return keys
}

// Rules collects forgotten sources and the latest Forget.
type Rules struct {
	excluded Exclusions
	latest   time.Time
	ids      map[string]bool
	forgets  []forgotten
	told     Exclusions // what the kept notes say that engines are told
}

type forgotten struct {
	at       time.Time
	excluded Exclusions
}

// AllowsMemory reports whether engines are told a kept note. The user kept it, so it is
// withheld only when it comes from a forgotten turn, quotes a forgotten
// wording or code, or has an untraced engine source. A later decision to
// keep it takes precedence.
func (r Rules) AllowsMemory(m Memory) bool {
	decided := m.decided()
	for _, f := range r.forgets {
		if decided.After(f.at) {
			continue
		}
		if len(m.Sources) == 0 || slices.Contains(m.Sources, "unknown") {
			if m.By != byUser && !m.confirmedImport() {
				return false
			}
		}
		if slices.ContainsFunc(m.Sources, func(key string) bool { return f.excluded[key] }) ||
			f.excluded.quotes(m.Title, nil) || f.excluded.quotes(m.Body, nil) ||
			f.excluded.holds(m.Body) || f.excluded.codeIn(m.Title) || f.excluded.codeIn(m.Body) {
			return false
		}
	}
	return true
}

// An import has no source turn. Its missing source does not disqualify a
// correction the user approved. History always keeps the first and last steps.
func (m Memory) confirmedImport() bool {
	if len(m.Past) == 0 || (m.Past[0].What != past.FromFile && m.Past[0].What != past.TakenOver) {
		return false
	}
	switch m.Past[len(m.Past)-1].What {
	case past.Kept, past.Replaced, past.Changed, past.BroughtBack:
		return true
	}
	return false
}

// byUser is Memory.By of a note that the user wrote or brought along.
const byUser = "user"

// decided is when the user last said yes to what a note says. What came from an older
// Marshal came without a click.
func (m Memory) decided() time.Time {
	if len(m.Past) == 0 { // it was saved before there was a history
		return m.Changed
	}
	for _, s := range slices.Backward(m.Past) {
		if s.What == past.TakenOver {
			// An earlier edit to a waiting proposal was not a Keep either.
			return time.Time{}
		}
		if s.What != past.Proposed {
			return s.At
		}
	}
	return time.Time{}
}

// Revision changes on Forget and stays stable when the visible list is pruned.
func (r Rules) Revision() string {
	if len(r.ids) == 0 {
		return ""
	}
	return digest(strings.Join(slices.Sorted(maps.Keys(r.ids)), ""))
}

// Allows checks the full lineage and text before an excerpt is cut.
func (r Rules) Allows(sources []string, oldest time.Time, texts ...string) bool {
	if len(r.ids) == 0 {
		return true
	}
	return r.allowsKeys(sourceKeys(sources), oldest, texts...)
}

func (r Rules) allowsKeys(keys []string, oldest time.Time, texts ...string) bool {
	// Even an independent turn must be known to postdate the last Forget.
	if len(keys) == 0 || !oldest.After(r.latest) {
		return false
	}
	for _, key := range keys {
		if r.excluded[key] {
			return false
		}
	}
	for _, text := range texts {
		if r.repeats(text) {
			return false
		}
	}
	return true
}

func (r *Rules) merge(id string, at time.Time, saved Exclusions) {
	r.ids[digest(id)] = true
	for key, value := range saved {
		if value {
			r.excluded[key] = true
		}
	}
	if at.IsZero() {
		at = undated
	}
	if at.After(r.latest) {
		r.latest = at
	}
	r.forgets = append(r.forgets, forgotten{at, saved})
}

// undated stands for the time of a Forget that is not known: nothing is later.
var undated = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func split(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.Is(unicode.So, r)
	})
}

func numbered(word string) bool { return strings.ContainsFunc(word, unicode.IsNumber) }

// Keep word pairs, numbers and longer words. A short word counts on its
// own when it is the whole title, body or reply.
func scan(text string, visit func(string, bool) bool) bool {
	words := split(strings.ToLower(text))
	for i, w := range words {
		standalone := len(words) == 1 || distinctive(w)
		if visit(w, standalone) || i > 0 && visit(words[i-1]+" "+w, true) {
			return true
		}
	}
	return false
}

func (e Exclusions) add(title, body string) {
	for _, text := range []string{title, body} {
		if text == "" {
			continue
		}
		words := split(strings.ToLower(text))
		if len(words) == 0 {
			e["symbols:"+strconv.Itoa(len(text))] = true
			e["quote:"+digest(text)] = true
		} else if len(words) <= passage {
			e["quote:"+digest(strings.Join(words, " "))] = true
		}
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
		m.Earlier.add(s.Title, s.Body)
	}
}

// repeats reports whether a text has something of a forgotten wording. What a kept note
// says too is no sign of it, because engines are told that note.
func (r Rules) repeats(text string) bool {
	if r.excluded.quotes(text, r.told) {
		return true
	}
	return scan(text, func(part string, standalone bool) bool {
		word, short := digest(part), digest("short:"+part)
		return (r.excluded[word] || standalone && r.excluded[short]) && !r.told[word] && !r.told[short]
	})
}

// Four consecutive words distinguish a passage from shared vocabulary.
// The three adjacent pairs are available even in older deletion records.
const passage = 4

func distinctive(w string) bool { return utf8.RuneCountInString(w) >= 6 || numbered(w) }

func (e Exclusions) quotes(text string, allowed Exclusions) bool {
	words := split(strings.ToLower(text))
	pairs := 0
	for i := range words {
		if i > 0 {
			pair := digest(words[i-1] + " " + words[i])
			if e[pair] && !allowed[pair] {
				pairs++
				// Short shared lead-ins such as "the gate code is" can
				// precede different values. Require a distinctive word or a fifth word.
				if pairs >= passage || pairs == passage-1 && slices.ContainsFunc(words[i+1-passage:i+1], distinctive) {
					return true
				}
			} else {
				pairs = 0
			}
		}
		// A complete short title or body can also occur within a longer note.
		for n := 1; n <= passage && n <= i+1; n++ {
			key := "quote:" + digest(strings.Join(words[i+1-n:i+1], " "))
			if e[key] && !allowed[key] {
				return true
			}
		}
	}
	// Punctuation alone has no words. Try only recorded byte lengths.
	for key := range e {
		length, ok := strings.CutPrefix(key, "symbols:")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(length)
		if err != nil || n <= 0 {
			continue
		}
		for i := 0; i <= len(text)-n; i++ {
			key := "quote:" + digest(text[i:i+n])
			if e[key] && !allowed[key] {
				return true
			}
		}
	}
	return false
}

// holds reports whether a text says nothing but these wordings.
func (e Exclusions) holds(text string) bool {
	words := false
	return !scan(text, func(part string, _ bool) bool {
		words = true
		return !e[digest(part)] && !e[digest("short:"+part)]
	}) && words
}

// shortestCode is how many letters and digits a code has at least. A shorter number, as in
// "3 days", says nothing of a forgotten note.
const shortestCode = 4

// codeIn reports whether a text says a code of these wordings, among whatever other words: a
// word with a number, together with what is written before it without a space, as in KEY-12,
// or with other numbers in a row, as in 90 123 45 67; or a long word in capitals.
func (e Exclusions) codeIn(text string) bool {
	before, size := "", 0 // the word before, and the length of the forgotten part that ends there
	for _, field := range strings.Fields(text) {
		for i, written := range split(field) {
			w := strings.ToLower(written)
			together := i > 0 || numbered(before) && numbered(w)
			if !together || !e[digest(before+" "+w)] {
				size = 0
			}
			size += utf8.RuneCountInString(w)
			capitals := written != w && written == strings.ToUpper(written) && utf8.RuneCountInString(w) >= 6
			if (numbered(w) && size >= shortestCode || capitals) && e[digest(w)] {
				return true
			}
			before = w
		}
	}
	return false
}

// Excluded returns the fingerprints without exposing the removed bodies.
func (b *Book) Excluded() (Rules, error) {
	// Read recent deletions first so concurrent pruning cannot skip a record.
	gone, err := b.Gone()
	if err != nil {
		return Rules{}, err
	}
	e := Rules{excluded: Exclusions{}, ids: map[string]bool{}, told: Exclusions{}}
	drops := map[string]bool{}
	for _, g := range gone {
		if !g.Forgotten {
			drops[g.ID] = true
			continue
		}
		saved := Exclusions{}
		maps.Copy(saved, g.Excluded)
		saved.add(g.Title, "")
		e.merge(g.ID, g.At, saved)
	}
	records, err := b.Store.List(archiveKind)
	if err != nil {
		return Rules{}, errors.New("the earlier exclusions could not be read")
	}
	for _, r := range records {
		if drops[r.Key] {
			continue
		}
		var saved archivedForget
		if r.Kind != archiveKind || r.Key == "" || json.Unmarshal(r.Bytes, &saved) != nil {
			return Rules{}, errDamagedGone
		}
		if saved.Sum != "" {
			sum := saved.Sum
			saved.Sum = ""
			data, err := json.Marshal(saved)
			if err != nil || digest(string(data)) != sum {
				return Rules{}, errDamagedGone
			}
		}
		if saved.Excluded == nil {
			// Older archives contain only fingerprints and can include drops.
			if json.Unmarshal(r.Bytes, &saved.Excluded) != nil || saved.Excluded == nil {
				return Rules{}, errDamagedGone
			}
			saved.At = r.Time
		} else if saved.At.IsZero() {
			return Rules{}, errDamagedGone
		}
		e.merge(r.Key, saved.At, saved.Excluded)
	}
	if len(e.ids) == 0 {
		return e, nil
	}
	kept, _ := b.All(true) // one that cannot be read is not told either
	for _, m := range kept {
		if e.AllowsMemory(m) {
			e.told.add(m.Title, m.Body)
		}
	}
	return e, nil
}

// Keep the deletion time inside the record even in stores without timestamps.
type archivedForget struct {
	Sum      string     `json:"sum,omitempty"`
	At       time.Time  `json:"forgottenAt"`
	Excluded Exclusions `json:"excluded"`
}

const archiveKind = "memory-excluded"

func (b *Book) archive(old past.Gone) error {
	if !old.Forgotten {
		return b.Store.Delete(archiveKind, old.ID)
	}
	e := Exclusions(old.Excluded)
	if e == nil {
		e = Exclusions{}
	}
	e.add(old.Title, "")
	saved := archivedForget{At: old.At, Excluded: e}
	data, err := json.Marshal(saved)
	if err == nil {
		saved.Sum = digest(string(data))
		data, err = json.Marshal(saved)
	}
	if err != nil {
		return err
	}
	return b.Store.Put(Record{Kind: archiveKind, Key: old.ID, Bytes: data, Time: old.At})
}
