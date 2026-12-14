package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/centreproc"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/webboard"
)

const decisionProviderHomes = "provider-homes"

type providerHomeControl struct {
	local  *centreproc.HomeRestart
	read   func(context.Context) (centreproc.HomeRestartState, error)
	decide func(context.Context, centreproc.HomeRestartDecision) (centreproc.HomeRestartState, error)
}

func (w *Workspace) UseLocalProviderHomes(homes *centreproc.HomeRestart) {
	w.mu.Lock()
	w.providerHomes.local = homes
	w.mu.Unlock()
}

func (b *HostBoard) UseLocalProviderHomes(homes *centreproc.HomeRestart) {
	b.workspace.UseLocalProviderHomes(homes)
}

func (w *Workspace) UseHostProviderHomes(
	read func(context.Context) (centreproc.HomeRestartState, error),
	decide func(context.Context, centreproc.HomeRestartDecision) (centreproc.HomeRestartState, error),
) {
	w.mu.Lock()
	w.providerHomes = providerHomeControl{read: read, decide: decide}
	w.mu.Unlock()
}

func (w *Workspace) providerHomeState() centreproc.HomeRestartState {
	w.mu.RLock()
	local, remote := w.providerHomes.local, w.remoteProviderHomes
	w.mu.RUnlock()
	if local != nil {
		return local.State()
	}
	return remote
}

func (w *Workspace) refreshProviderHomes(ctx context.Context) {
	w.mu.RLock()
	read := w.providerHomes.read
	w.mu.RUnlock()
	before := w.providerHomeState()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		if read != nil {
			probe, cancel := context.WithTimeout(ctx, time.Second)
			state, err := read(probe)
			cancel()
			if err == nil {
				w.mu.Lock()
				w.remoteProviderHomes = state
				w.mu.Unlock()
			}
		}
		after := w.providerHomeState()
		if before.Revision != after.Revision || before.Kept != after.Kept {
			w.requestRepaint()
		}
		before = after
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func providerHomeValue(value string) string {
	if value == "" {
		return "provider default"
	}
	return cleanBoard(redaction.MaskEmails(redaction.RedactAll(value)))
}

func providerHomeNotice(state centreproc.HomeRestartState) string {
	if !state.Kept || len(state.Changes) == 0 {
		return ""
	}
	current := make([]string, 0, len(state.Changes))
	for _, change := range state.Changes {
		current = append(current, change.Name+" "+providerHomeValue(change.Old))
	}
	return "Control centre keeps using " + strings.Join(current, " · ")
}

func providerHomeDecision(state centreproc.HomeRestartState) (v2Decision, bool) {
	if state.Revision == "" || state.Kept {
		return v2Decision{}, false
	}
	card := vm.Decision{
		Kind:    decisionProviderHomes,
		Title:   "Restart the control centre for the new provider homes?",
		Summary: "Restarting stops work this control centre is running.",
		Actions: fromYouActions("Restart control centre", "Keep current homes"),
	}
	for _, change := range state.Changes {
		card.Lines = append(card.Lines, vm.CardLine{
			Label: change.Name,
			Text:  fmt.Sprintf("Current %s → New %s", providerHomeValue(change.Old), providerHomeValue(change.New)),
		})
	}
	return v2Decision{kind: card.Kind, key: state.Revision, card: card}, true
}

func (w *Workspace) decideProviderHomes(ctx context.Context, revision string, restart bool) (string, error) {
	decision := centreproc.HomeRestartDecision{Revision: revision, Restart: restart}
	w.mu.RLock()
	control := w.providerHomes
	w.mu.RUnlock()
	if control.local != nil {
		if err := control.local.Decide(decision); err != nil {
			return "", err
		}
	} else if control.decide != nil {
		probe, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		state, err := control.decide(probe, decision)
		if err != nil {
			return "", err
		}
		w.mu.Lock()
		w.remoteProviderHomes = state
		w.mu.Unlock()
	} else {
		return "", errNoRuntime
	}
	if restart {
		return "Restarting the control centre with the new provider homes.", nil
	}
	return providerHomeNotice(w.providerHomeState()), nil
}

func (w *Workspace) keepProviderHomesFromWeb(revision string) webboard.Result {
	d, ok := providerHomeDecision(w.providerHomeState())
	if !ok || d.key != revision {
		return staleCard("The provider home choice changed. Look at the Board again.")
	}
	text, err := w.decideFromYou(w.workers.context(), d, false, "")
	if err != nil {
		return refused(err.Error())
	}
	return webboard.Result{Status: "done", Text: text}
}
