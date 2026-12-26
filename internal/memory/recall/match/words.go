package match

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// apostrophes are left out inside words, so that "don't" and "don’t" are one word.
const apostrophes = "'’‘`ʻʼ"

// words cuts a text into words in small letters.
func words(text string) []string {
	text = strings.Map(func(r rune) rune {
		if strings.ContainsRune(apostrophes, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, text)
	return strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	})
}

// telling returns the different words of a question that say what it is about.
func telling(question string) []string {
	var list []string
	seen := map[string]bool{}
	for _, w := range words(question) {
		if seen[w] || empty[w] || utf8.RuneCountInString(w) == 1 && !unicode.IsDigit([]rune(w)[0]) {
			continue
		}
		seen[w] = true
		list = append(list, w)
	}
	return list
}

// empty holds English words that are in almost every text and say nothing about it.
var empty = func() map[string]bool {
	set := map[string]bool{}
	for _, w := range words(`
		a about after all also an and any are as at be because been before but by can could did do does
		doing dont for from had has have he her here him his how i if in into is it its just let like
		make me more my need no not now of on or our please she should so some such than that the their
		them then there these they this those to too up us use very want was we were what when where
		which while who why will with would you your
		always each every get gets go goes never off only out over per through via
	`) {
		set[w] = true
	}
	return set
}()
