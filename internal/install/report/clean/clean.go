package clean

import (
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
)

const removed = "[removed]"

// Text returns the text with the user's home folder written as "~" and with
// what looks like a secret taken out.
func Text(text string) string {
	for _, home := range homes() {
		text = withoutHome(text, home)
	}
	for _, s := range secrets {
		text = s.pattern.ReplaceAllString(text, s.with)
	}
	return text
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
			// The longer one first: /private/home/x holds /home/x.
			all = append([]string{real}, all...)
		}
	}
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
	// API_KEY=x, "password": "x"
	{regexp.MustCompile(`(?i)([a-z0-9_-]*(?:secret|token|passwd|password|api_?-?key|access_?-?key|private_?-?key|credential)[a-z0-9_-]*["']?[ \t]*[:=][ \t]*)("[^"\r\n]*"|'[^'\r\n]*'|[^\s,;]+)`), "$1" + removed},
	// Keys that are known by their beginning, and signed tokens.
	{regexp.MustCompile(`\b(?:sk-|gh[pousr]_|github_pat_|glpat-|xox[a-z]-|AKIA|AIza|ya29\.|npm_|hf_)[A-Za-z0-9_-]{12,}`), removed},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}(?:\.[A-Za-z0-9_-]*)?`), removed},
}

// Line is Text for one line: line breaks become spaces.
func Line(text string) string {
	return strings.Join(strings.Fields(Text(text)), " ")
}
