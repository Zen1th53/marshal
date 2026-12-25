package engines

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/adapters"
	"github.com/Zen1th53/marshal/internal/engines/session"
)

// withPrograms makes the engines count as installed. The files are never started.
func withPrograms(t *testing.T, names ...string) {
	t.Helper()
	folder := t.TempDir()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", folder)
}

func TestLeading(t *testing.T) {
	leads := func(h *Head) (names string) {
		for _, e := range h.Engines() {
			if e.Leads {
				names += e.Name
			}
		}
		return names
	}
	h, _ := headWith(t, "claude", nil)
	withPrograms(t)
	if got := leads(h); got != "claude" {
		t.Errorf("without an engine %q leads", got)
	}
	if all := h.Engines(); len(all) != 3 || all[0].Name != "claude" || all[1].Name != "codex" || all[2].Name != "antigravity" {
		t.Errorf("order: %+v", all)
	}
	withPrograms(t, "agy")
	if got := leads(h); got != "antigravity" {
		t.Errorf("with only Antigravity %q leads", got)
	}
	withPrograms(t, "codex", "agy")
	if got := leads(h); got != "codex" {
		t.Errorf("with Codex and Antigravity %q leads", got)
	}
	withPrograms(t, "claude", "codex")
	if got := leads(h); got != "claude" {
		t.Errorf("before an engine was opened %q leads", got)
	}
	h.signed(key{engine: "codex"}, true, nil)
	if got := leads(h); got != "codex" {
		t.Errorf("when only Codex is known to be signed in %q leads", got)
	}
	if _, failed := h.ModelsOf(context.Background(), "claude", ""); failed != nil {
		t.Fatal(failed.Text)
	}
	if got := leads(h); got != "claude" {
		t.Errorf("with both signed in %q leads", got)
	}
	usual := h.Engines()[0].Models
	if usual.Usual != "opus" || usual.List[0].UsualEffort != "medium" || usual.List[0].Efforts[1] != (Effort{ID: "high", Name: "High"}) {
		t.Errorf("%+v", usual)
	}
}

// Stop ends a list that is being read, and nothing is opened after it.
func TestStopEndsAList(t *testing.T) {
	for _, silent := range []string{"initialize", "session/set_config_option"} {
		h, f := headWith(t, "claude", nil)
		f.silent, f.reached = silent, make(chan struct{})
		got := make(chan *Failure, 1)
		go func() {
			_, failed := h.ModelsOf(context.Background(), "claude", "")
			got <- failed
		}()
		<-f.reached
		if len(h.Engines()) != 3 { // does not wait for the list
			t.Error("no engines")
		}
		began := time.Now()
		h.Stop()
		if f.stops.Load() == 0 || time.Since(began) > 5*time.Second {
			t.Errorf("%s: %d stops after %s", silent, f.stops.Load(), time.Since(began))
		}
		if failed := <-got; failed == nil || failed.Text != "Marshal is closing." {
			t.Errorf("%s: %+v", silent, failed)
		}
		if _, failed := h.ModelsOf(context.Background(), "claude", ""); failed == nil || failed.Text != "Marshal is closing." {
			t.Errorf("after the stop: %+v", failed)
		}
	}
}

// The lines of an installation come at most every two seconds, the newest wins,
// and none comes after the opening.
func TestOpeningTells(t *testing.T) {
	folder := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		h, began := New(), time.Now()
		h.reach = reach{
			prepare: func(_ context.Context, _, _ string, say func(string)) (*adapters.Launch, error) {
				for _, line := range []string{"one", "two", "three"} {
					say(line)
				}
				time.Sleep(5 * time.Second)
				say("four")
				say("five")
				return nil, &adapters.Problem{Text: "No Node.js.", Label: "Get Node.js", Page: "https://nodejs.org"}
			},
			start: func(string, []string, string, []string) (session.Process, error) { return nil, nil },
		}
		var all []string
		h.Connect(Needs{Progress: func(engine, line string) { all = append(all, engine+" "+line) }})
		var said []string
		_, failed := h.OpenTelling(t.Context(), Order{Engine: "codex", Folder: folder}, func(line string) {
			said = append(said, time.Since(began).String()+" "+line)
		})
		time.Sleep(time.Minute)
		if !slices.Equal(said, []string{"0s one", "2s three", "5s four"}) || len(all) != 6 || all[5] != "codex " {
			t.Errorf("said %q, all %q", said, all)
		}
		if failed == nil || failed.Button == nil || failed.Button.Page != "https://nodejs.org" {
			t.Errorf("%+v", failed)
		}
	})
}

// A signed-out engine gives a button, when it opens and when it answers.
func TestSignInButton(t *testing.T) {
	signedOut := object{"code": -32000, "message": "Authentication required"}
	h, f := headWith(t, "codex", nil)
	f.refuse = map[string]object{"session/new": signedOut}
	_, failed := h.OpenTelling(context.Background(), Order{Engine: "codex", Folder: t.TempDir()}, nil)
	if failed == nil || failed.Button == nil || !strings.HasPrefix(failed.Button.Page, "https://developers.openai.com/") {
		t.Errorf("%+v", failed)
	}
	if h.Engines()[1].SignIn != SignedOut {
		t.Error("the missing sign-in is not noted")
	}

	h, f = headWith(t, "claude", nil)
	f.refuse = map[string]object{"session/prompt": signedOut}
	s := start(t, h, "claude")
	var last Event
	for last = range h.Send(context.Background(), s, Message{Text: "Hello."}) {
	}
	if b := last.Failed.Button; last.Kind != KindFailed || b == nil || b.Label != "How to sign in to Claude Code" || !strings.HasPrefix(b.Page, "https://code.claude.com/") {
		t.Errorf("%+v", last)
	}
}

// What an engine says about a failure is shown without what it wants typed.
func TestNothingToType(t *testing.T) {
	for said, want := range map[string]string{
		"This version is too old. Run `codex update` to go on.":    "Codex reports a problem: This version is too old.",
		"Please run codex update":                                  "Codex could not do this because of a problem of its own.",
		"The history is too long. Try /compact.":                   "Codex reports a problem: The history is too long.",
		"The model `x` is not there":                               "Codex reports a problem: The model `x` is not there.",
		"To use Codex with your plan, upgrade it.":                 "Codex reports a problem: To use Codex with your plan, upgrade it.",
		"Your organization does not allow you to use Claude Code.": "Codex reports a problem: Your organization does not allow you to use Claude Code.",
		"You cannot use the model `x` with this account.":          "Codex reports a problem: You cannot use the model `x` with this account.",
		"It is too old. Try `codex update`.":                       "Codex reports a problem: It is too old.",
		"It cannot use /srv/work/a.txt":                            "Codex reports a problem: It cannot use /srv/work/a.txt.",
	} {
		h, f := headWith(t, "codex", nil)
		f.refuse = map[string]object{"session/new": {"code": -32603, "message": said}}
		if _, failed := h.OpenTelling(context.Background(), Order{Engine: "codex", Folder: t.TempDir()}, nil); failed == nil || failed.Text != want {
			t.Errorf("%q became %+v", said, failed)
		}
	}
}
