package acpadapter

import (
	"errors"
	"regexp"
	"strings"
)

// A start can fail because of the version or because of what surrounds it: a
// settings file that is broken, a folder that is not there. Both look alike
// from outside, so words never condemn a version. It is condemned when another
// version works in the same surroundings, or when it speaks another protocol.
// The words are only used to tell the user what to put right.

var (
	missingFolder  = regexp.MustCompile(`([A-Z][A-Z0-9_]+) points to "([^"]+)", but that path does not exist`)
	brokenSettings = regexp.MustCompile(`invalid settings file (/.+?) \(([^()]+)\)`)
	settingsFile   = regexp.MustCompile(`/[^\s"'():,;]*\.(?:jsonc?|toml|ya?ml)\b`)
	providerEnded  = regexp.MustCompile(`(?i)\bprocess (?:has )?exited\b`)
)

// userFault says in the user's words what is wrong with their own setup, or
// nothing when text does not tell. named means that the text is a known one about
// a file or folder, so no other version of the adapter would do better.
func (m *Manager) userFault(a Adapter, text string) (what string, named bool) {
	text = strings.Join(strings.Fields(text), " ")
	if found := missingFolder.FindStringSubmatch(text); found != nil {
		return "the folder " + oneLine(found[2]) + ", which " + found[1] + " names, does not exist", true
	}
	if found := brokenSettings.FindStringSubmatch(text); found != nil {
		return a.Name + " cannot read its settings file " + oneLine(found[1]) + " (" + oneLine(found[2]) + ")", true
	}
	for _, file := range settingsFile.FindAllString(text, -1) {
		if !strings.HasPrefix(file, m.Dir) { // a file of the adapter is not the user's
			return a.Name + " reports a problem with the file " + oneLine(file), false
		}
	}
	if providerEnded.MatchString(text) {
		return a.Name + " itself did not start", false
	}
	return "", false
}

// notStarted is the problem when no version answers.
func (m *Manager) notStarted(a Adapter, cause error) *Problem {
	p := &Problem{Reason: NoneStarts, Adapter: a}
	if cause == nil {
		return p
	}
	p.Detail = oneLine(cause.Error())
	if what, _ := m.userFault(a, cause.Error()); what != "" {
		p.Reason, p.Detail = UserSetup, what
	}
	return p
}

// Explain returns the whole line for the screen when cause, the error with
// which the session was refused, comes from the user's own setup: it names the
// file or the folder. Otherwise it is empty.
func (l *Launch) Explain(cause error) string {
	if p := l.m.notStarted(l.Adapter, cause); p.Reason == UserSetup {
		return p.Line()
	}
	return ""
}

// How an adapter can fail its first question besides an error as the answer.
var (
	errSilent   = errors.New("it did not answer")
	errEnded    = errors.New("it ended before it answered")
	errProtocol = errors.New("it speaks another version of the protocol")
)
