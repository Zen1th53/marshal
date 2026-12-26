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

func (m Map) Cards(read func(string) ([]byte, error)) map[string]*Card {
	return cards.Read(m.Parts, read)
}

// Match is evidence for choosing a card.
type Match struct {
	ID, Evidence string
	score        int
}

func words(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// Exact prefers an identity or path to a word match.
func Exact(m Map, cards map[string]*Card, query string) []Match {
	if cards[query] != nil {
		return []Match{{ID: query, Evidence: "selected part"}}
	}
	file := path.Clean(query)
	for _, p := range m.Parts {
		c := cards[p.ID]
		if slices.Contains(p.Files, file) || c.Address == file || c.File != "" && path.Dir(c.File) == file {
			return []Match{{ID: p.ID, Evidence: file}}
		}
	}
	return nil
}

// Find ranks matches by the number of feature words in the evidence.
func Find(m Map, cards map[string]*Card, query string, evidence map[string][]string) []Match {
	var out []Match
	terms := words(query)
	terms = slices.DeleteFunc(terms, func(term string) bool {
		return slices.Contains([]string{"a", "an", "the", "to", "in", "for", "add", "new", "with", "of", "and"}, term)
	})
	for _, p := range m.Parts {
		c := cards[p.ID]
		best := Match{ID: p.ID}
		for _, line := range append([]string{c.Name, c.Does, path.Base(c.Address)}, evidence[p.ID]...) {
			score := 0
			for _, term := range terms {
				if strings.Contains(strings.ToLower(line), term) {
					score++
				}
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

// Tied counts the best matches that need a choice.
func Tied(found []Match) int {
	for i, x := range found {
		if x.score != found[0].score {
			return i
		}
	}
	return len(found)
}

// ChildName turns a feature into one folder name.
func ChildName(feature string) string {
	name := strings.Join(words(feature), "-")
	if name == "" {
		return "feature"
	}
	return name
}
