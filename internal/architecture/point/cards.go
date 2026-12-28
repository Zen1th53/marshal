package point

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/Zen1th53/marshal/internal/architecture/point/cards"
)

type Part = cards.Part
type Card = cards.Card

// Cards gives every part its place in the tree that begins in the folder root.
func (m Map) Cards(root string, read func(string) ([]byte, error)) map[string]*Card {
	return cards.Read(m.Parts, root, read)
}

// Match is evidence for choosing a card.
type Match struct {
	ID, Evidence, Why string
	score, tier       int
	Said              bool // found only by what the code of the part says
	Words             int  // matching words, before bonuses for the kind of evidence
}

func words(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// Exact finds a part by its id, its address, its folder or one of its files.
func Exact(m Map, cards map[string]*Card, query string) []Match {
	if cards[query] != nil {
		return []Match{{ID: query, Evidence: "selected part"}}
	}
	file := path.Clean(query)
	for _, p := range m.Parts {
		c := cards[p.ID]
		if slices.Contains(p.Files, file) || c.Address == file || c.File != "" && c.Folder == file {
			return []Match{{ID: p.ID, Evidence: file}}
		}
	}
	return nil
}

// filler are the words of a request that name nothing.
var filler = []string{"a", "an", "the", "to", "in", "on", "for", "from", "by", "with", "of", "and", "add", "new", "make", "build", "create", "feature", "please"}

func telling(text string) []string {
	return slices.DeleteFunc(words(text), func(word string) bool { return slices.Contains(filler, word) })
}

// small are words that say how a sentence is built, not what it is about.
var small = []string{"or", "if", "when", "while", "than", "then", "more", "less", "one", "it", "its", "is", "are", "be", "that", "this", "these", "which", "who", "where", "as", "at", "so", "not", "no", "but", "must", "can", "will", "should", "may", "each", "every", "any", "all", "some", "after", "before"}

// about are the words by which a place is found. A request of small words alone keeps them.
func about(query string) []string {
	all := telling(query)
	if out := slices.DeleteFunc(slices.Clone(all), func(word string) bool { return slices.Contains(small, word) }); len(out) > 0 {
		return out
	}
	return all
}

// Signal keeps the name to match separate from the location shown to the reader.
type Signal struct {
	Name, Evidence, Why string
}

// Find gives the parts that the user names, by their ids, priority over a named file and that
// over a language, then favors code over descriptions.
func Find(m Map, cards map[string]*Card, query string, evidence map[string][]Signal, languages map[string]string, named []string) []Match {
	var out []Match
	terms := about(query)
	var requested []string
	for _, language := range languages {
		if slices.Contains(terms, language) {
			requested = append(requested, language)
		}
	}
	terms = slices.DeleteFunc(terms, func(term string) bool { return slices.Contains(requested, term) })
	var languageOnly []Match
	paths := strings.FieldsFunc(query, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("./_-", r)
	})
	for i, file := range paths {
		paths[i] = strings.TrimSuffix(strings.TrimPrefix(file, "./"), ".")
	}

	for _, p := range m.Parts {
		c := cards[p.ID]
		best := Match{ID: p.ID}
		// Each tier outweighs every word in the tier below it.
		unit := len(terms) + 1
		consider := func(line, detail, why string, tier int) {
			tokens := words(line)
			score := 0
			for _, term := range terms {
				if slices.Contains(tokens, term) {
					score++
				}
			}
			if score > 0 && tier*unit+score > best.score {
				best.Words, best.tier = score, tier
				best.score, best.Evidence, best.Why = tier*unit+score, detail, why
			}
		}
		for _, line := range []string{c.Name, c.Does} {
			consider(line, line, "The map associates "+c.Name+" with this request.", 0)
		}
		if c.Address != "" {
			consider(path.Base(c.Address), c.Address, "The folder name "+c.Folder+" matches the request.", 0)
		}
		for _, signal := range evidence[p.ID] {
			consider(signal.Name, signal.Evidence, signal.Why, 2)
		}
		for _, file := range p.Files {
			stem := strings.TrimSuffix(path.Base(file), path.Ext(file))
			tier := 1
			if slices.Contains(terms, strings.ToLower(stem)) {
				tier = 2
			}
			consider(stem, file, "The name of "+file+" matches the request.", tier)
		}
		priority := 0
		if slices.Contains(named, p.ID) {
			priority = 4
			best.Evidence, best.Why = c.Folder, "You named "+c.Folder+"."
		}
		for _, file := range p.Files {
			rank := 0
			switch {
			case slices.Contains(paths, file):
				rank = 3
			case slices.Contains(paths, path.Base(file)):
				rank = 2
			case slices.Contains(requested, languages[path.Ext(file)]):
				rank = 1
			}
			if rank > priority {
				priority = rank
				best.Evidence = file
				best.Why = "This part contains " + file + "."
				if rank == 1 {
					best.Why = file + " uses the requested language."
				}
			}
		}
		if priority == 1 && best.score == 0 {
			languageOnly = append(languageOnly, best)
			continue
		}
		if priority > 0 {
			best.tier = 3
		}
		best.score += priority * 3 * unit
		if best.score > 0 {
			out = append(out, best)
		}
	}
	if len(out) == 0 {
		return languageOnly
	}
	slices.SortStableFunc(out, func(a, b Match) int { return b.score - a.score })
	return out
}

// Said counts the words of a request that the code of each part has.
type Said struct {
	terms []string
	found map[string]map[string]bool // the words by part
}

// NewSaid begins a count for a request.
func NewSaid(query string) *Said {
	terms := slices.DeleteFunc(about(query), func(word string) bool { return !strings.ContainsFunc(word, unicode.IsLetter) })
	return &Said{terms: terms, found: map[string]map[string]bool{}}
}

// Read adds a file of a part.
func (s *Said) Read(part, text string) {
	for _, word := range words(text) {
		if slices.Contains(s.terms, word) {
			if s.found[part] == nil {
				s.found[part] = map[string]bool{}
			}
			s.found[part][word] = true
		}
	}
}

// enough is how many words of a request the code of a part has to have to be a place for it.
const enough = 2

// Add gives the matches together with the parts whose code has more of the words than their
// descriptions, and puts them in order. The code then weighs as much as a description.
func (s *Said) Add(found []Match, cards map[string]*Card) []Match {
	for _, id := range slices.Sorted(maps.Keys(s.found)) {
		n := len(s.found[id])
		if n < enough || cards[id] == nil {
			continue
		}
		i := slices.IndexFunc(found, func(x Match) bool { return x.ID == id })
		if i < 0 {
			i, found = len(found), append(found, Match{ID: id})
		}
		if x := &found[i]; x.tier == 0 && n > x.score {
			said := strings.Join(slices.Sorted(maps.Keys(s.found[id])), ", ")
			x.score, x.Words, x.Said = n, n, true
			x.Evidence, x.Why = "its code says "+said, "The code of "+cards[id].Name+" says "+said+"."
		}
	}
	s.Order(found)
	return found
}

// Described reports whether nothing better than descriptions speaks for the best match.
func Described(found []Match) bool { return len(found) == 0 || found[0].tier == 0 }

// Order sorts matches that fit equally well by these words. No match passes a better one.
func (s *Said) Order(found []Match) {
	slices.SortStableFunc(found, func(a, b Match) int {
		return cmp.Or(b.score-a.score, len(s.found[b.ID])-len(s.found[a.ID]))
	})
}

// Tied counts the best matches, of which one has to be chosen when there are several.
func Tied(found []Match) int {
	for i, x := range found {
		if x.score != found[0].score {
			return i
		}
	}
	return len(found)
}

// ChildName makes a folder name of the first words that say something. It has only
// small letters, digits and _, so that it is a name in every language. What stands before a
// colon is the name of the thing. The father, the language and that it is a branch are known
// without it.
func ChildName(feature, father string, languages map[string]string) string {
	if cut, off := strings.CutSuffix(strings.TrimSpace(feature), "…"); off {
		feature = cut[:strings.LastIndexFunc(cut, unicode.IsSpace)+1] // its last word may be half of one
	}
	heading, _, titled := strings.Cut(feature, ": ")
	known := slices.Concat([]string{strings.ToLower(father), "called", "named"}, folders, near)
	for _, language := range languages {
		known = append(known, language)
	}
	if titled && len(strings.Fields(heading)) <= longest {
		if name := childName(heading, known); name != "" {
			return name
		}
	}
	return cmp.Or(childName(feature, known), childName(feature, nil), "branch")
}

// longest is how many words can stand before a colon as the name of something.
const longest = 8

func childName(text string, known []string) string {
	var parts []string
	for _, word := range telling(text) {
		if slices.Contains(known, word) {
			continue
		}
		plain := !strings.ContainsFunc(word, func(r rune) bool { return r > unicode.MaxASCII })
		if plain && (len(parts) > 0 || word[0] > '9') && len(parts) < 3 {
			parts = append(parts, word)
		}
	}
	return strings.Join(parts, "_")
}
