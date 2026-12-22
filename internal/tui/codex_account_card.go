package tui

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// decisionCodexAccount asks whether to use another Codex account when the one
// in use has no limit left. Marshal never switches by itself.
const decisionCodexAccount = console.CodexAccountCard

// codexCardNow is the open question, from the host when this terminal is
// attached to one. It reads no socket: the host's card came with its last
// account reading.
func (w *Workspace) codexCardNow() *control.CodexCard {
	if w.hostCodexAccount == nil {
		return w.polling.CodexCard()
	}
	s := w.v2CardState()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.codexCard
}

func (w *Workspace) setHostCodexCard(card *control.CodexCard) {
	s := w.v2CardState()
	s.mu.Lock()
	changed := !reflect.DeepEqual(s.codexCard, card)
	s.codexCard = card
	s.mu.Unlock()
	if changed {
		w.requestRepaint()
	}
}

func (w *Workspace) codexAccountDecision(now time.Time) (v2Decision, bool) {
	card := w.codexCardNow()
	if card == nil {
		return v2Decision{}, false
	}
	var limits []vm.ProviderLimits
	w.usage.mu.Lock()
	quotas := w.usage.quotas
	w.usage.mu.Unlock()
	for _, q := range quotas {
		if q.Provider == "codex" {
			l := providerLimits("codex", q, true, now)
			l.Dispatch = q.Account == ""
			limits = append(limits, l)
		}
	}
	d := console.CodexAccountDecision(*card, vm.Accounts(limits, now), now)
	return v2Decision{kind: d.Kind, key: d.Revision, card: d}, true
}

// decideCodexAccount sends the owner's answer to the question that d showed.
// The first answer, here, on the Web or in another terminal, closes it
// everywhere.
func (w *Workspace) decideCodexAccount(ctx context.Context, d v2Decision, change bool) (string, error) {
	card := w.codexCardNow()
	if card == nil || console.CodexAccountRevision(*card) != d.key {
		return "", app.ErrCodexSwitchStale
	}
	answer := control.AnswerCodexCard{Card: card.ID, Candidate: card.Candidate.Label, Choice: control.CodexCardWait}
	text := "Marshal keeps the Codex account in use and waits for its reset."
	if change {
		answer.Choice = control.CodexCardSwitch
		text = "Codex work started from now on uses the other account."
	}
	settled := func(err error) (string, error) {
		if errors.Is(err, model.ErrConflict) {
			return "", app.ErrCodexSwitchStale
		}
		if err != nil {
			return "", err
		}
		return text, nil
	}
	if w.hostCodexAccount == nil {
		return settled(w.polling.AnswerCodexCard(answer))
	}
	host, ok := w.hostCodexAccount.(control.SessionClient)
	if !ok {
		return "", errNoRuntime
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := host.SessionOperation(probe, control.SessionCommand{RequestID: uuid.NewString(), Operation: answer})
	// The card as the host has it now, also when another screen was first.
	_, _ = w.readHostCodexAccount(ctx, "")
	return settled(err)
}
