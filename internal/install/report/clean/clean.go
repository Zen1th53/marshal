package clean

import (
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Zen1th53/marshal/internal/install/report/clean/command"
	"github.com/Zen1th53/marshal/internal/install/report/clean/link"
)

const removed = "[removed]"

// Text returns the text with the user's home folder written as "~" and with
// what looks like a secret taken out. Signs that nobody can see are left out
// too: they would hide a part of the text, and the server refuses them.
func Text(text string) string {
	text = colour.ReplaceAllString(text, "") // whole, before its first sign goes
	text = strings.Map(visible, strings.ReplaceAll(text, "\r\n", "\n"))
	text = link.Text(text, removed)
	text = command.Text(text, removed)
	for _, home := range homes() {
		text = withoutHome(text, home)
	}
	for _, s := range secrets {
		text = s.pattern.ReplaceAllString(text, s.with)
	}
	return text
}

// colour is an order to a terminal, such as the one for a colour.
var colour = regexp.MustCompile(`\x1b\[[0-9;:?]*[A-Za-z]`)

func visible(r rune) rune {
	switch {
	case r == '\n' || r == '\t':
		return r
	case r == '\r' || r == '\u2028' || r == '\u2029':
		return '\n'
	case unicode.IsControl(r), r >= '\u202a' && r <= '\u202e', r >= '\u2066' && r <= '\u2069':
		return -1
	}
	return r
}

// homes returns the home folder in every way it can be written.
func homes() []string {
	var all []string
	add := func(home string) {
		home = filepath.Clean(home)
		if filepath.IsAbs(home) && filepath.Dir(home) != home {
			all = append(all, home)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(home)
	}
	if u, err := user.Current(); err == nil {
		add(u.HomeDir)
	}
	for _, home := range all {
		if real, err := filepath.EvalSymlinks(home); err == nil {
			add(real)
		}
	}
	// A shorter alias can hide only part of a longer path.
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) })
	return all
}

// withoutHome replaces the home folder where the name ends there: /home/al is
// not the beginning of /home/albert. Capital letters do not matter, since they
// do not on a Mac.
func withoutHome(text, home string) string {
	pattern := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(home) + `([^\pL\pN_-]|$)`)
	return pattern.ReplaceAllString(text, "~$1")
}

var secrets = []struct {
	pattern *regexp.Regexp
	with    string
}{
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(-----END [A-Z ]*PRIVATE KEY-----|$)`), removed},
	// Authorization: Bearer x, Cookie: x
	{regexp.MustCompile(`(?i)\b((?:proxy-)?authorization|(?:set-)?cookie)(["']?[ \t]*:[ \t]*)[^\r\n]+`), "$1$2" + removed},
	{regexp.MustCompile(`(?i)\b(bearer|basic)[ \t]+[A-Za-z0-9._~+/=-]{16,}`), "$1 " + removed},
	// https://name:password@host
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^\s/@]+@`), "$1" + removed + "@"},
	// API_KEY=x, "password": "x", and the same inside a JSON text
	{regexp.MustCompile(`(?i)([a-z0-9_-]*(?:secret|token|passwd|password|api_?-?key|access_?-?key|private_?-?key|credential)[a-z0-9_-]*\\*["']?[ \t]*[:=][ \t]*)(\\+"(?:[^"\\\r\n]|\\[^"\r\n])*\\+"|"(?:[^"\\\r\n]|\\[^\r\n])*"|'[^'\r\n]*'|[^\s,;]+)`), "$1" + removed},
	// Keys that are known by their beginning, and signed tokens.
	{regexp.MustCompile(`\b(?:sk-|gh[pousr]_|github_pat_|glpat-|xox[a-z]-|AKIA|AIza|ya29\.|npm_|hf_)[A-Za-z0-9_-]{12,}`), removed},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}(?:\.[A-Za-z0-9_-]*)?`), removed},
}

// Line is Text for one line: line breaks become spaces.
func Line(text string) string {
	return strings.Join(strings.Fields(Text(text)), " ")
}
