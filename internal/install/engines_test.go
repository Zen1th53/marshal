package install

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/install/inventory"
)

func TestEveryEngineIsShownAlsoWhenOneWorks(t *testing.T) {
	h, answers := New(), true
	h.Connect(Needs{
		Engines: func(context.Context) []Engine {
			return []Engine{
				{ID: "a", Name: "Claude Code", Found: true, Usable: true, SignedIn: true, Account: "m…@example.org", Plan: "Max"},
				{ID: "b", Name: "Codex", Found: true},
				{ID: "c", Name: "Antigravity"},
				{ID: "d", Name: "Another", Found: true, Usable: true},
				{ID: "e", Name: "Codex", Found: true, SignedIn: true},
			}
		},
		LookAtEngine: func(_ context.Context, id string) (Engine, error) {
			switch id {
			case "a":
				return Engine{}, errors.New("Claude Code needs Node.js 22 or newer.")
			case "d":
				return Engine{}, errors.New("")
			case "b":
				if !answers {
					return Engine{}, errors.New("The engine did not answer.")
				}
			default:
				return Engine{}, errors.New("unknown")
			}
			return Engine{ID: "b", Name: "Codex", Found: true, Usable: true, SignedIn: true}, nil
		},
	})
	want := []struct{ sentence, button string }{
		{"Ready, signed in as m…@example.org, plan Max.", ""},
		{"Installed, but not signed in.", "Sign in to Codex"},
		{"Not installed on this computer.", "Get Antigravity"},
		{"Installed. Whether it is signed in shows when it is used or looked at again.", ""},
		{"Installed and signed in, but it cannot be used now.", ""},
	}
	all := h.EngineStates(t.Context())
	for i, s := range all {
		button := ""
		if s.Button != nil {
			button = s.Button.Label
		}
		if s.Sentence != want[i].sentence || button != want[i].button || s.SignedOut != (i == 1) {
			t.Errorf("%+v, button %q", s, button)
		}
	}
	if s, ok := h.LookAtEngine(t.Context(), "b"); !ok || s.Sentence != "Ready." {
		t.Errorf("looked at again: %+v", s)
	}
	if s, ok := h.LookAtEngine(t.Context(), "a"); !ok || s.Sentence != "Claude Code needs Node.js 22 or newer." || s.SignedOut {
		t.Errorf("the reason is lost: %+v", s)
	}
	if s, _ := h.LookAtEngine(t.Context(), "d"); s.Sentence != "Marshal could not find out how it stands." {
		t.Errorf("without a reason: %+v", s)
	}
	answers = false
	if s, _ := h.LookAtEngine(t.Context(), "b"); s.Sentence != "The engine did not answer." || !s.SignedOut || s.Button == nil {
		t.Errorf("a signed-out engine lost its button: %+v", s)
	}
	if _, ok := h.LookAtEngine(t.Context(), "unknown"); ok {
		t.Error("an engine that is not there was found")
	}
}

func TestInventoryHasTheEngines(t *testing.T) {
	h := New()
	h.engines = func(context.Context) []Engine {
		return []Engine{{Name: "Antigravity", Found: true, Adapter: "built-in"}}
	}
	none := errors.New("not there")
	c := inventory.Computer{
		System: "linux", Processor: "arm64", Look: func(string) (string, error) { return "", none },
		Run: func(context.Context, string, ...string) (string, error) {
			t.Error("something was started")
			return "", none
		},
	}
	lines := h.inventory(t.Context(), c, false)
	last := lines[len(lines)-1]
	if last.Name != "Connection to Antigravity" || last.Value != "built-in" || last.From != "the engine itself" {
		t.Errorf("%+v", last)
	}
	if git := lines[2]; git.Name != "Git" || git.Problem == "" || git.Button == nil {
		t.Errorf("%+v", git)
	}
}

func TestNameInGit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	folder := t.TempDir()
	var name, email string
	h := New()
	h.Connect(Needs{
		Engines:     func(context.Context) []Engine { return nil },
		GitIdentity: func(context.Context) (string, string) { return name, email },
	})
	check := func() Check {
		checks := h.FirstUse(t.Context(), folder)
		return checks[len(checks)-1]
	}
	for _, tc := range []struct{ name, email, missing string }{
		{"", "", "name and email address"},
		{"", "a@example.org", "name"},
		{"A Name", "", "email address"},
	} {
		name, email = tc.name, tc.email
		want := "Your Git settings are missing your " + tc.missing + ". Workers cannot start unless Git knows your name and email address."
		if c := check(); c.Ready || !c.CanWait || c.Sentence != want || c.Button == nil || *c.Button != (Button{Label: "Tell Git your name", Step: StepGitName}) {
			t.Errorf("%+v", c)
		}
	}
	name, email = "A Name", "a@example.org"
	if c := check(); !c.Ready || c.Sentence != "" || c.Button != nil {
		t.Errorf("after updating Git settings: %+v", c)
	}
}
