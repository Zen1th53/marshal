package session

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/engines/session/wire"
)

const stoppedText = "You stopped this answer."

func first(texts ...string) string {
	for _, text := range texts {
		if strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}

// plain makes words of the engine fit for one line on a screen. Data that is not
// for people is cut off.
func plain(text string, limit int) string {
	text = strings.TrimSpace(text)
	if json.Valid([]byte(text)) && strings.ContainsAny(text[:1], `{["`) {
		return ""
	}
	for _, data := range []string{`{"`, `[{`, `{ "`, "{\n"} {
		if i := strings.Index(text, data); i >= 0 {
			text = text[:i] + "…"
		}
	}
	return oneLine(text, limit)
}

func oneLine(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, text)
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return string(runes)
}

// withoutTyping leaves out the sentences that want something typed.
func withoutTyping(text string) string {
	var kept strings.Builder
	for text != "" {
		end := len(text)
		if at := sentenceEnd.FindStringIndex(text); at != nil {
			end = at[1]
		}
		if !wantsTyping.MatchString(text[:end]) {
			kept.WriteString(text[:end])
		}
		text = text[end:]
	}
	return kept.String()
}

func (s *Session) signInProblem() *Problem {
	return &Problem{Text: s.signInText(), Label: "How to sign in to " + s.kind.title, Page: s.kind.signInPage}
}

func (s *Session) signInText() string { return s.kind.title + " is not signed in on this computer." }

var (
	missingFolder  = regexp.MustCompile(`([A-Z][A-Z0-9_]+) points to "([^"]+)", but that path does not exist`)
	brokenSettings = regexp.MustCompile(`invalid settings file (/.+?) \(([^()]+)\)`)
	wantsSignIn    = regexp.MustCompile(`(?i)/login\b|\bauth login\b|\bcodex login\b|\bagy (acp )?--?login\b|\bnot logged in\b|\bnot signed in\b|\bauthentication required\b`)
	// A sentence that wants the user to type something: a way out by typing is not
	// shown. "Codex" is the product, "codex" the command.
	wantsTyping = regexp.MustCompile("(?i)\\b(run|execute)\\b.*`" +
		`|\b(run|type|enter|execute|use|try)\b.*(\s['"]?/[a-z-]+(['"\s.,;:)]|$)|(?-i:\b(claude|codex|agy|npm|npx|brew|curl)\s+-?[a-z-]+))`)
	sentenceEnd = regexp.MustCompile(`[.!?]\s+|\n`)
	stackLine   = regexp.MustCompile(`(?m)^\s*at .+$`)
)

// refusal says in one sentence what the engine refused. signedOut means that it
// wants a sign-in.
func (s *Session) refusal(e *wire.Error) (text string, signedOut bool) {
	name := s.kind.title
	var data struct {
		Details  string    `json:"details"`
		ResetsAt time.Time `json:"resetsAt"`
	}
	_ = json.Unmarshal(e.Data, &data)
	switch e.Code {
	case wire.NotSignedIn:
		return s.signInText(), true
	case wire.LimitReached:
		text = "The usage limit of your " + name + " account is reached."
		if at := data.ResetsAt.Local(); !data.ResetsAt.IsZero() {
			layout := "2 January, 15:04"
			if at.Format(time.DateOnly) == time.Now().Format(time.DateOnly) {
				layout = "15:04"
			}
			text += " It is free again at " + at.Format(layout) + "."
		}
		return text, false
	}
	said := first(data.Details, e.Message)
	if wantsSignIn.MatchString(said) {
		return s.signInText(), true
	}
	if found := missingFolder.FindStringSubmatch(said); found != nil {
		return "The folder " + oneLine(found[2], 200) + ", which " + found[1] + " names, does not exist.", false
	}
	if found := brokenSettings.FindStringSubmatch(said); found != nil {
		return name + " cannot read its settings file " + oneLine(found[1], 200) + ".", false
	}
	said = plain(withoutTyping(stackLine.ReplaceAllString(said, "")), 300)
	said = strings.TrimRight(strings.TrimSpace(strings.TrimPrefix(said, "Internal error")), ".:; ")
	if said = strings.TrimLeft(said, ":; "); said == "" {
		return name + " could not do this because of a problem of its own.", false
	}
	return name + " reports a problem: " + said + ".", false
}

// failure is refusal for any error of a turn.
func (s *Session) failure(err error) (text string, signedOut bool) {
	var refused *wire.Error
	if errors.As(err, &refused) {
		return s.refusal(refused)
	}
	return s.kind.title + " did not take the message.", false
}
