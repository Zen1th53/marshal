package tui

import (
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/startup"
)

func (in v2MarshalIn) readiness() marshal.Readiness {
	providers := map[string]marshal.ProviderReadiness{}
	planner := in.marshalProvider()
	for _, name := range v2ProviderOrder {
		p := in.provider(name)
		if name == planner {
			// The planner is judged on the model its chat runs (agy:
			// Gemini), as the pickers judge it.
			p = in.marshalSide(name)
		}
		// Sign-in is known false only when a check said so; a provider at a
		// limit or not checked yet has unknown sign-in.
		fact := marshal.ProviderReadiness{Disabled: !in.Probe.Settings.ProviderEnabled(name), Installed: p.Installed, SignedIn: p.SignedIn, AuthUnknown: !p.SignedIn && p.State != "not signed in" && p.State != "not installed"}
		if p.State == "limit" {
			fact.Unavailable = p.Reason
			if fact.Unavailable == "" {
				fact.Unavailable = "provider limit; wait for capacity, then check sign-in"
			}
		}
		providers[name] = fact
	}
	policy := in.Probe.Settings.ReviewPolicy
	r := marshal.ComputeReadiness(planner, providers, policy)
	if r.Blocker == marshal.NoPlannerBlocker && in.PlannerWait != "" {
		r.Blocker = in.PlannerWait
	}
	return r
}

func (w *Workspace) runReadiness(run marshal.Run) marshal.Readiness {
	in := w.v2MarshalInput(time.Now())
	in.Probe.Settings.ReviewPolicy = run.EffectiveReviewPolicy()
	return in.readiness()
}

// executionReadiness is the verdict the Board, web board and status line
// show, and whether the first provider probe has finished. Before it has,
// nothing is known yet, so no blocker is named rather than a guessed one;
// approvals read in.readiness() directly and stay conservative.
func (w *Workspace) executionReadiness() (marshal.Readiness, bool) {
	in := w.v2MarshalInput(time.Now())
	if !in.Probed {
		return marshal.Readiness{}, false
	}
	r := in.readiness()
	if r.SetupPending && !r.ProgramMissing && !r.SignInNeeded {
		// Marshal is choosing the planner itself: nothing to ask yet.
		w.v2m.mu.Lock()
		choosing := w.v2m.quietChoice
		w.v2m.mu.Unlock()
		if choosing {
			return marshal.Readiness{}, false
		}
	}
	return r, true
}

// applyReadiness is shared by the terminal Board and its web snapshot.
// Before the first probe the top bar says CHECKING, never READY.
func applyReadiness(b *vm.Board, r marshal.Readiness, probed bool) {
	if !probed && b.Top.State == "READY" {
		b.Top.State, b.Top.StateTone = "CHECKING", vm.ToneMuted
	}
	if r.Blocker == "" {
		return
	}
	r.Blocker = startup.NoProviderBlockerFor(r.Blocker, startup.NoProviderAfterBoard)
	if b.Top.State == "READY" {
		b.Top.State, b.Top.StateTone = "YOUR TURN", vm.ToneWarn
	}
	// A decision already waiting for the owner keeps the From-you line; the
	// blocker still leads the inbox.
	if b.NowLine.FromYouOK || b.NowLine.FromYou == "" {
		b.NowLine.FromYou = r.Blocker
	}
	b.Inbox.Lines = append([]string{r.Blocker}, b.Inbox.Lines...)
	b.Inbox.Refs = append([]string{"readiness"}, b.Inbox.Refs...)
	b.Inbox.Setup = r.ProgramMissing
	b.Inbox.Count++
	b.Top.Inbox++
	b.Inbox.Next = r.Blocker
}
