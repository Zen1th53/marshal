package language

import (
	"regexp"
	"strings"
	"unicode"
)

// Language is the language of an order. The zero value is that of an order
// without words.
type Language struct {
	preference string
	Name       string // empty when it is not sure
	First      string // the first sentence of the order
}

// Of finds the language of the user's own words. A wrong name is worse than none,
// so it gives one only when the words leave no doubt.
func Of(words string) Language {
	return Language{Name: name(words), First: first(words)}
}

// WithPreference applies a kept reply preference to this message only.
func (l Language) WithPreference(wish string) Language {
	l.preference = strings.TrimSpace(wish)
	return l
}

// Ask is what an engine is told of the language near the start of a message.
func (l Language) Ask() string {
	rest := " Everything the user reads from you is in that language, also when other text here is in another one. What you write into the project follows the project and the order."
	switch {
	case l.preference != "":
		return "Follow the user's kept reply language preference even when the order uses another language. " + l.preference + rest
	case l.Name != "":
		return "Write to the user in " + l.Name + ", the language of the user's order." + rest
	case l.First != "":
		return "Write to the user in the same language as the order below. The user's order begins: “" + l.First + "”" + rest
	}
	return "Write to the user in the language of the user's order." + rest
}

// Remind is what an engine is told of it at the very end of a message.
func (l Language) Remind() string {
	if l.preference != "" {
		return "(Follow the user's kept reply language preference. " + l.preference + ")"
	}
	switch {
	case l.Name != "":
		return "(Write to the user in " + l.Name + ".)"
	case l.First != "":
		return "(Write to the user in the same language as these words of the user: “" + l.First + "”)"
	}
	return "(Write to the user in the language of the user's order.)"
}

// mostFirst is how much of a first sentence is repeated, in letters.
const mostFirst = 200

var sentenceEnd = regexp.MustCompile(`[.!?…]+(?:\s|$)|[。！？]|\n`)

func first(words string) string {
	words = strings.TrimSpace(words)
	if at := sentenceEnd.FindStringIndex(words); at != nil {
		words = words[:at[1]]
	}
	r := []rune(strings.Join(strings.Fields(words), " "))
	if len(r) > mostFirst {
		return string(r[:mostFirst-1]) + "…"
	}
	return string(r)
}

var (
	// quoted is what may be somebody else's text: code and words in quotes.
	quoted = regexp.MustCompile("(?s)```.*?(?:```|$)|`[^`\n]*`|“[^”]*”|«[^»]*»|„[^“”]*[“”]|\"[^\"\n]*\"")
	// place is a path, an address, a call or another name out of a program.
	place = regexp.MustCompile(`\S*[\p{L}\p{N}_)\]][./\\_(\[=:@#][\p{L}\p{N}_./\\)\]]\S*|\S*[/\\_{}\[\]<>=@#]\S*`)
	word  = regexp.MustCompile(`\p{L}[\p{L}\p{M}]*(?:['’ʻʼ‘]\p{L}+)*`)
)

func name(words string) string {
	words = place.ReplaceAllString(quoted.ReplaceAllString(words, " "), " ")
	if n := byScript(words); n != "" {
		return n
	}
	if isEnglish(words) {
		return "English"
	}
	return ""
}

// scripts that only one widely used language is written in.
var scripts = []struct {
	table *unicode.RangeTable
	name  string
}{
	{unicode.Hangul, "Korean"}, {unicode.Greek, "Greek"}, {unicode.Thai, "Thai"},
	{unicode.Georgian, "Georgian"}, {unicode.Armenian, "Armenian"}, {unicode.Hebrew, "Hebrew"},
}

// byScript names the language when its letters are enough for that. Latin letters
// may be there as the names of things, but no English around them: then the other
// script may be only what the order is about.
func byScript(words string) string {
	letters, latin, cyrillic, kana, han := 0, 0, 0, 0, 0
	other := make([]int, len(scripts))
	for _, r := range words {
		if !unicode.IsLetter(r) {
			continue
		}
		letters++
		switch {
		case unicode.Is(unicode.Latin, r):
			latin++
		case unicode.Is(unicode.Cyrillic, r):
			cyrillic++
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			kana++
		case unicode.Is(unicode.Han, r):
			han++
		}
		for i, s := range scripts {
			if unicode.Is(s.table, r) {
				other[i]++
			}
		}
	}
	if latin*2 > letters || strictly(words) > 0 {
		return ""
	}
	rest := letters - latin
	switch {
	case rest == 0:
		return ""
	case cyrillic == rest && isRussian(words):
		return "Russian"
	case kana*4 >= rest && kana+han == rest:
		return "Japanese"
	case han == rest && han >= 4:
		return "Chinese"
	}
	for i, s := range scripts {
		if other[i] == rest {
			return s.name
		}
	}
	return ""
}

// isRussian wants a letter that Ukrainian and Bulgarian do not have, a small word
// that Belarusian writes in another way, and no letter from outside its alphabet.
func isRussian(words string) bool {
	small := false
	for _, w := range word.FindAllString(strings.ToLower(words), -1) {
		for _, r := range w {
			if unicode.Is(unicode.Cyrillic, r) && (r < 'а' || r > 'я') && r != 'ё' {
				return false
			}
		}
		small = small || russian[w]
	}
	return small && strings.ContainsAny(strings.ToLower(words), "ыэ")
}

var (
	russian = set("и что чтобы это если или как при из")
	// english has no word that another widely used language in Latin letters has too.
	english = set("the and with that this these those should from which when does must every its it you your into before after only then there where what would could they them their without between")
	// weak are words that show English only beside the others.
	weak = set("a to of by")
	// foreign are frequent words of other languages in plain Latin letters.
	foreign = set("va bilan uchun kerak bu ham yoki emas lekin qil qiling shu und oder der das nicht ein eine mit et les des une dans pour el los una para con del il che di per het een van niet ve bir ile nie jest na och att")
	// short are the ends that English words have after an apostrophe.
	short = set("t s re ve ll d m")
)

func set(words string) map[string]bool {
	all := map[string]bool{}
	for _, w := range strings.Fields(words) {
		all[w] = true
	}
	return all
}

func strictly(words string) int {
	seen := map[string]bool{}
	for _, w := range word.FindAllString(strings.ToLower(words), -1) {
		if english[w] {
			seen[w] = true
		}
	}
	return len(seen)
}

// isEnglish wants two different words that only English has, one word of English in
// every sentence, so that a pasted text does not speak for the user, and nothing
// that points to another language.
func isEnglish(words string) bool {
	if strictly(words) < 2 {
		return false
	}
	for _, sentence := range sentenceEnd.Split(words, -1) {
		all, some := word.FindAllString(strings.ToLower(sentence), -1), false
		for _, w := range all {
			for _, r := range w {
				if r > unicode.MaxASCII && r != '’' {
					return false
				}
			}
			if _, end, is := strings.Cut(strings.ReplaceAll(w, "’", "'"), "'"); is && !short[end] || foreign[w] {
				return false
			}
			some = some || english[w] || weak[w]
		}
		if len(all) >= 3 && !some {
			return false
		}
	}
	return true
}
