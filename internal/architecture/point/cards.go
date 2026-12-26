package point

import (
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
	ID, Evidence string
	score        int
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

// Find ranks matches by the number of the feature's words in the evidence. What the
// card itself says counts a little more than a name in the code.
func Find(m Map, cards map[string]*Card, query string, evidence map[string][]string) []Match {
	var out []Match
	terms := telling(query)
	for _, p := range m.Parts {
		c := cards[p.ID]
		best := Match{ID: p.ID}
		own := []string{c.Name, c.Does, path.Base(c.Address)}
		for i, line := range slices.Concat(own, evidence[p.ID]) {
			score := 0
			for _, term := range terms {
				if strings.Contains(strings.ToLower(line), term) {
					score += 2
				}
			}
			if score > 0 && i < len(own) {
				score++
			}
			if score > best.score {
				best.score, best.Evidence = score, line
			}
		}
		if best.score > 0 {
			out = append(out, best)
		}
	}
	slices.SortStableFunc(out, func(a, b Match) int { return b.score - a.score })
	return out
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
// small letters, digits and _, so that it is a name in every language.
func ChildName(feature string) string {
	var parts []string
	for _, word := range telling(feature) {
		plain := !strings.ContainsFunc(word, func(r rune) bool { return r > unicode.MaxASCII })
		if plain && (len(parts) > 0 || word[0] > '9') && len(parts) < 3 {
			parts = append(parts, word)
		}
	}
	if len(parts) == 0 {
		return "branch"
	}
	return strings.Join(parts, "_")
}
