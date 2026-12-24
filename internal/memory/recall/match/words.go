package match

import (
	"strings"
	"unicode"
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
		if seen[w] || empty[w] || len(w) == 1 && (w[0] < '0' || w[0] > '9') {
			continue
		}
		seen[w] = true
		list = append(list, w)
	}
	return list
}

// empty holds words that are in almost every text and say nothing about it.
var empty = func() map[string]bool {
	set := map[string]bool{}
	for _, w := range words(`
		a about after all also an and any are as at be because been before but by can could did do does
		doing dont for from had has have he her here him his how i if in into is it its just let like
		make me more my need no not now of on or our please she should so some such than that the their
		them then there these they this those to too up us use very want was we were what when where
		which while who why will with would you your

		а без бы был была были было быть в вам вас ваш весь во вот все всё вы где да для до его ее её
		если есть еще ещё же за и из или им их к как какой когда кто ли мне мы на надо нам нас наш не
		нет но ну о об он она они от по под при с со так также такой там то только том тут ты у уже
		чем что чтобы эта эти это этот я

		agar ammo bilan biz bor boʻlsa bu ham hamma har kerak kim lekin man men mumkin nima oʻsha
		qanday qachon qayerda qaysi sen shu siz ular uchun va yoki yoʻq
	`) {
		set[w] = true
	}
	return set
}()
