package mask

import "regexp"

// Hidden stands where a key was.
const Hidden = "(hidden)"

var (
	// Whole forms that nothing but a key has.
	forms = regexp.MustCompile(`(?s)-----BEGIN(?: [A-Z0-9_-]+)? PRIVATE KEY-----.*?(?:-----END(?: [A-Z0-9_-]+)? PRIVATE KEY-----|\z)` +
		`|\bsk-[A-Za-z0-9_-]{16,}|\b(?:gh[pousr]|github_pat|glpat|npm)[_-][A-Za-z0-9_-]{16,}|\b(?:AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{12,}` +
		`|\bxox[a-z]-[A-Za-z0-9-]{10,}|\bAIza[A-Za-z0-9_-]{30,}|\bya29\.[A-Za-z0-9_-]{16,}|\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}(?:\.[A-Za-z0-9_-]*)?`)
	bearer = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9_.=+/-]*[0-9_.=+/][A-Za-z0-9_.=+/-]{7,}`)
	header = regexp.MustCompile(`(?i)\b((?:set-)?cookie|x-api-key)(\s*:\s*)[^\r\n"']+`)
	inURL  = regexp.MustCompile(`(\b[a-z][a-z0-9+.-]*://[^\s:/@]*:)[^\s/@]+@`)
	// What a name says to be a secret, up to the end of the word or of the quotes.
	named = regexp.MustCompile(`(?i)([a-z0-9_-]*(?:api[_-]?key|secret|token|passw(?:or)?d|private[_-]?key|access[_-]?key|credentials?)["']?\s*[=:]\s*)` +
		`("(?:[^"\\\r\n]|\\.)+"|'[^'\r\n]+'|[^\s"',;&]+)`)
	asked = regexp.MustCompile(`(?i)([?&](?:key|t|sig|signature|code)=)[^&\s"']+`)
)

// Secrets returns a text without the keys, tokens and passwords that it shows. A
// number of tokens is left alone.
func Secrets(text string) string {
	text = forms.ReplaceAllString(text, Hidden)
	text = bearer.ReplaceAllString(text, "$1 "+Hidden)
	text = header.ReplaceAllString(text, "$1$2"+Hidden)
	text = inURL.ReplaceAllString(text, "$1"+Hidden+"@")
	text = asked.ReplaceAllString(text, "$1"+Hidden)
	return named.ReplaceAllStringFunc(text, func(found string) string {
		parts := named.FindStringSubmatch(found)
		if number.MatchString(parts[2]) || parts[2] == Hidden {
			return found
		}
		return parts[1] + Hidden
	})
}

var number = regexp.MustCompile(`^[0-9][0-9.,]{0,11}$`)
