package redaction

import (
	"math"
	"regexp"
	"strings"
	"unicode"

	"github.com/Zen1th53/marshal/internal/auth"
)

const secretAssignmentNames = `api[_-]?key|secret|token|db_password|password|passwd|access[_-]?token|refresh[_-]?token|client[_-]?secret|authorization|auth[_-]?token|private[_-]?key|aws_secret_access_key|aws_access_key_id|oauth_token|github_token|openai_api_key|secret_key|secret_access_key|api_token|credential|credentials|app_secret|master_key|private_token|deploy_token`

// Prefer a complete quoted value. Keep the unquoted form for logs that cut off
// a value or leave off its closing quote.
// A quoted value inside JSON has escaped quotes.
const secretAssignmentValue = `(\\+"(?:[^"\\\r\n]|\\[^"\r\n])+\\+"|"(?:[^"\\\r\n]|\\[^\r\n])+"|'[^'\r\n]+'|["']?[^"'\s]+)`

// Terminal borders can also arrive JSON-escaped in memory metadata.
const boardBorder = `(?:[ \t│┃║|]|\\t|(?:\x1b|\\u001[bB])\[[0-9;]*m)*`

// The words of a curl command line before its user option. Outside quotes a
// command ends at ; | & or a line end without a backslash. A word that is
// neither an option nor an option's value has to look like an address, so that
// a sentence about curl is not taken for a command. The second word of Marker
// is allowed too, so that a later user option of the same command is found.
const (
	shellGap    = `(?:[ \t]|\\\r?\n)+`
	shellQuoted = `(?:\\"[^"\r\n]*?\\"|"(?:[^"\\]|\\[\s\S])*"|'[^']*')`
	shellUnit   = `(?:` + shellQuoted + `|[^\s;|&"'\\]|\\[^\r\n])`
	curlOption  = `-` + shellUnit + `*(?:` + shellGap + `(?:` + shellQuoted + `|[^\s;|&"'\\-]|\\[^\r\n])` + shellUnit + `*)?`
	curlAddress = `(?:localhost|secret\]|(?:[^\s;|&"'\\./:$-][^\s;|&"'\\./:$]*)?(?:` + shellQuoted + `|[./:$])` + shellUnit + `*)`
	curlBefore  = `\bcurl(?:` + shellGap + `(?:` + curlOption + `|` + curlAddress + `))*?` + shellGap
	// Flags without a value can stand before u in one word, as in -sSu.
	curlUser     = `(?:-[#0-9BGIJLMNORSZafgijklnpqsv]*u(?:` + shellGap + `)?|--user(?:` + shellGap + `|=))`
	curlUserPair = `(?:\\"[^"\r\n]*:[^"\r\n]*?\\"|"(?:[^"\\\r\n]|\\.)*:(?:[^"\\\r\n]|\\.)*"|'[^'\r\n]*:[^'\r\n]*'|[^\s:'";|&]*:(?:` + shellQuoted + `|[^\s;|&])[^\s;|&]*)`
)

var (
	// Match curl's user option, not unrelated uses of -u. Keep the command
	// and its options, and remove the entire pair, including quoted spaces.
	curlUserPattern = regexp.MustCompile(`(` + curlBefore + curlUser + `)` + curlUserPair)

	// Redact before wrapping or truncating. Also handle pasted terminal
	// output with hard line breaks and incomplete loopback credentials.
	boardLinkPattern   = regexp.MustCompile(`(?:(https?://(?:127\.0\.0\.1|localhost):[0-9]+/)\?t=[A-Za-z0-9_-]{1,43}|\?t=[A-Za-z0-9_-]{43})(?:#architecture/r=[A-Za-z0-9_-]+)?`)
	boardWrap          = regexp.MustCompile(boardBorder + `(?:\r?\n|(?:\\r)?\\n)` + boardBorder)
	bearerPattern      = regexp.MustCompile(`(?i)\bBearer\s+[a-zA-Z0-9_\-\.=]{10,}`)
	skPattern          = regexp.MustCompile(`(?i)\bsk-(?:proj-|ant-)?[a-zA-Z0-9_-]{16,}\b`)
	githubTokenPattern = regexp.MustCompile(`(?i)\b(?:gh[pousr]|github_pat)_[0-9a-zA-Z_]{16,255}\b`)
	awsKeyPattern      = regexp.MustCompile(`(?i)\b(?:AKIA|ABIA|ACCA|ASIA|AKIA0)[0-9A-Z]{15,}\b`)
	slackTokenPattern  = regexp.MustCompile(`(?i)\bxox[baprs]-[0-9a-zA-Z-]{10,}\b`)
	privateKeyPattern  = regexp.MustCompile(`(?i)-----BEGIN(?: [A-Z0-9_-]+)? PRIVATE KEY-----`)
	// A private-key block is the BEGIN line plus the key text after it; see
	// redactPrivateKeyBlocks.
	privateKeyEndPattern  = regexp.MustCompile(`(?i)-----END(?: [A-Z0-9_-]+)? PRIVATE KEY-----`)
	privateKeyTailPattern = regexp.MustCompile(`\A(?:(?:\s|\\[nr])*[A-Za-z0-9+/=]{16,})*`)
	passwordPattern       = regexp.MustCompile(`(?i)(?:^|[^a-zA-Z0-9_-])(?:password|passwd)\s*[:=]\s*` + secretAssignmentValue)
	netrcPattern          = regexp.MustCompile(`(?i)\b(?:machine\s+\S+|default)[\s\S]{0,100}?\bpassword\s+\S+`)
	credentialFilePattern = regexp.MustCompile(`(?i)(\[(?:default|[a-zA-Z0-9_.-]+)\][\s\S]{0,200}?(?:aws_access_key_id|aws_secret_access_key)\s*=|\baws_secret_access_key\s*=\s*\S+|\boauth_token:\s*["']?[a-zA-Z0-9_]{16,}|\bhttps?:\/\/[^:\s]+:[^@\s]+@)`)
	googleApiKeyPattern   = regexp.MustCompile(`(?i)\bAIza[0-9A-Za-z\-_]{35}\b`)
	dbConnStringPattern   = regexp.MustCompile(`(?i)(?:postgres|postgresql|mysql|mongodb|redis|amqp|couchdb):\/\/[^:/@\s]+:[^/@\s]+@`)
	jwtPattern            = regexp.MustCompile(`\beyJ[0-9A-Za-z_-]{8,}\.[0-9A-Za-z_-]{8,}\.[0-9A-Za-z_-]{8,}\b`)
	authorizationPattern  = regexp.MustCompile(`(?i)\bauthorization\s*:\s*(?:bearer|basic)\s+[^\s,;]{8,}`)
	sessionCookiePattern  = regexp.MustCompile(`(?i)\b(?:cookie|set-cookie)\s*:\s*[^\r\n]{8,}`)
	oauthTokenPattern     = regexp.MustCompile(`(?i)\bya29\.[0-9A-Za-z_-]{16,}\b`)
	// Sensitivity follows the key, not the length of the value. Requiring eight
	// or more characters let short secrets through in cleartext -- an audit
	// observed "password=hunter2" reaching the store unredacted. One character
	// is enough to match, while an empty value is left alone so ordinary prose
	// such as "token: " is not mangled.
	keyPattern = regexp.MustCompile(`(?i)(?:^|[^a-zA-Z0-9_-])(` + secretAssignmentNames + `)\s*[:=]\s*` + secretAssignmentValue)
	// DB_PASSWORD is also a quoted name in JSON, and the end of a longer name.
	dbPasswordPattern = regexp.MustCompile(`(?i)([a-z0-9_]*db_password)\\*["']?\s*[:=]\s*` + secretAssignmentValue)
	keyNamePattern    = regexp.MustCompile(`(?i)^(?:` + secretAssignmentNames + `)$`)
	genericKeyPattern = regexp.MustCompile(`(?i)\b((?:[a-zA-Z0-9]+[_-])*(?:secret|token|key|credential|passwd|password|auth)(?:[_-][a-zA-Z0-9]+)*)\s*[:=]\s*["']?([a-zA-Z0-9_\-\.\/+=]{16,})["']?`)
)

// DetectSecret checks if input contains any credential or secret pattern.
// It returns a safe, descriptive string naming the kind of secret detected,
// or empty string if no secret was detected. It never echoes the secret value.
func DetectSecret(input string) string {
	return detectSecret(input, true)
}

// DetectCredentialShape checks typed identifiers for credential formats without
// interpreting identifier components as free-text assignments.
func DetectCredentialShape(input string) string {
	return detectSecret(input, false)
}

func detectSecret(input string, assignments bool) string {
	if strings.TrimSpace(input) == "" {
		return ""
	}

	if RedactBoardLinks(input) != input {
		return "Web Board link credential"
	}
	if privateKeyPattern.MatchString(input) {
		return "private key pattern"
	}
	if githubTokenPattern.MatchString(input) {
		return "github token pattern"
	}
	if awsKeyPattern.MatchString(input) {
		return "aws access key pattern"
	}
	if slackTokenPattern.MatchString(input) {
		return "slack token pattern"
	}
	if skPattern.MatchString(input) {
		return "openai api key pattern"
	}
	if googleApiKeyPattern.MatchString(input) {
		return "google api key pattern"
	}
	if dbConnStringPattern.MatchString(input) {
		return "database connection uri credential"
	}
	if jwtPattern.MatchString(input) {
		return "jwt credential pattern"
	}
	if matches := authorizationPattern.FindAllString(input, -1); len(matches) > 0 {
		for _, m := range matches {
			parts := strings.Fields(m)
			if len(parts) >= 3 {
				val := strings.ToLower(strings.TrimRight(parts[len(parts)-1], ",;"))
				switch val {
				case "authorization", "authentication", "token", "header", "headers", "parser", "scheme", "format", "credential", "credentials", "request", "requests":
					continue
				}
			}
			return "authorization header credential"
		}
	}
	if matches := bearerPattern.FindAllString(input, -1); len(matches) > 0 {
		for _, m := range matches {
			if isBearerToken(m) {
				return "bearer token pattern"
			}
		}
	}
	if sessionCookiePattern.MatchString(input) {
		return "session cookie credential"
	}
	if oauthTokenPattern.MatchString(input) {
		return "oauth token pattern"
	}
	if netrcPattern.MatchString(input) {
		return ".netrc credential pattern"
	}
	if credentialFilePattern.MatchString(input) {
		return "credential file content"
	}
	if curlUserPattern.MatchString(input) {
		return "curl user credentials"
	}
	if !assignments {
		return ""
	}
	if hasSecretAssignment(passwordPattern, input) {
		return "explicit secret/password assignment"
	}
	if hasSecretAssignment(keyPattern, input) || hasSecretAssignment(dbPasswordPattern, input) {
		return "explicit secret/key assignment"
	}
	if matches := genericKeyPattern.FindAllStringSubmatch(input, -1); len(matches) > 0 {
		for _, m := range matches {
			if len(m) > 2 && !isIdentifierName(m[1]) && isHighEntropyToken(m[2]) {
				return "high-entropy token next to key-like name"
			}
		}
	}

	return ""
}

// The final capture is the value. Unquoted values stop at whitespace,
// so check the full marker in the original text, including its boundary.
func hasSecretAssignment(pattern *regexp.Regexp, input string) bool {
	if !strings.Contains(input, Marker) {
		return pattern.MatchString(input)
	}
	for _, match := range pattern.FindAllStringSubmatchIndex(input, -1) {
		start, end := match[len(match)-2], match[len(match)-1]
		value := input[start:end]
		if value == `"`+Marker+`"` || value == "'"+Marker+"'" {
			continue
		}
		rest, masked := strings.CutPrefix(input[start:], Marker)
		if !masked || (rest != "" && !strings.ContainsRune(" \t\r\n)]},;\"'", rune(rest[0]))) {
			return true
		}
	}
	return false
}

func isIdentifierName(name string) bool {
	name = strings.ToLower(name)
	for _, prefix := range []string{"wt-", "mem-", "run-", "task-", "event-", "rcpt-"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	for _, suffix := range []string{"_id", "-id", "_hash", "-hash", "_digest", "-digest"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

func isHighEntropyToken(s string) bool {
	if len(s) < 16 {
		return false
	}
	var hasLower, hasUpper, hasDigit, hasSpecial bool
	freq := make(map[rune]int)
	for _, r := range s {
		freq[r]++
		switch {
		case r >= 'a' && r <= 'z':
			hasLower = true
		case r >= 'A' && r <= 'Z':
			hasUpper = true
		case r >= '0' && r <= '9':
			hasDigit = true
		default:
			hasSpecial = true
		}
	}
	var classes int
	if hasLower {
		classes++
	}
	if hasUpper {
		classes++
	}
	if hasDigit {
		classes++
	}
	if hasSpecial {
		classes++
	}

	var entropy float64
	length := float64(len(s))
	for _, count := range freq {
		p := float64(count) / length
		entropy -= p * math.Log2(p)
	}

	if classes >= 2 && entropy >= 3.0 {
		return true
	}
	return false
}

func isBearerToken(match string) bool {
	parts := strings.Fields(match)
	if len(parts) < 2 {
		return false
	}
	token := parts[1]
	lower := strings.ToLower(token)
	switch lower {
	case "authorization", "authentication", "token", "header", "headers", "parser", "scheme", "format", "credential", "credentials", "request", "requests":
		return false
	}
	return len(token) >= 8
}

// redactCurlUsers masks every user option of a curl command, also when one
// command has several of them.
func redactCurlUsers(input string) string {
	for range 8 {
		masked := curlUserPattern.ReplaceAllString(input, "${1}"+Marker)
		if masked == input {
			break
		}
		input = masked
	}
	return input
}

// RedactContent scrubs sensitive tokens, keys, and patterns from text before rendering in TUI.
func RedactContent(input string, knownSecrets []string) string {
	input = redactCurlUsers(input)
	input = RedactBoardLinks(input)
	if len(knownSecrets) > 0 {
		b := auth.RedactSecrets([]byte(input), knownSecrets)
		input = string(b)
	}

	input = redactPrivateKeyBlocks(input, "[REDACTED PRIVATE KEY]")
	input = netrcPattern.ReplaceAllString(input, "[REDACTED NETRC]")
	input = credentialFilePattern.ReplaceAllString(input, "[REDACTED CREDENTIALS]")
	input = bearerPattern.ReplaceAllStringFunc(input, func(m string) string {
		if isBearerToken(m) {
			return "Bearer [REDACTED]"
		}
		return m
	})
	input = skPattern.ReplaceAllString(input, "sk-[REDACTED]")
	input = githubTokenPattern.ReplaceAllString(input, "[REDACTED]")
	input = awsKeyPattern.ReplaceAllString(input, "[REDACTED]")
	input = slackTokenPattern.ReplaceAllString(input, "[REDACTED]")
	input = keyPattern.ReplaceAllStringFunc(input, func(m string) string {
		parts := keyPattern.FindStringSubmatch(m)
		prefix := m[:strings.Index(strings.ToLower(m), strings.ToLower(parts[1]))]
		return prefix + parts[1] + ": [REDACTED]"
	})
	// The name's own group ends where the value was: what keyPattern masked is
	// matched here again and stays the same.
	input = dbPasswordPattern.ReplaceAllString(input, "${1}: [REDACTED]")

	return input
}

// RedactBoardLinks hides URL-safe Web Board credentials while retaining the URL.
func RedactBoardLinks(text string) string {
	if !strings.Contains(text, "?") || !strings.Contains(text, "t") {
		return text
	}
	// Match on joined terminal rows, replacing only the matched spans in
	// the original so unrelated newlines and pane borders survive.
	if strings.Contains(text, "\n") || strings.Contains(text, "\\n") {
		var joined strings.Builder
		var boundaries [][2]int
		start := 0
		for _, wrap := range boardWrap.FindAllStringIndex(text, -1) {
			joined.WriteString(text[start:wrap[0]])
			boundaries = append(boundaries, [2]int{joined.Len(), wrap[1] - joined.Len()})
			start = wrap[1]
		}
		joined.WriteString(text[start:])
		delta := 0
		original := func(i int) int {
			for len(boundaries) > 0 && boundaries[0][0] <= i {
				delta = boundaries[0][1]
				boundaries = boundaries[1:]
			}
			return i + delta
		}
		flat := joined.String()
		var out strings.Builder
		start = 0
		for _, m := range boardLinkPattern.FindAllStringSubmatchIndex(flat, -1) {
			out.WriteString(text[start:original(m[0])])
			if m[2] >= 0 {
				out.WriteString(flat[m[2]:m[3]])
			}
			out.WriteString("?t=…")
			start = original(m[1]-1) + 1
		}
		if start == 0 {
			return text
		}
		return out.String() + text[start:]
	}
	if !strings.Contains(text, "?t=") {
		return text
	}
	return boardLinkPattern.ReplaceAllString(text, "${1}?t=…")
}

// Marker replaces a secret value that was removed. It matches no detector, so
// redacted text passes a later scan.
const Marker = "[REDACTED secret]"

// RedactAll replaces every value the detectors recognize with Marker. A
// key/value assignment keeps its key and loses its value. Text a detector
// still recognizes afterwards is redacted further by the caller, line by line;
// see security.Firewall.Redact.
func RedactAll(input string) string { return redactAll(input, &wordScan{}) }

// wordScan answers whether a text can hold a match of a pattern at all, from
// words without which the pattern cannot match. That is much faster than the
// pattern and changes no result.
type wordScan struct {
	always bool // take every pattern as possible
	text   string
	lower  string
}

func (w *wordScan) any(text string, words ...string) bool {
	// These two letters match s and k in a pattern that ignores case.
	if w.always || strings.ContainsAny(text, "\u017f\u212a") {
		return true
	}
	if text != w.text || w.lower == "" {
		w.text, w.lower = text, strings.ToLower(text)
	}
	for _, word := range words {
		if strings.Contains(w.lower, word) {
			return true
		}
	}
	return false
}

// secretPatterns are the patterns that are replaced as a whole, with words of
// which each match contains at least one, in small letters.
var secretPatterns = []struct {
	pattern *regexp.Regexp
	words   []string
}{
	{netrcPattern, []string{"password"}},
	{credentialFilePattern, []string{"aws_access_key_id", "aws_secret_access_key", "auth_token:", "://"}},
	{skPattern, []string{"sk-"}},
	{githubTokenPattern, []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"}},
	{awsKeyPattern, []string{"akia", "abia", "acca", "asia"}},
	{slackTokenPattern, []string{"xox"}},
	{googleApiKeyPattern, []string{"aiza"}},
	{dbConnStringPattern, []string{"://"}},
	{jwtPattern, []string{"eyj"}},
	{sessionCookiePattern, []string{"cookie"}},
	{oauthTokenPattern, []string{"ya29."}},
}

func redactAll(input string, scan *wordScan) string {
	if scan.any(input, "curl") {
		input = redactCurlUsers(input)
	}
	input = RedactBoardLinks(input)
	input = redactPrivateKeyBlocks(input, Marker)
	for _, secret := range secretPatterns {
		p := secret.pattern
		if !scan.any(input, secret.words...) {
			continue
		}
		input = p.ReplaceAllStringFunc(input, func(m string) string {
			// netrc's "password <value>" must not take a marker as its value.
			if p == netrcPattern && strings.HasPrefix(m[strings.LastIndexAny(m, " \t\r\n")+1:], "[REDACTED") {
				return m
			}
			return Marker
		})
	}
	if scan.any(input, "authorization") {
		input = authorizationPattern.ReplaceAllStringFunc(input, func(m string) string {
			if detectSecret(m, false) == "" {
				return m
			}
			return Marker
		})
	}
	if scan.any(input, "bearer") {
		input = bearerPattern.ReplaceAllStringFunc(input, func(m string) string {
			if isBearerToken(m) {
				return Marker
			}
			return m
		})
	}
	assignment := func(p *regexp.Regexp, value int, keep func([]string) bool, words ...string) {
		if !scan.any(input, words...) {
			return
		}
		input = p.ReplaceAllStringFunc(input, func(m string) string {
			idx := p.FindStringSubmatchIndex(m)
			// A value that starts like Marker is a marker already placed: matching
			// it again would append to it on every pass.
			if len(idx) <= 2*value+1 || idx[2*value] < 0 || strings.HasPrefix(strings.TrimLeft(m[idx[2*value]:], `"'`), "[REDACTED") || (keep != nil && keep(p.FindStringSubmatch(m))) {
				return m
			}
			// Drop the separator too: "key: <Marker>" would read as a new
			// assignment of the marker itself.
			head := strings.TrimRight(m[:idx[2*value]], "\"' \t:=")
			return head + " " + Marker
		})
	}
	assignment(passwordPattern, 1, nil, "password", "passwd")
	assignment(keyPattern, 2, nil, "key", "secret", "token", "password", "passwd", "authorization", "credential")
	assignment(dbPasswordPattern, 2, nil, "db_password")
	assignment(genericKeyPattern, 2, func(m []string) bool { return len(m) < 3 || isIdentifierName(m[1]) || !isHighEntropyToken(m[2]) },
		"secret", "token", "key", "credential", "passwd", "password", "auth")
	return input
}

// isPrivateKeyText reports whether c can occur in a PEM body: base64,
// whitespace, a backslash (an escaped newline), and the header characters.
func isPrivateKeyText(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	switch c {
	case '+', '/', '=', ':', ',', '-', '\\', ' ', '\t', '\n', '\f', '\r':
		return true
	}
	return false
}

// redactPrivateKeyBlocks replaces each private-key BEGIN line together with
// its key body. The body ends at the first END line when only key text lies
// between the two, so a BEGIN line mentioned in prose never swallows the text
// up to a later END line. With no such END line (a truncated reply) only the
// runs of 16 or more base64 characters after the BEGIN line go, so ordinary
// words stay. It is a single pass: one regular expression with a lazy body
// rescans the rest of the text for every BEGIN line and is quadratic.
func redactPrivateKeyBlocks(input, replacement string) string {
	begins := privateKeyPattern.FindAllStringIndex(input, -1)
	if len(begins) == 0 {
		return input
	}
	ends := privateKeyEndPattern.FindAllStringIndex(input, -1)
	var out strings.Builder
	pos, k, run := 0, 0, -1
	for _, b := range begins {
		if b[0] < pos {
			continue
		}
		for k < len(ends) && ends[k][0] < b[1] {
			k++
		}
		if run < b[1] {
			run = b[1]
			for run < len(input) && isPrivateKeyText(input[run]) {
				run++
			}
		}
		end := b[1]
		if k < len(ends) && ends[k][0] <= run {
			end = ends[k][1]
		} else {
			end += len(privateKeyTailPattern.FindString(input[b[1]:]))
		}
		out.WriteString(input[pos:b[0]])
		out.WriteString(replacement)
		pos = end
	}
	out.WriteString(input[pos:])
	return out.String()
}

// privateKeyLine is a line that only the body of a key has.
var privateKeyLine = regexp.MustCompile(`(?m)^[ \t]*[A-Za-z0-9+/=]{40,}[ \t]*\r?$`)

// OpenPrivateKey reports whether text ends inside a private-key block, so that
// what follows can belong to it. body says that lines of a key are there and not
// only the words of its BEGIN line, which prose can have too.
func OpenPrivateKey(text string) (open, body bool) {
	begins := privateKeyPattern.FindAllStringIndex(text, -1)
	if len(begins) == 0 {
		return false, false
	}
	rest := text[begins[len(begins)-1][1]:]
	if privateKeyEndPattern.MatchString(rest) {
		return false, false
	}
	for i := range len(rest) {
		if !isPrivateKeyText(rest[i]) {
			return false, false
		}
	}
	return true, privateKeyLine.MatchString(rest)
}

// StripDiagnosticControls removes invisible formatting and terminal controls
// before matching secrets, including controls embedded inside a token.
func StripDiagnosticControls(text string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, text)
}

// Diagnostic removes secrets and personal identifiers from check and provider
// output while preserving line breaks and the paths relative to home.
func Diagnostic(text string) string { return Private(StripDiagnosticControls(text)) }
