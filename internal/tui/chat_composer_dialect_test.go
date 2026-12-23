package tui

import (
	"testing"
)

// Each provider's collapsed-paste placeholder is recognised, with or
// without its hint, and nothing an owner types reads as one.
func TestComposerDialectCollapsedPaste(t *testing.T) {
	cases := map[string][]string{
		"claude":   {"[Pasted text #1]", "[Pasted text #12 +40 lines]", "[Pasted text #3] paste again to expand", "[Pasted text #1][Pasted text #2]"},
		"codex":    {"[Pasted Content 1532 chars]"},
		"opencode": {"[pasted ~12 lines]", "[Pasted 3 lines]"},
		"agy":      {"[Pasted Text: 12 lines]"},
	}
	for provider, placeholders := range cases {
		d := composerDialectFor(provider)
		for _, p := range placeholders {
			if !d.collapsedPaste(p) {
				t.Errorf("%s: %q not recognised", provider, p)
			}
			if !composerDialectFor("").collapsedPaste(p) {
				t.Errorf("union: %q not recognised", p)
			}
		}
		for _, owner := range []string{"", "y", "fix [Pasted text #1]", "[Pasted text #1] and more", "paste again to expand", "Pasted text #1"} {
			if d.collapsedPaste(owner) {
				t.Errorf("%s: owner text %q taken for a placeholder", provider, owner)
			}
		}
	}
	if composerDialectFor("claude").collapsedPaste("[Pasted Content 10 chars]") {
		t.Error("claude took codex's placeholder")
	}
	if composerDialectFor("antigravity").provider != "agy" {
		t.Error("antigravity is agy")
	}
}

// Provider hints are an empty input; a draft that only starts like one is
// the owner's.
func TestComposerDialectHints(t *testing.T) {
	for provider, hints := range map[string][]string{
		"claude": {`Try "fix lint errors"`, "Press up to edit queued messages", "? for shortcuts"},
		"codex":  {"Ask Codex to do anything", "press up to edit queued messages"},
		"agy":    {"Type your message or @path/to/file"},
	} {
		d := composerDialectFor(provider)
		for _, h := range hints {
			if !d.hint(h) {
				t.Errorf("%s: hint %q taken for typing", provider, h)
			}
		}
		for _, owner := range []string{`Try "x" then deploy`, "y", "[Pasted text #1]", "press up to edit queued messages now"} {
			if d.hint(owner) {
				t.Errorf("%s: owner text %q taken for a hint", provider, owner)
			}
		}
	}
	for _, frame := range []string{"❯ Press up to edit queued messages\n", "────\n❯ Try \"refactor x\"\n────\n  ? for shortcuts\n"} {
		if !composerClear(composerDialectFor("claude"), frame) {
			t.Errorf("hint-only input not clear: %q", frame)
		}
	}
	if composerClear(composerDialectFor("claude"), "❯ Try \"x\"\n  esc to interrupt\n") {
		t.Error("busy chat read as clear")
	}
}
