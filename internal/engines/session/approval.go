package session

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// An engine can write a plan into a file of its own, ask for a yes in words and end its
// turn there. Marshal then asks the user itself, before the end of the same answer.

// written is a plan of this turn that waits for a yes.
type written struct{ path, text string }

const planLimit = 256 << 10

// planned takes in a file that was changed. It is called when the call is done.
func (t *turn) planned(k kind, o *tool) {
	if k.wantsYes == nil || o.refused {
		return
	}
	path := o.path()
	at := slices.IndexFunc(t.plans, func(p written) bool { return p.path == path })
	switch {
	case o.kind == "edit" && (at >= 0 || k.wantsYes(path, o.input)):
		text := o.text("Content")
		if text == "" { // only a part of it was changed
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() <= planLimit {
				whole, _ := os.ReadFile(path)
				text = string(whole)
			}
		}
		if at < 0 {
			t.plans = append(t.plans, written{path: path, text: text})
			return
		}
		t.plans[at].text = text
	case (o.kind == "edit" || o.kind == "delete" || o.kind == "move") && k.ownFile(nil, o.kind, path) == "":
		t.plans = nil // it did not wait for the yes
	}
}

// fileLink is a link to a file on this computer. Its name says enough.
var fileLink = regexp.MustCompile(`\[([^\]\n]+)\]\(file://[^)\n]*\)`)

// asksForPlan puts the question for a yes to the plans of the turn, whose engine has
// nothing more to say. It reports false when there is none.
func (s *Session) asksForPlan(t *turn) bool {
	if len(t.plans) == 0 {
		return false
	}
	s.settle(t, Done)
	var texts []string
	for _, p := range t.plans {
		if p.text != "" {
			texts = append(texts, p.text)
		}
	}
	t.plans = nil
	a := &ask{after: true}
	a.plan = (&tool{input: map[string]any{"plan": fileLink.ReplaceAllString(strings.Join(texts, "\n\n"), "$1")}}).plan(nil)
	a.add("Approve", nil, false)
	a.add("Change it", nil, true)
	t.idle = true
	s.put(t, a, planRequest(s.kind.title, a.plan))
	return true
}

// approved goes on after the answer to asksForPlan. A no without words ends the answer:
// what is to be different comes in the user's next message.
func (s *Session) approved(t *turn, no bool, words string) {
	t.idle = false
	if no && words == "" {
		s.end(t, Event{Kind: Finished})
		return
	}
	text := "The user has read your plan and approves it. Carry it out now."
	if no {
		text = "The user has read your plan and wants it changed before anything is done. Change the plan and ask for a yes to it again."
	}
	if words != "" {
		text += "\nThe user says about it: " + words
	}
	t.apart = true
	s.deliver(t, []any{map[string]any{"type": "text", "text": "This message is from Marshal, not typed by the user.\n" + text}})
}

// sentences puts the words that follow a plan on the stream, each sentence as soon as it is
// whole, without those that the question for a yes makes needless. Before its end nobody
// knows whether a sentence is one of them.
func (s *Session) sentences(t *turn, text string) {
	t.rest += text
	for {
		at := sentenceEnd.FindStringIndex(t.rest)
		if at == nil {
			return
		}
		whole := t.rest[:at[1]]
		t.rest = t.rest[at[1]:]
		s.sentence(t, whole)
	}
}

func (s *Session) sentence(t *turn, text string) {
	if s.kind.shownAnyway(text) {
		return
	}
	if t.apart {
		t.gap, text = "", strings.TrimLeftFunc(text, unicode.IsSpace)
	}
	words := strings.TrimRightFunc(text, unicode.IsSpace)
	if words == "" {
		t.gap += text
		return
	}
	s.write(t, t.gap+words)
	t.gap = text[len(words):] // it is needless when nothing follows
}

// release puts the last words after a plan on the stream, because nothing more comes to
// their sentence.
func (s *Session) release(t *turn) {
	if text := t.rest; text != "" {
		t.rest = ""
		s.sentence(t, text)
	}
	t.gap = ""
}
