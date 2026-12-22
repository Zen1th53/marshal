package bugreport

import (
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// ScrubCounts says what scrubbing changed, for the preview.
type ScrubCounts struct {
	KnownSecrets int `json:"known_secrets"`
	Redacted     int `json:"redacted"`
	LinesDropped int `json:"lines_dropped"`
	Anonymised   int `json:"anonymised"`
}

// droppedLine replaces a line the secret detector still flags.
const droppedLine = "[line removed: it may hold a secret]"

// Scrubber runs the passes every free-text value goes through, in order:
// exact known secrets (auth.RedactSecrets), pattern secrets
// (redaction.RedactAll), dropping any line redaction.DetectSecret still
// flags once the markers already placed are set aside, then the anonymiser.
// Scrubbing is a fixed point: scrubbing scrubbed text changes nothing.
type Scrubber struct {
	knownSecrets []string
	anon         *Anonymiser
	Counts       ScrubCounts
	// paths and names split Counts.Anonymised for Removed.
	paths, names int
}

// NewScrubber builds a scrubber that also removes the exact values of
// knownSecrets (for example credential environment values).
func NewScrubber(anon *Anonymiser, knownSecrets []string) *Scrubber {
	var secrets []string
	for _, s := range knownSecrets {
		if len(s) >= 8 {
			secrets = append(secrets, s)
		}
	}
	// Longer secrets first, so a secret that contains another is removed whole.
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	return &Scrubber{knownSecrets: secrets, anon: anon}
}

// Text scrubs one free-text value.
func (s *Scrubber) Text(text string) string {
	if text == "" {
		return text
	}
	if len(s.knownSecrets) > 0 {
		before := text
		text = string(auth.RedactSecrets([]byte(text), s.knownSecrets))
		if text != before {
			s.Counts.KnownSecrets += strings.Count(text, "[REDACTED]") - strings.Count(before, "[REDACTED]")
		}
	}
	text, headers := s.shieldAuthHeaders(text)
	before := text
	text = redaction.RedactAll(text)
	if text != before {
		s.Counts.Redacted += max(1, strings.Count(text, redaction.Marker)-strings.Count(before, redaction.Marker))
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		// A marker the passes above placed is not a secret: "API_KEY=[REDACTED]"
		// keeps its line. Anything else on the line is still judged. A
		// shielded header is judged as its placeholder: its token is gone.
		if line != droppedLine && redaction.DetectSecret(withoutMarkers(line)) != "" {
			lines[i] = droppedLine
			s.Counts.LinesDropped++
		}
	}
	text = strings.Join(lines, "\n")
	if headers != nil {
		text = headers.Replace(text)
	}
	if s.anon != nil {
		var paths, names int
		text, paths, names = s.anon.apply(text)
		s.Counts.Anonymised += paths + names
		s.paths += paths
		s.names += names
	}
	return text
}

// Removed is what Text removed so far in the three groups a person is
// shown before a problem report is sent: secrets (known values, secret
// patterns and dropped lines), paths, and names.
func (s *Scrubber) Removed() (secrets, paths, names int) {
	return s.Counts.KnownSecrets + s.Counts.Redacted + s.Counts.LinesDropped, s.paths, s.names
}

// withoutMarkers sets aside the redaction markers already in line, for the
// detector only. Each marker becomes an empty quoted value, which no
// assignment pattern takes as a value: deleting it outright made
// "API_KEY= path …" read as the key's value "path" and dropped a line whose
// secret was already gone.
func withoutMarkers(line string) string {
	return strings.ReplaceAll(strings.ReplaceAll(line, redaction.Marker, `""`), "[REDACTED]", `""`)
}

// authHeaderName starts an explicit credential header: "Authorization" or
// "Proxy-Authorization" in any case, its colon and the spacing around it.
// Group 1 is a quote just before the name ("-H 'Authorization: …'"), group 2
// a quote closing the name and group 4 a quote opening the value (JSON
// `"Authorization": "…"`); group 3 is the name, any closing quote, the colon
// and the spacing, all of which stay as written.
var authHeaderName = regexp.MustCompile("(?i)([\"'`]?)\\b((?:proxy-)?authorization([\"'`]?)[ \\t]*:[ \\t]*)([\"'`]?)")

// bareAuth is a bare "Bearer <token>" or "Basic <token>" with no header name.
// Group 1 is the scheme and its spacing, which stay; group 2 is the token, or
// a marker an earlier pass or scrub already put in its place. The token is
// on the scheme's line: a scheme at the end of a line takes nothing from the
// next.
var bareAuth = regexp.MustCompile(`(?i)\b((?:bearer|basic)[ \t]+)(\[REDACTED(?: secret)?\]|[^\s,;'"` + "`" + `]+)`)

// bareTokenMin is the shortest token a bare "Bearer <token>" (no
// "Authorization:" name) loses; an explicit Authorization header loses its
// credential whatever its length.
const bareTokenMin = 8

// shieldAuthHeaders replaces the credential of each credential header in text
// with redaction.Marker and sets the whole header aside behind a placeholder,
// so redaction.RedactAll and the line check neither swallow the header name
// and scheme ("[REDACTED secret]") nor take "Authorization: Token" for a key
// and its value. A header whose credential is already a marker is set aside
// unchanged and not counted again. The replacer puts the headers back.
func (s *Scrubber) shieldAuthHeaders(text string) (string, *strings.Replacer) {
	var pairs []string
	guard := func(header string) string {
		g := "\x00\x01" + strconv.Itoa(len(pairs)/2) + "\x01\x00"
		pairs = append(pairs, g, header)
		return g
	}
	text = s.shieldExplicitAuthHeaders(text, guard)
	text = bareAuth.ReplaceAllStringFunc(text, func(m string) string {
		sub := bareAuth.FindStringSubmatch(m)
		head, token := sub[1], sub[2]
		header := m
		if !strings.HasPrefix(token, "[REDACTED") {
			// A bare scheme word counts only when the credential detectors
			// call it one: "Bearer authentication" and "basic configuration"
			// stay prose.
			if len(token) < bareTokenMin || redaction.DetectCredentialShape(m) == "" {
				return m
			}
			header = head + redaction.Marker
			s.Counts.Redacted++
		}
		return guard(header)
	})
	if pairs == nil {
		return text, nil
	}
	return text, strings.NewReplacer(pairs...)
}

// shieldExplicitAuthHeaders handles every "Authorization:" and
// "Proxy-Authorization:" header in text, whatever its scheme and the
// credential's length. The header value runs to the quote that opened it
// ("-H 'Authorization: Token abc123' failed") or else to the end of its
// line; text on other lines is never touched. When the value has a second
// word, its first word is the scheme and stays as written, and everything
// after it (a multi-part credential too) becomes one marker; a single bare
// value becomes the marker whole. Spacing stays as written.
func (s *Scrubber) shieldExplicitAuthHeaders(text string, guard func(string) string) string {
	var out strings.Builder
	for {
		loc := authHeaderName.FindStringSubmatchIndex(text)
		if loc == nil {
			out.WriteString(text)
			return out.String()
		}
		lead := text[loc[2]:loc[3]]
		closeName := text[loc[6]:loc[7]]
		open := text[loc[8]:loc[9]]
		headEnd := loc[1]
		// The quote that ends the value: one opening it, else one opening
		// the name that the name did not close itself.
		term := open
		if term == "" && closeName == "" {
			term = lead
		}
		rest := text[headEnd:]
		end := strings.IndexAny(rest, "\r\n")
		if end < 0 {
			end = len(rest)
		}
		if term != "" {
			if q := closingQuote(rest[:end], term[0]); q >= 0 {
				end = q
			}
		}
		value := rest[:end]
		trimmed := strings.TrimRight(value, " \t")
		out.WriteString(text[:loc[4]])
		head := text[loc[4]:headEnd]
		if trimmed == "" || isMarker(trimmed) {
			// "Authorization:" with no value, or one scrubbed before: nothing
			// to remove. The header is still set aside, so the pattern pass
			// does not take the next line for its value.
			out.WriteString(guard(head + trimmed))
			out.WriteString(value[len(trimmed):])
			text = rest[end:]
			continue
		}
		scheme, cred := "", trimmed
		if i := strings.IndexAny(trimmed, " \t"); i >= 0 {
			j := i
			for j < len(trimmed) && (trimmed[j] == ' ' || trimmed[j] == '\t') {
				j++
			}
			scheme, cred = trimmed[:j], trimmed[j:]
		}
		header := head + scheme + redaction.Marker
		switch {
		case isMarker(cred):
			// Scrubbed before: unchanged and not counted again.
			header = head + trimmed
		case strings.Contains(cred, "[REDACTED"):
			// A known-secret pass already removed and counted part of it.
		default:
			s.Counts.Redacted++
		}
		out.WriteString(guard(header))
		out.WriteString(value[len(trimmed):])
		text = rest[end:]
	}
}

// closingQuote is the index of the first quote in s that a backslash does
// not escape, or -1: a JSON or shell-quoted Digest value keeps its inner
// `\"` inside the value.
func closingQuote(s string, quote byte) int {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case quote:
			return i
		}
	}
	return -1
}

// isMarker reports whether cred is nothing but a redaction marker.
func isMarker(cred string) bool {
	return cred == "[REDACTED]" || cred == redaction.Marker
}

// Lines scrubs each line of a list.
func (s *Scrubber) Lines(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, s.Text(line))
	}
	return out
}

// CredentialEnvValues returns the values of environment variables whose
// names say they hold a credential, for the known-secret pass. The values
// are used only to remove them from the report.
func CredentialEnvValues(environ []string) []string {
	var values []string
	for _, kv := range environ {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || len(value) < 8 {
			continue
		}
		upper := strings.ToUpper(name)
		for _, marker := range []string{"TOKEN", "SECRET", "PASSWORD", "PASSWD", "API_KEY", "APIKEY", "ACCESS_KEY", "PRIVATE_KEY", "CREDENTIAL", "AUTH"} {
			if strings.Contains(upper, marker) {
				values = append(values, value)
				break
			}
		}
	}
	return values
}

// Anonymiser removes what identifies the person or machine: absolute paths,
// user, host and project names, tmux session names and project hashes.
type Anonymiser struct {
	prefixes []prefix
	words    []word
	hashes   []string
	// keepFileNames and pathsOnly: see AnonymiserInput.
	keepFileNames, pathsOnly bool
}

type prefix struct{ path, replacement string }

type word struct {
	re          *regexp.Regexp
	replacement string
}

// minNameLength keeps short names ("al", "pc") from scrubbing ordinary text.
const minNameLength = 3

// marshalWords are Marshal's own identifiers. A user, host or project that
// happens to share one of these names does not erase it from every line.
var marshalWords = map[string]bool{
	"marshal": true, "tui": true, "serve": true, "daemon": true, "report": true,
	"claude": true, "codex": true, "agy": true, "opencode": true, "tmux": true,
	"user": true, "root": true, "home": true, "admin": true, "runner": true,
	"project": true, "path": true, "host": true, "localhost": true, "github": true,
	"internal": true, "cmd": true, "logs": true, "state": true, "error": true,
	"panic": true, "test": true, "main": true, "src": true, "go": true, "board": true,
	// Common container and CI account names that are also report vocabulary.
	"dev": true, "vscode": true, "node": true, "ubuntu": true, "debian": true,
	"codespace": true, "darwin": true, "linux": true, "windows": true,
	"other": true, "none": true, "unknown": true, "default": true, "governed": true,
	"missing": true, "found": true, "yes": true, "the": true, "and": true,
	// The placeholders this anonymiser writes.
	"email": true, "ip": true, "session": true, "hash": true, "redacted": true,
	"removed": true, "secret": true, "line": true,
}

// AnonymiserInput names what to remove.
type AnonymiserInput struct {
	Home         string
	UserNames    []string
	HostNames    []string
	ProjectRoots []string
	// KeepFileNames writes a path inside home as "~/…/<file name>" instead
	// of "~/<path>", for text a person wrote (a problem report), where the
	// file name is what makes the line useful.
	KeepFileNames bool
	// PathsOnly runs the path pass alone: user, host and project names,
	// e-mail and IP addresses stay, for a contact the person chose to give.
	PathsOnly bool
}

// SystemAnonymiserInput reads the home folder, user and host names of this
// machine, plus the given project roots.
func SystemAnonymiserInput(projectRoots ...string) AnonymiserInput {
	in := AnonymiserInput{ProjectRoots: projectRoots}
	in.Home, _ = os.UserHomeDir()
	if u, err := user.Current(); err == nil {
		in.UserNames = append(in.UserNames, u.Username, u.Name)
	}
	in.UserNames = append(in.UserNames, os.Getenv("USER"), os.Getenv("LOGNAME"), os.Getenv("USERNAME"))
	if in.Home != "" {
		in.UserNames = append(in.UserNames, filepath.Base(in.Home))
	}
	if host, err := os.Hostname(); err == nil {
		in.HostNames = append(in.HostNames, host)
		if short, _, ok := strings.Cut(host, "."); ok {
			in.HostNames = append(in.HostNames, short)
		}
	}
	return in
}

// NewAnonymiser compiles the replacements for in.
func NewAnonymiser(in AnonymiserInput) *Anonymiser {
	a := &Anonymiser{keepFileNames: in.KeepFileNames, pathsOnly: in.PathsOnly}
	for _, root := range in.ProjectRoots {
		if !filepath.IsAbs(root) {
			continue
		}
		clean := filepath.Clean(root)
		a.prefixes = append(a.prefixes, prefix{clean, "<project>"})
		if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != clean {
			a.prefixes = append(a.prefixes, prefix{resolved, "<project>"})
		}
		a.hashes = append(a.hashes, projectid.PathHash(clean))
		a.addWord(filepath.Base(clean), "<project>")
	}
	if filepath.IsAbs(in.Home) && filepath.Clean(in.Home) != "/" {
		a.prefixes = append(a.prefixes, prefix{filepath.Clean(in.Home), "~"})
	}
	// Longest prefix first: a project inside home becomes <project>, not ~/….
	sort.SliceStable(a.prefixes, func(i, j int) bool { return len(a.prefixes[i].path) > len(a.prefixes[j].path) })
	for _, name := range in.UserNames {
		for _, part := range strings.Fields(name) {
			a.addWord(part, "<user>")
		}
	}
	for _, name := range in.HostNames {
		a.addWord(name, "<host>")
	}
	return a
}

func (a *Anonymiser) addWord(name, replacement string) {
	name = strings.TrimSpace(name)
	if len(name) < minNameLength || marshalWords[strings.ToLower(name)] {
		return
	}
	for _, w := range a.words {
		if w.replacement == replacement && w.re.String() == wordPattern(name) {
			return
		}
	}
	a.words = append(a.words, word{regexp.MustCompile(wordPattern(name)), replacement})
}

// wordPattern matches name as a whole word or path segment, ignoring case.
func wordPattern(name string) string {
	return `(?i)(^|[^A-Za-z0-9_])` + regexp.QuoteMeta(name) + `($|[^A-Za-z0-9_])`
}

var (
	// absolutePath matches a Unix or Windows absolute path that starts a
	// token, or a home-relative path. The path pass leaves URL schemes intact.
	absolutePath = regexp.MustCompile(`(^|[\s"':=(\[{,;|` + "`" + `])((?:[A-Za-z]:\\|~?/)[^\s"'<>|;,)\]}` + "`" + `]*)`)
	sessionName  = regexp.MustCompile(`\bmarshal-[A-Za-z0-9_.-]*-[0-9a-f]{8}\b`)
	emailAddress = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	ipv4Address  = regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4][0-9]|1?[0-9]?[0-9])\.){3}(?:25[0-5]|2[0-4][0-9]|1?[0-9]?[0-9])\b`)
)

// moduleGuard shields Marshal's module path (and the repository URL built
// on it) from the name passes: a user or host named like its owner must not
// rewrite stack entries or links.
const moduleGuard = "\x00marshal-module\x00"

const modulePath = "github.com/Zen1th53/marshal"

// Apply anonymises text and returns how many replacements it made.
func (a *Anonymiser) Apply(text string) (string, int) {
	out, paths, names := a.apply(text)
	return out, paths + names
}

// apply anonymises text and counts the paths and the names (user, host,
// project, e-mail, IP, tmux session and project hash) it replaced.
func (a *Anonymiser) apply(text string) (string, int, int) {
	n, paths := 0, 0
	text = strings.ReplaceAll(text, modulePath, moduleGuard)
	text = sessionName.ReplaceAllStringFunc(text, func(string) string { n++; return "<tmux-session>" })
	text = absolutePath.ReplaceAllStringFunc(text, func(m string) string {
		sub := absolutePath.FindStringSubmatch(m)
		lead, path := sub[1], sub[2]
		if path == "~/" {
			// The regexp stops at the '<' in an existing ~/<path>.
			return m
		}
		bare := strings.TrimSuffix(path, ":")
		replaced := a.path(bare) + strings.TrimPrefix(path, bare)
		if replaced != path {
			paths++
		}
		return lead + replaced
	})
	if a.pathsOnly {
		return strings.ReplaceAll(text, moduleGuard, modulePath), paths, n
	}
	text = emailAddress.ReplaceAllStringFunc(text, func(string) string { n++; return "<email>" })
	text = ipv4Address.ReplaceAllStringFunc(text, func(m string) string {
		if m == "127.0.0.1" || m == "0.0.0.0" {
			return m
		}
		n++
		return "<ip>"
	})
	for _, hash := range a.hashes {
		re := regexp.MustCompile(`\b` + hash + `\b`)
		text = re.ReplaceAllStringFunc(text, func(string) string { n++; return "<project-hash>" })
	}
	for _, w := range a.words {
		// A word next to another match ("alice alice") needs a second pass,
		// because the separator belongs to the first match.
		for i := 0; i < 4 && w.re.MatchString(text); i++ {
			text = w.re.ReplaceAllStringFunc(text, func(m string) string {
				sub := w.re.FindStringSubmatch(m)
				n++
				return sub[1] + w.replacement + sub[2]
			})
		}
	}
	return strings.ReplaceAll(text, moduleGuard, modulePath), paths, n
}

// path rewrites one absolute path. Inside a known project it keeps the
// project-relative tail; inside home it keeps only "~"; anything else is
// "<path>". /mnt/c/Users/…, /Volumes/… and /workspaces/… are ordinary
// absolute paths here.
func (a *Anonymiser) path(p string) string {
	if p == "/" || strings.HasPrefix(p, "//") {
		return p
	}
	if strings.HasPrefix(p, "~/") {
		if a.keepFileNames {
			if strings.HasPrefix(p, homeElided) {
				// Already "~/…/<file name>": scrubbing again changes nothing.
				return p
			}
			return homeFile(p)
		}
		return "~/<path>"
	}
	normal := strings.ReplaceAll(p, `\`, "/")
	for _, pre := range a.prefixes {
		base := strings.ReplaceAll(pre.path, `\`, "/")
		if normal == base {
			return pre.replacement
		}
		if strings.HasPrefix(normal, base+"/") {
			if pre.replacement == "<project>" {
				return "<project>/" + strings.TrimPrefix(normal, base+"/")
			}
			if a.keepFileNames && pre.replacement == "~" {
				return homeFile(normal)
			}
			return pre.replacement + "/<path>"
		}
	}
	return "<path>"
}

// homeElided starts a path inside home that keeps only its file name.
const homeElided = "~/…/"

// homeFile is a path inside home as "~/…/<file name>", or "~/<path>" when
// it ends in a slash.
func homeFile(p string) string {
	name := p[strings.LastIndex(p, "/")+1:]
	if name == "" || name == "." || name == ".." {
		return "~/<path>"
	}
	return homeElided + name
}
