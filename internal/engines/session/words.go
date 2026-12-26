package session

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/engines/session/mask"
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
func withoutTyping(text string) string { return without(text, wantsTyping.MatchString) }

// without leaves out the sentences that match.
func without(text string, match func(sentence string) bool) string {
	var kept strings.Builder
	for text != "" {
		end := len(text)
		if at := sentenceEnd.FindStringIndex(text); at != nil {
			end = at[1]
		}
		if !match(text[:end]) {
			kept.WriteString(text[:end])
		}
		text = text[end:]
	}
	return kept.String()
}

func (s *Session) signInProblem() *Problem {
	return &Problem{Text: s.signInText(), SignIn: true, Label: "How to sign in to " + s.kind.title, Page: s.kind.signInPage}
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
	outdated    = regexp.MustCompile(`(?i)\b(version.{0,40}(?:too old|outdated|no longer supported)|(?:codex|claude|agy) (?:update|upgrade)|(?:codex|claude code|antigravity) is too old)\b`)
	stackLine   = regexp.MustCompile(`(?m)^[ \t]*(?:at |Traceback \(most recent call last\)|File ".+", line |goroutine [0-9]+ |panic:|runtime error:)`)
)

// Limit says that a limit of the account is used up. Its zero value says that it is
// not.
type Limit struct {
	Reached bool
	Pool    string    // which one, in the engine's own code; can be empty
	Resets  time.Time // when it is free again; zero when the engine does not tell
}

// reason is why the engine refused something: one sentence. signedOut means that it
// wants a sign-in.
type reason struct {
	text        string
	label, page string
	signedOut   bool
	limit       Limit
}

func (s *Session) limited(pool string, resets time.Time) reason {
	return s.limitedFor("", pool, resets)
}

// limitedFor names the group of models whose limit it is, when there is one.
func (s *Session) limitedFor(group, pool string, resets time.Time) reason {
	text := "The usage limit of your " + s.kind.title + " account is reached."
	if group != "" {
		text = "The usage limit of your " + s.kind.title + " account for " + group + " models is reached."
	}
	if !resets.IsZero() {
		at, layout := resets.Local(), "2 January, 15:04"
		if at.Format(time.DateOnly) == time.Now().Format(time.DateOnly) {
			layout = "15:04"
		}
		text += " It is free again at " + at.Format(layout) + "."
	}
	return reason{text: text, limit: Limit{Reached: true, Pool: pool, Resets: resets}}
}

var (
	usedUp    = regexp.MustCompile(`(?i)RESOURCE_EXHAUSTED|\b(quota|usage limit|rate limit)\b.{0,60}\b(reached|exceeded|exhausted|used up)\b|\b(reached|exceeded|exhausted|hit)\b.{0,40}\b(quota|usage limit|rate limit)\b`)
	freeAgain = regexp.MustCompile(`(?i)\bresets? (?:in|after) ((?:[0-9]+ ?[dhms] ?)+)`)
	oneSpan   = regexp.MustCompile(`(?i)([0-9]+) ?([dhms])`)
)

// spokenLimit reads a used-up limit from words, for an engine that has no code for it.
func spokenLimit(said string, now time.Time) (resets time.Time, ok bool) {
	if !usedUp.MatchString(said) {
		return time.Time{}, false
	}
	found := freeAgain.FindStringSubmatch(said)
	if found == nil {
		return time.Time{}, true
	}
	wait := time.Duration(0)
	for _, part := range oneSpan.FindAllStringSubmatch(found[1], -1) {
		n, err := strconv.Atoi(part[1])
		if err != nil || n > 10_000 {
			return time.Time{}, true
		}
		wait += time.Duration(n) * map[string]time.Duration{"d": 24 * time.Hour, "h": time.Hour, "m": time.Minute, "s": time.Second}[strings.ToLower(part[2])]
	}
	return now.Add(wait), true
}

// refusal says why the engine refused something.
func (s *Session) refusal(e *wire.Error) (why reason) {
	name := s.kind.title
	var data struct {
		Details  string    `json:"details"`
		Pool     string    `json:"poolId"`
		ResetsAt time.Time `json:"resetsAt"`
	}
	_ = json.Unmarshal(e.Data, &data)
	switch e.Code {
	case wire.NotSignedIn:
		return reason{text: s.signInText(), signedOut: true}
	case wire.LimitReached:
		return s.limited(data.Pool, data.ResetsAt)
	}
	said := mask.Secrets(first(data.Details, e.Message))
	if wantsSignIn.MatchString(said) {
		return reason{text: s.signInText(), signedOut: true}
	}
	if s.kind.limitWords {
		if resets, ok := spokenLimit(said, time.Now()); ok {
			return s.limited("", resets)
		}
	}
	if outdated.MatchString(said) && s.order.Download != "" {
		defer func() { why.label, why.page = "Get "+name, s.order.Download }()
	}
	if found := missingFolder.FindStringSubmatch(said); found != nil {
		return reason{text: "The folder " + oneLine(found[2], 200) + ", which " + found[1] + " names, does not exist."}
	}
	if found := brokenSettings.FindStringSubmatch(said); found != nil {
		return reason{text: name + " cannot read its settings file " + oneLine(found[1], 200) + "."}
	}
	if at := stackLine.FindStringIndex(said); at != nil {
		said = said[:at[0]]
	}
	said = plain(withoutTyping(said), 300)
	said = strings.TrimRight(strings.TrimSpace(strings.TrimPrefix(said, "Internal error")), ".:; ")
	if said = strings.TrimLeft(said, ":; "); said == "" {
		return reason{text: name + " could not do this because of a problem of its own."}
	}
	return reason{text: name + " reports a problem: " + said + "."}
}

// failure is refusal for any error of a turn.
func (s *Session) failure(err error) reason {
	var refused *wire.Error
	if errors.As(err, &refused) {
		return s.refusal(refused)
	}
	if errors.Is(err, wire.ErrNotSent) {
		return reason{text: s.kind.title + " did not take the message."}
	}
	return reason{text: s.kind.title + " did not confirm the result of the request."}
}

// spaced makes words of the name of a field, such as "file_path" or "filePath".
func spaced(name string) string {
	var out strings.Builder
	before := ' '
	for _, r := range name {
		switch {
		case r == '_':
			r = ' '
		case unicode.IsUpper(r) && unicode.IsLower(before):
			out.WriteRune(' ')
			r = unicode.ToLower(r)
		}
		out.WriteRune(r)
		before = r
	}
	return out.String()
}
