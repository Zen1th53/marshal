package tui

import (
	"context"

	"github.com/Zen1th53/marshal/internal/app"
)

// hostLookAgain tells the host that the owner asked to check the engines again.
const hostLookAgain = "look-again"

// lookAgainAtEngines is what "check again" does before the start is decided
// anew: it finds the installed programs now, not at the next regular look, and
// asks for a fresh answer about the sign-in where the checks run. It starts no
// model and no sign-in.
func (w *Workspace) lookAgainAtEngines(ctx context.Context) {
	installed := w.findEngines()
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	if !w.providerChecksOn(rt) {
		return
	}
	if !w.attachedWindow() {
		recheckSignIns(rt)
		return
	}
	w.tellHostToLook()
	if installed["codex"] {
		// The start is decided in this window, before the host has answered.
		if env, err := w.signInEnv(ctx, "codex"); err == nil {
			_ = w.preflightProviderAuth(ctx, "codex", "", env)
		}
	}
}

// tellHostToLook has the background Marshal look for the programs as well when
// this window found out by itself: the Web Console shows what the host knows.
func (w *Workspace) tellHostToLook() {
	if !w.attachedWindow() {
		return
	}
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		// A host that does not know this looks again at its own time.
		_, _ = w.askHost(ctx, string(hostCardName), hostCommand{Source: commandSourceBoard, Card: &hostCardPress{Kind: hostLookAgain}})
	})
}

// findEngines looks for the programs on PATH and shows the result at once. A
// probe that looked earlier and is still running does not overwrite it.
func (w *Workspace) findEngines() map[string]bool {
	installed := make(map[string]bool, len(v2ProviderOrder))
	for _, name := range v2ProviderOrder {
		_, err := v2ProbeParts.lookPath(name)
		installed[name] = err == nil
	}
	refreshHostSetup(installed)
	s := &w.v2m
	s.mu.Lock()
	s.enginesRevision++
	s.probe.Installed = installed
	s.mu.Unlock()
	w.requestRepaint()
	return installed
}

func recheckSignIns(rt *app.Runtime) {
	for _, name := range v2ProviderOrder {
		rt.RecheckProviderSignIn(name)
	}
}

// engineChecked lets the planner be chosen again at once: an engine has just
// passed its check, so waiting for the next try would only keep the owner
// waiting.
func (w *Workspace) engineChecked() {
	s := &w.v2m
	s.mu.Lock()
	s.plannersTried, s.onlyTried, s.key = nil, "", ""
	s.mu.Unlock()
	w.requestRepaint()
}
