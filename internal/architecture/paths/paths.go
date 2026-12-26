package paths

import (
	"cmp"
	"path"
	"slices"
	"strings"
)

// Fitting returns the paths that have every word of text in them, whatever the
// case. The last word counts most: first come files of that name, then names that
// begin with it, names that have it, and paths that have it in a folder. Among
// equals the shorter path comes first. An empty text fits every path.
func Fitting(all []string, text string) []string {
	words := strings.Fields(strings.ToLower(strings.TrimPrefix(strings.TrimSpace(text), "./")))
	last := ""
	if len(words) > 0 {
		last = words[len(words)-1]
	}
	type fit struct {
		path string
		rank int
	}
	var found []fit
next:
	for _, p := range all {
		lower := strings.ToLower(p)
		for _, w := range words {
			if !strings.Contains(lower, w) {
				continue next
			}
		}
		found = append(found, fit{p, rank(lower, last)})
	}
	slices.SortFunc(found, func(a, b fit) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(len(a.path), len(b.path)), strings.Compare(a.path, b.path))
	})
	out := make([]string, len(found))
	for i, f := range found {
		out[i] = f.path
	}
	return out
}

func rank(p, word string) int {
	name := path.Base(p)
	switch {
	case name == word, strings.TrimSuffix(name, path.Ext(name)) == word:
		return 0
	case strings.HasPrefix(name, word):
		return 1
	case strings.Contains(name, word):
		return 2
	case strings.HasPrefix(p, word):
		return 3
	}
	return 4
}
