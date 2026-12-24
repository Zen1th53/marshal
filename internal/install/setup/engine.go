package setup

import (
	"slices"
	"strings"
)

// Engine is one engine that Marshal can use, as the caller knows it.
type Engine struct {
	Name   string // as the user knows it
	Found  bool   // its program is on this computer
	Usable bool
}

// pages holds the makers' own pages for the engines known here. An engine that
// is not among them is named to the user without a button.
var pages = map[string]struct{ get, signIn string }{
	"Claude Code": {"https://code.claude.com/docs/en/setup", "https://code.claude.com/docs/en/authentication"},
	"Codex":       {"https://developers.openai.com/codex/cli", "https://developers.openai.com/codex/auth"},
	"Antigravity": {"https://antigravity.google/download", "https://antigravity.google/docs/get-started"},
}

// Engines tells whether at least one engine can be used. If none can, Ways holds
// one check for each engine, first those that only wait for the user to sign in.
func Engines(all []Engine) Check {
	c := Check{Name: "Engine"}
	if slices.ContainsFunc(all, func(e Engine) bool { return e.Usable }) {
		c.Ready = true
		return c
	}
	c.Sentence = "No engine is ready yet."
	if len(all) == 0 {
		return c
	}
	var names []string
	var absent []Check
	for _, e := range all {
		names = append(names, e.Name)
		if e.Found {
			c.Ways = append(c.Ways, way(e))
		} else {
			absent = append(absent, way(e))
		}
	}
	c.Ways = append(c.Ways, absent...)
	c.Label, c.Web = c.Ways[0].Label, c.Ways[0].Web
	c.Sentence = "No engine is ready yet: Marshal needs " + either(names) + ", signed in."
	return c
}

func way(e Engine) Check {
	c := Check{Name: e.Name, Sentence: "Not installed on this computer. One engine is enough."}
	if e.Found {
		c.Sentence = "Installed, but not signed in. One engine is enough."
	}
	c.Label, c.Web = Page(e.Name, e.Found)
	return c
}

// Page returns the button that helps with an engine: to get it, or to sign in
// when it is found. Both are empty for an engine that is not known here.
func Page(name string, found bool) (label, web string) {
	p, known := pages[name]
	switch {
	case !known:
		return "", ""
	case found:
		return "Sign in to " + name, p.signIn
	}
	return "Get " + name, p.get
}

// either joins names as "A, B or C".
func either(names []string) string {
	last := len(names) - 1
	if last == 0 {
		return names[0]
	}
	return strings.Join(names[:last], ", ") + " or " + names[last]
}
