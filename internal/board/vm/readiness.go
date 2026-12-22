package vm

import (
	"regexp"
	"strings"

	"github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/board/setup"
)

type EngineState string

const (
	EngineReady   EngineState = "ready"
	EngineMissing EngineState = "missing"
	EngineUnknown EngineState = "unknown"
)

type EngineReadiness struct {
	Provider string
	State    EngineState
}

// Label distinguishes worker availability from eligibility to run Marshal.
func (e EngineReadiness) Label() string {
	switch e.Provider {
	case "git":
		return "Git"
	case "tmux":
		return "tmux"
	}
	spec, ok := provider.Lookup(e.Provider)
	if !ok || spec.ID != e.Provider {
		return ""
	}
	if spec.ID == "opencode" {
		return spec.Name + " (worker only)"
	}
	return spec.Name
}

// Required reports a program Marshal itself needs, which is no engine.
func (e EngineReadiness) Required() bool { return e.Provider == "git" || e.Provider == "tmux" }

// FirstUse has at most one command checked against this host. RowInstall
// covers the other missing engines.
type FirstUse struct {
	Engines  []EngineReadiness
	Guidance *SetupGuidance
}

// RowReason explains a missing program unless its reason already appears
// with the copy target. Use only canonical names, never probe diagnostics.
func (f FirstUse) RowReason(e EngineReadiness) string {
	if e.State != EngineMissing || (f.Guidance != nil && f.Guidance.Provider == e.Provider) {
		return ""
	}
	switch e.Provider {
	case "agy":
		return "Antigravity (agy) isn't on PATH."
	case "opencode":
		return "OpenCode was not found on PATH."
	}
	if name := e.Label(); name != "" {
		return name + " was not found on PATH."
	}
	return ""
}

// RowInstall is the install command or link the provider table knows for a
// missing engine, the same text Home lists. It is empty when none is known
// or the guidance already shows it. Never build it from project data.
func (f FirstUse) RowInstall(e EngineReadiness) (text string, command bool) {
	if e.State != EngineMissing || (f.Guidance != nil && f.Guidance.Provider == e.Provider) {
		return "", false
	}
	spec, ok := provider.Lookup(e.Provider)
	if !ok || spec.ID != e.Provider {
		return "", false
	}
	return spec.InstallHint, spec.InstallHint != "" && !strings.HasPrefix(spec.InstallHint, "https://")
}

type SetupGuidance struct {
	Provider    string
	Reason      string
	CopyCommand string
}

// PlatformSetup is a read-only snapshot from a trusted host adapter for this
// check. Pass nil until the host can verify a command and its prerequisites
// on the current platform. Project settings and display hints cannot supply it.
type PlatformSetup interface {
	VerifiedInstallCommand(providerID string) (command string, verified bool)
}

// A verified command must also match the provider's built-in hint exactly.
// Only support a single scoped package, excluding URLs and shell pipelines.
var scopedInstall = regexp.MustCompile(`^npm i -g @[a-z0-9_-]+/[a-z0-9_-]+$`)

// ProjectFirstUse rebuilds the card from the current dispatch rows. Other
// accounts do not describe the engine Marshal will use. Never parse diagnostics.
func ProjectFirstUse(limits []ProviderLimits, source PlatformSetup) FirstUse {
	var card FirstUse
	host, _ := source.(*setup.Snapshot)
	seen := make(map[string]int)
	for _, l := range limits {
		if !l.Dispatch {
			continue
		}
		spec, ok := provider.Lookup(l.Provider)
		if !ok || spec.ID != l.Provider {
			continue
		}
		if i, duplicate := seen[l.Provider]; duplicate {
			// Ambiguous dispatch evidence cannot support setup guidance.
			card.Engines[i].State = EngineUnknown
			continue
		}
		row := EngineReadiness{Provider: l.Provider, State: EngineUnknown}
		switch {
		// A quota or a running chat outlives the program. Only the host
		// check says whether it is still on PATH.
		case host.Missing(l.Provider):
			row.State = EngineMissing
		case l.Err != "":
		// Stale describes the cached quota, not the installation probe.
		case l.State == LimitUsable && !l.Stale:
			row.State = EngineReady
		// A recheck may have superseded a delayed missing row.
		case l.State == LimitNotInstalled && host == nil:
			row.State = EngineMissing
		}
		seen[l.Provider] = len(card.Engines)
		card.Engines = append(card.Engines, row)
	}
	if source == nil {
		return card
	}
	// Only the concrete host snapshot can add a system prerequisite.
	// Project dispatch rows cannot name tools or choose command text.
	if host != nil {
		for _, tool := range []struct{ id, reason string }{
			{"git", "Marshal works inside Git repositories."},
			{"tmux", "The Marshal TUI runs in tmux."},
		} {
			if !host.Missing(tool.id) {
				continue
			}
			card.Engines = append(card.Engines, EngineReadiness{tool.id, EngineMissing})
			if cmd, verified := host.VerifiedInstallCommand(tool.id); verified && card.Guidance == nil {
				card.Guidance = &SetupGuidance{tool.id, tool.reason, cmd}
			}
		}
		if card.Guidance != nil {
			return card
		}
	}
	for _, row := range card.Engines {
		if row.State != EngineMissing {
			continue
		}
		cmd, verified := source.VerifiedInstallCommand(row.Provider)
		spec, _ := provider.Lookup(row.Provider)
		if verified && cmd == spec.InstallHint && scopedInstall.MatchString(cmd) {
			card.Guidance = &SetupGuidance{
				Provider:    row.Provider,
				Reason:      spec.Binary + " was not found on PATH.",
				CopyCommand: cmd,
			}
			break
		}
	}
	return card
}
