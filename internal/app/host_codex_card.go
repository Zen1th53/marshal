package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

func init() {
	registerSessionOperation(func(_ context.Context, h *ExecutionHost, _ control.SessionCommand, op control.AnswerCodexCard) (control.SessionReply, error) {
		return control.SessionReply{}, h.runtime.pollingService.Load().AnswerCodexCard(op)
	})
}

// CodexAccountRef names a Codex account on the wire by its label. A label can
// start with "~", which a control.Ref may not, so it cannot be sent as it is.
// The reference is only compared, never shown: a person reads the account's
// name from its limits.
func CodexAccountRef(label string) control.Ref {
	if rest, ok := strings.CutPrefix(label, "~/"); ok {
		label = "home:" + rest
	}
	if ref := control.Ref(label); ref.Valid() {
		return ref
	}
	return control.Ref(fmt.Sprintf("home:%x", sha256.Sum256([]byte(label))))
}

// CodexCard is the open question about a used-up Codex account as every
// surface shows it, nil when there is none. The governed edition never asks.
func (s *PollingService) CodexCard() *control.CodexCard {
	if s == nil {
		return nil
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	return s.codexCardLocked()
}

func (s *PollingService) codexCardLocked() *control.CodexCard {
	s.refreshCodexCardLocked(s.now())
	if s.codexCard == nil {
		return nil
	}
	c := s.codexCard.CodexSwitchCard
	account := func(a CodexSwitchAccount) control.CodexCardAccount {
		left := a.Left
		return control.CodexCardAccount{Label: CodexAccountRef(a.Label), Plan: a.Plan, Left: &left}
	}
	return &control.CodexCard{ID: control.Ref(c.ID), Account: account(c.Account), Candidate: account(c.Candidate),
		Model: c.Model, ResetsAt: c.ResetsAt, OpenedAt: c.OpenedAt}
}

// AnswerCodexCard carries out the owner's answer to the card and the account
// it showed. The first answer closes the card on every surface; a later one,
// or one to a card that has changed, is a model.ErrConflict and does nothing.
// Only the owner's own key or click may lead here.
func (s *PollingService) AnswerCodexCard(op control.AnswerCodexCard) error {
	if s == nil {
		return fmt.Errorf("%w: this Marshal does not read the Codex limits", model.ErrUnavailable)
	}
	if err := op.Validate(); err != nil {
		return err
	}
	card, open := s.CodexSwitchCard()
	if !open || control.Ref(card.ID) != op.Card || CodexAccountRef(card.Candidate.Label) != op.Candidate {
		return codexCardConflict()
	}
	// It looks at the card again under its lock, so an answer that came in
	// between is refused there.
	_, err := s.AnswerCodexSwitch(card.ID, card.Candidate.Label, CodexSwitchChoice(op.Choice))
	if errors.Is(err, ErrCodexSwitchStale) {
		return codexCardConflict()
	}
	return err
}

func codexCardConflict() error { return fmt.Errorf("%w: %w", model.ErrConflict, ErrCodexSwitchStale) }
