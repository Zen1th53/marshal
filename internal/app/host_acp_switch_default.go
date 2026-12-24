//go:build governed

package app

import "github.com/Zen1th53/marshal/internal/settingscatalog"

// In the governed edition the owner decides for each provider whether its
// conversations use the ACP adapter.

// claudeOverACPByDefault says whether conversations with Claude Code use the ACP
// adapter while the owner of the machine has not chosen in Settings.
const claudeOverACPByDefault = true

// codexOverACPByDefault decides while the owner has chosen nothing.
const codexOverACPByDefault = true

// SwitchClaudeOverACP gives Claude Code its place among the adapters, together
// with the switch for it. chosen reads the saved choice; set is false while
// nobody has chosen. It is asked at each start of a process. What this returns
// goes to SetACPAdapters, once at program start: before that no conversation
// with Claude Code uses the adapter.
func SwitchClaudeOverACP(a ACPAdapters, chosen func() (on, set bool)) ACPAdapters {
	return claudeACPSwitch{a, chosen}
}

type claudeACPSwitch struct {
	ACPAdapters
	chosen func() (on, set bool)
}

func (s claudeACPSwitch) Wanted(provider string) bool {
	if provider != "claude" {
		return s.ACPAdapters.Wanted(provider)
	}
	on, set := s.chosen()
	if !set {
		on = claudeOverACPByDefault
	}
	return on && s.ACPAdapters.Wanted(provider)
}

// SwitchCodexOverACP puts the owner's choice for Codex before a source of
// adapters. chosen returns the choice, and false for set when there is none.
func SwitchCodexOverACP(a ACPAdapters, chosen func() (on, set bool)) ACPAdapters {
	return codexSwitch{a, chosen}
}

type codexSwitch struct {
	ACPAdapters
	chosen func() (on, set bool)
}

func (s codexSwitch) Wanted(provider string) bool {
	if provider == "codex" {
		on, set := codexOverACPByDefault, false
		if s.chosen != nil {
			on, set = s.chosen()
		}
		if !set {
			on = codexOverACPByDefault
		}
		if !on {
			return false
		}
	}
	return s.ACPAdapters.Wanted(provider)
}

// chosenAdapters asks the owner's setting at each start of a process.
func chosenAdapters(a ACPAdapters) ACPAdapters {
	// Settings always has a value, so what it shows is what decides.
	chosen := func(provider string) func() (on, set bool) {
		return func() (on, set bool) { return settingscatalog.AdapterWanted(provider), true }
	}
	return SwitchCodexOverACP(SwitchClaudeOverACP(a, chosen("claude")), chosen("codex"))
}
