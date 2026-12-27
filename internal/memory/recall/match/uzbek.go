package match

import (
	"strings"
	"unicode"
)

var latin = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "yo", 'ж': "j", 'з': "z",
	'и': "i", 'й': "y", 'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r",
	'с': "s", 'т': "t", 'у': "u", 'ф': "f", 'х': "x", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'ъ': "'",
	'ь': "", 'э': "e", 'ю': "yu", 'я': "ya", 'ў': "o'", 'қ': "q", 'ғ': "g'", 'ҳ': "h",
}

// spelling gives both scripts a common search form without changing saved text.
func spelling(text string) string {
	var b strings.Builder
	var prev rune
	for _, r := range text {
		r = unicode.ToLower(r)
		switch {
		case strings.ContainsRune(apostrophes, r):
			b.WriteByte('\'')
		case r == 'е' && (!unicode.IsLetter(prev) || strings.ContainsRune("аеиоуўэюяёъь", prev)):
			b.WriteString("ye")
		default:
			if s, ok := latin[r]; ok {
				b.WriteString(s)
			} else {
				b.WriteRune(r)
			}
		}
		prev = r
	}
	return b.String()
}
