package match

import (
	"math"
	"sort"
	"strings"
	"unicode/utf8"
)

// Text is one text that can be found.
type Text struct{ Title, Body string }

const (
	titleWeight = 3.0  // a word in the title counts as this many in the body
	partWeight  = 0.6  // "deploy" for "deploys"
	fewWords    = 3    // up to this many telling words, one found word is enough
	weakest     = 0.25 // of the best score; what is below it is left out
)

// Order returns the places in texts of those that fit the question, the best
// first and equal ones in the order given. It is BM25, with a title that counts more.
func Order(texts []Text, question string) []int {
	asked := telling(question)
	if len(asked) == 0 || len(texts) == 0 {
		return nil
	}

	titles, bodies := make([][]string, len(texts)), make([][]string, len(texts))
	average := 0.0
	for i, t := range texts {
		titles[i], bodies[i] = words(t.Title), words(t.Body)
		average += float64(len(titles[i])+len(bodies[i])) / float64(len(texts))
	}

	scores := make([]float64, len(texts))
	found := make([]int, len(texts))
	inTitle := make([]bool, len(texts))
	counts := make([]float64, len(texts))
	for _, word := range asked {
		have := 0.0
		for i := range texts {
			title := count(titles[i], word)
			counts[i] = titleWeight*title + count(bodies[i], word)
			if counts[i] > 0 {
				have++
				found[i]++
				inTitle[i] = inTitle[i] || title > 0
			}
		}
		rare := math.Log(1 + (float64(len(texts))-have+0.5)/(have+0.5))
		for i, n := range counts {
			if n > 0 {
				long := float64(len(titles[i])+len(bodies[i])) / average
				scores[i] += rare * n * 2.2 / (n + 1.2*(0.25+0.75*long))
			}
		}
	}

	best := 0.0
	for _, s := range scores {
		best = max(best, s)
	}
	var order []int
	for i, s := range scores {
		// One common word of a long question that is only in the body is chance.
		enough := inTitle[i] || found[i] >= 2 || len(asked) <= fewWords
		if s > 0 && enough && s >= weakest*best {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(a, b int) bool { return scores[order[a]] > scores[order[b]] })
	return order
}

// count says how often a word is in a list; a longer or shorter form counts less.
func count(list []string, word string) float64 {
	n := 0.0
	for _, w := range list {
		if w == word {
			n++
		} else if sameStart(w, word) {
			n += partWeight
		}
	}
	return n
}

// sameStart reports whether one word is the other with an ending. The shorter one
// has at least four letters and is at least half of the longer.
func sameStart(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	short := utf8.RuneCountInString(a)
	return short >= 4 && strings.HasPrefix(b, a) && 2*short >= utf8.RuneCountInString(b)
}

// Contains returns the places of the texts that have every word of the search in
// them, also as a part of a longer word. An empty search finds all.
func Contains(texts []Text, search string) []int {
	parts := strings.Fields(strings.ToLower(search))
	folded := make([]string, len(parts))
	for i, p := range parts {
		folded[i] = spelling(p)
	}
	var places []int
next:
	for i, t := range texts {
		whole := strings.ToLower(t.Title + "\n" + t.Body)
		var other string
		for j, p := range parts {
			if strings.Contains(whole, p) {
				continue
			}
			if other == "" {
				other = spelling(whole)
			}
			if folded[j] == "" || !strings.Contains(other, folded[j]) {
				continue next
			}
		}
		places = append(places, i)
	}
	return places
}
