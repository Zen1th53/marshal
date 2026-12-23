package vm

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

func shownAnswer(kind chattransport.EventKind, text string) string {
	return ProjectThread([]ThreadRecord{
		{SessionID: "s", Seq: 1, State: ThreadRunning, Turn: chattransport.Turn{ID: "t1", Text: "p", Owner: true}},
		{SessionID: "s", Seq: 2, Event: chattransport.Event{Kind: kind, TurnID: "t1", MessageID: "m1", Text: text}},
	}).Turns[0].Blocks[0].Text
}

// Package names and ordinary sentences are no credentials, also while the
// answer is still arriving.
func TestThreadKeepsPackagesAndPlainWords(t *testing.T) {
	for _, text := range []string{
		"Install @angular/core@17.0.1 now.",
		"Run npm i react@18.2.0 lodash@4 first.",
		"The step actions/checkout@v4 is used.",
		"Primary key: id of the row.",
		"Set auth: none for it.",
		"The sk-learn package is a library.",
		"The bearer sends it back.",
	} {
		for _, kind := range []chattransport.EventKind{chattransport.EventText, chattransport.EventTextDelta} {
			if got := shownAnswer(kind, text); got != text {
				t.Errorf("%s %q shown as %q", kind, text, got)
			}
		}
	}
	for text, secret := range map[string]string{
		"Write to bob@example.com about it.":            "bob@example.com",
		"Log in as root@10.20.30.40 first.":             "root@10.20.30.40",
		"The password: swordfish is old.":               "swordfish",
		"The secret: swordfish is old.":                 "swordfish",
		"The token: a8f3k2m9q1z7x5 is old.":             "a8f3k2m9q1z7x5",
		"Use api_key=swordfish for it.":                 "swordfish",
		"Use sk-proj-a8F3k2M9q1Z7x5B4n6V8c0L2 for it.":  "a8F3k2M9q1Z7x5B4n6V8c0L2",
		"Send Bearer a8F3k2M9q1Z7x5B4n6V8c0L2 with it.": "a8F3k2M9q1Z7x5B4n6V8c0L2",
	} {
		for _, kind := range []chattransport.EventKind{chattransport.EventText, chattransport.EventTextDelta} {
			if got := shownAnswer(kind, text); strings.Contains(got, secret) {
				t.Errorf("%s %q shown as %q", kind, text, got)
			}
		}
	}
}

// Something secret that has only begun to arrive hides itself, not the answer
// before it.
func TestThreadKeepsTheAnswerBeforeAnUnfinishedSecret(t *testing.T) {
	const said = "A long answer about the server."
	for _, tail := range []string{"-----BEGIN", "-----BEGIN PRIVATE KEY-----\nMIIabc", "http://bob:pa", "MARSHAL P"} {
		got := shownAnswer(chattransport.EventTextDelta, said+"\n"+tail)
		if !strings.HasPrefix(got, said) {
			t.Errorf("before %q the answer is gone: %q", tail, got)
		}
		if strings.Contains(got, tail) || strings.Contains(got, "MIIabc") || strings.Contains(got, "bob:pa") {
			t.Errorf("%q is shown: %q", tail, got)
		}
	}
}
