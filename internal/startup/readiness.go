package startup

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshalsteps"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/usage"
)

// ObserveReadiness performs only local, read-only inspection. Providers without
// a read-only auth command remain unknown until runtime evidence is supplied.
// It starts no provider process unless probeAuth is set (doctor
// --probe-providers): then codex's read-only `codex login status` is asked.
func ObserveReadiness(ctx context.Context, p Prober, root string, policy marshal.ReviewPolicy, probeAuth bool) marshal.Readiness {
	planner := ""
	path := filepath.Join(root, statepath.DirName, "default-provider")
	if root != "" && statepath.CheckPath(root, path) == nil {
		data, _ := os.ReadFile(path)
		planner = strings.TrimSpace(string(data))
	}
	settings := marshal.DefaultSettings()
	providers := map[string]marshal.ProviderReadiness{}
	signedOut := map[string]bool{}
	if root != "" && statepath.CheckPath(root, filepath.Join(root, statepath.DirName, "state.db")) == nil {
		if st, err := store.OpenReadOnly(ctx, filepath.Join(root, statepath.DirName, "state.db")); err == nil {
			defer st.Close()
			if project, err := st.Project(ctx); err == nil {
				if stored, err := st.GetMarshalSettings(ctx, project.ID); err == nil {
					settings = stored.Value
					policy = settings.ReviewPolicy
				}
				if _, run, err := st.LatestMarshalRun(ctx, project.ID); err == nil && run.Value.State != marshal.Closed {
					policy = run.Value.EffectiveReviewPolicy()
					settings = run.Value.Settings
				}
				if overview, err := st.ProviderOverview(ctx, project.ID, time.Now()); err == nil {
					for _, status := range overview {
						spec, ok := providerspec.ByHarness(status.Provider)
						if ok {
							signedIn := !status.VerifiedAt.IsZero() && !status.Expired
							reason := strings.ToLower(status.LastLimitReason)
							if status.LastLimitAt.After(status.VerifiedAt) && (strings.Contains(reason, "authentication required") || strings.Contains(reason, "not logged in") || strings.Contains(reason, "not signed in")) {
								signedIn = false
								signedOut[spec.ID] = true
							}
							providers[spec.ID] = marshal.ProviderReadiness{SignedIn: signedIn}
							// A provider-wide cooldown does not stop the Marshal on a
							// provider whose Marshal family showed room after it
							// (the picker's and the Board's rule).
							if status.LimitUntil.After(time.Now()) && !(spec.ID == planner && marshalFamilyRoom(spec.ID, status.LastLimitAt, time.Now())) {
								f := providers[spec.ID]
								f.Unavailable = "provider limit; wait until " + status.LimitUntil.Format(time.RFC3339)
								providers[spec.ID] = f
							}
						}
					}
				}
			}
		}
	}
	for _, name := range []string{"claude", "codex", "agy", "opencode"} {
		binary, err := p.LookPath(name)
		fact := providers[name]
		fact.Disabled = !settings.ProviderEnabled(name)
		fact.Installed = err == nil
		fact.AuthUnknown = fact.Installed && !fact.SignedIn
		if err == nil && name == "codex" && probeAuth {
			output, err := p.Run(ctx, root, binary, "login", "status")
			text := strings.ToLower(string(output))
			signedOut := strings.Contains(text, "not logged in") || strings.Contains(text, "not signed in") || strings.Contains(text, "authentication required")
			fact.SignedIn = err == nil && strings.Contains(text, "logged in") && !signedOut
			fact.AuthUnknown = !signedOut && !fact.SignedIn
		}
		providers[name] = fact
	}
	verdict := marshal.ComputeReadiness(planner, providers, policy)
	// A Marshal chat that has answered on the planner's provider within the
	// last day proves that provider installed and signed in: it is working
	// as the Marshal, so it is not "not checked". The evidence only ever
	// improves the verdict: when counting it would leave a hard blocker
	// (for example a final check no checked provider can run), the verdict
	// without it stands. Explicit sign-out evidence still wins.
	if f := providers[planner]; planner != "" && root != "" && f.Installed && f.AuthUnknown && !signedOut[planner] && marshalChatAnswered(root, planner, time.Now()) {
		proven := make(map[string]marshal.ProviderReadiness, len(providers))
		for name, fact := range providers {
			proven[name] = fact
		}
		f.SignedIn, f.AuthUnknown = true, false
		proven[planner] = f
		if better := marshal.ComputeReadiness(planner, proven, policy); better.Blocker == "" || better.SetupPending {
			return better
		}
	}
	return verdict
}

// cachedFamilyReading is a per-family provider's last figures, read without
// starting the provider: startup readiness never runs a provider process.
// Tests replace it.
var cachedFamilyReading = func(provider string, now time.Time) (usage.Quota, bool) {
	if provider != "agy" {
		return usage.Quota{}, false
	}
	return usage.CachedAgy(now, usage.AgySeenGroupsFile())
}

// marshalFamilyRoom reports whether provider's last figures, read after its
// provider-wide limit at limitAt, show room in the family the Marshal runs.
func marshalFamilyRoom(provider string, limitAt, now time.Time) bool {
	model := usage.MarshalFamilyModel(provider)
	if model == "" {
		return false
	}
	q, ok := cachedFamilyReading(provider, now)
	return ok && usage.FamilyRoomAfter(q, model, limitAt, now)
}

// NoProviderBlockerFor words the no-coding-CLI blocker for the place that
// shows it: after is the action that works there. Any other blocker is
// returned unchanged.
func NoProviderBlockerFor(blocker, after string) string {
	const tail = ", then press r."
	if blocker != marshal.NoProviderBlocker {
		return blocker
	}
	return strings.TrimSuffix(blocker, tail) + ", then " + after
}

// Where the no-coding-CLI blocker is shown, and what works there.
const (
	NoProviderAfterShell     = "run this command again."
	NoProviderAfterBoard     = "open Readiness (press c): it checks again by itself."
	NoProviderAfterReadiness = "wait a moment: this page checks again by itself."
)

func readinessCheck(r marshal.Readiness) Check {
	c := Check{ID: "execution.readiness", Dimension: DimensionExecution, Required: true, Status: StatusReady, Summary: r.Guarantee, Capabilities: []Capability{CapProviderExecution}}
	if r.Blocker != "" {
		blocker := NoProviderBlockerFor(r.Blocker, NoProviderAfterShell)
		c.Status = StatusNeedsAttention
		c.Summary = blocker
		c.Remedy = blocker
	}
	return c
}

// marshalChatAnsweredFor is how long a Marshal chat's answer counts as
// sign-in evidence: as long as a harness check does.
const marshalChatAnsweredFor = 24 * time.Hour

// marshalChatAnswered reports whether the Marshal chat on provider has run a
// model within marshalChatAnsweredFor of now, so the CLI is installed and
// signed in. Either record proves it:
//   - the chat binding (.marshal/tmux-chat.json) names provider and holds a
//     conversation the provider itself recorded (bound only once it answered
//     a turn: Claude Code, Codex);
//   - in the default edition, the Marshal's step log
//     (.marshal/marshal/steps.jsonl) opened its newest session on provider:
//     a session is opened there only when the Marshal calls a MARSHAL tool,
//     which takes a model turn (any provider with MARSHAL's tools, OpenCode
//     included). The governed edition does not read it: the Marshal chat
//     itself may write that directory.
//
// It reads private state files and starts no process.
func marshalChatAnswered(root, provider string, now time.Time) bool {
	want, ok := providerspec.Lookup(provider)
	if !ok {
		return false
	}
	same := func(name string) bool {
		got, ok := providerspec.Lookup(name)
		return ok && got.ID == want.ID
	}
	if data, ok := freshStateFile(root, filepath.Join(statepath.DirName, "tmux-chat.json"), now); ok {
		var binding struct {
			Provider  string `json:"provider"`
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(data, &binding) == nil && strings.TrimSpace(binding.SessionID) != "" && same(binding.Provider) {
			return true
		}
	}
	if !marshalStepsEvidence {
		return false
	}
	data, ok := freshStateFile(root, filepath.Join(statepath.DirName, marshalsteps.Dir, marshalsteps.FileName), now)
	if !ok {
		return false
	}
	session := ""
	var at time.Time
	for _, line := range bytes.Split(data, []byte("\n")) {
		var l marshalsteps.Line
		if json.Unmarshal(line, &l) == nil && l.Kind == "start" {
			session, at = l.Provider, l.At
		}
	}
	return session != "" && same(session) && !at.After(now.Add(time.Minute)) && now.Sub(at) <= marshalChatAnsweredFor
}

// freshStateFile reads the state file rel under root when it is a regular
// file inside the state directory written within marshalChatAnsweredFor.
func freshStateFile(root, rel string, now time.Time) ([]byte, bool) {
	path := filepath.Join(root, rel)
	if statepath.CheckPath(root, path) != nil {
		return nil, false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || now.Sub(info.ModTime()) > marshalChatAnsweredFor || info.Size() > 1<<20 {
		return nil, false
	}
	data, err := os.ReadFile(path)
	return data, err == nil
}
