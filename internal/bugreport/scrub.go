package bugreport

import (
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/tmux"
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
// flags, then the anonymiser. Scrubbing is a fixed point: scrubbing scrubbed
// text changes nothing.
type Scrubber struct {
	knownSecrets []string
	anon         *Anonymiser
	Counts       ScrubCounts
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
	before := text
	text = redaction.RedactAll(text)
	if text != before {
		s.Counts.Redacted += max(1, strings.Count(text, redaction.Marker)-strings.Count(before, redaction.Marker))
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line != droppedLine && redaction.DetectSecret(line) != "" {
			lines[i] = droppedLine
			s.Counts.LinesDropped++
		}
	}
	text = strings.Join(lines, "\n")
	if s.anon != nil {
		var n int
		text, n = s.anon.Apply(text)
		s.Counts.Anonymised += n
	}
	return text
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
	a := &Anonymiser{}
	for _, root := range in.ProjectRoots {
		if !filepath.IsAbs(root) {
			continue
		}
		clean := filepath.Clean(root)
		a.prefixes = append(a.prefixes, prefix{clean, "<project>"})
		if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != clean {
			a.prefixes = append(a.prefixes, prefix{resolved, "<project>"})
		}
		a.hashes = append(a.hashes, tmux.ProjectHash(clean))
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
	n := 0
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
			n++
		}
		return lead + replaced
	})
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
	return strings.ReplaceAll(text, moduleGuard, modulePath), n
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
			return pre.replacement + "/<path>"
		}
	}
	return "<path>"
}
