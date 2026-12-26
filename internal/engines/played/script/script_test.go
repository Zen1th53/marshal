package script

import (
	"strings"
	"testing"
)

const smallest = "model: m | M\n"

// Whoever writes a script is told the line that is wrong.
func TestWrongLines(t *testing.T) {
	for text, want := range map[string]string{
		"model: m | M | Model | low,":                                    "line 1: each effort",
		"model: m | M | Model | *":                                       "line 1: each effort",
		smallest + "allowance: Window | NaN | 5h | 2h":                   "line 2: an allowance",
		smallest + "otherwise\n  repeat: 999999999":                      "nothing to repeat",
		"otherwise\n  say: Yes.":                                         "no model",
		smallest + "when: a\n  say: Yes.":                                "no \"otherwise\"",
		smallest + "otherwise":                                           "last reply has no steps",
		smallest + "otherwise\n  shout: Yes.":                            "line 3: \"shout\"",
		smallest + "otherwise\n  say: Yes.\n    say: No.":                "line 3: nothing stands below",
		smallest + "otherwise\n  say: Yes.\n   say: No.":                 "line 3: nothing stands below",
		smallest + "otherwise\n    say: Yes.\n  say: No.":                "line 4: it is not set in",
		smallest + "otherwise\n\tsay: Yes.":                              "line 3: it is set in by a tab",
		smallest + "otherwise\n  wait: soon":                             "line 3: \"soon\"",
		smallest + "otherwise\n  edit: a.md":                             "line 3: the new text",
		smallest + "otherwise\n  ask: Really?":                           "line 3: the question has no choice",
		smallest + "when: two words\n  say: Yes.\notherwise\n  say: No.": "line 2: \"two words\"",
		smallest + "mode: a | A | About":                                 "line 2: a mode ends in",
	} {
		if _, err := Parse(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", text, err, want)
		}
	}
}

// The words of Marshal around the user's own do not choose the reply.
func TestReply(t *testing.T) {
	s, err := Parse(smallest + `message from: The user's message:
paragraph from: The task:
when it begins: From Marshal
  say: 1
when: ask, choose
  say: 2
when: worker
when it begins: You do one task
  say: 3
otherwise
  say: 4
`)
	if err != nil {
		t.Fatal(err)
	}
	for message, want := range map[string]string{
		"You do what they ask for.\n\nThe user's message:\n\nHello":        "Hello 4",
		"The user's message:\n\nHello\n\nThe user's message:\n\nASK, now!": "ASK, now! 2",
		"From Marshal: ask for it again":                                   "From Marshal: ask for it again 1",
		"You do one task. Do not ask.\n\nThe task: A page\n\nNotes: ask":   "A page 3",
		"You do one task.\n\nThe task: Ask about it":                       "Ask about it 2",
		"a worker, please": "a worker, please 3",
		"my task":          "my task 4",
		"":                 " 4",
	} {
		said, all := s.Reply(message)
		if got := said + " " + all[0].Text; got != want {
			t.Errorf("%q: %q, want %q", message, got, want)
		}
	}
}
