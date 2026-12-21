package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// architectureShortfall is one obligation the final architecture check did
// not assess PASS: what it is in plain words and the checker's reason.
type architectureShortfall struct {
	What, Status, Reason string
}

// architectureNotAcceptedError is a final check whose independent
// architecture review ran and did not accept the integrated result. It is a
// verdict about the code, not a binding problem: a plain retry checks the
// same result again. It still unwraps to ErrReviewPending, so every gate that
// refused on the old error keeps refusing.
type architectureNotAcceptedError struct {
	Outcome       string
	ReceiptID     string
	Head          string
	Shortfalls    []architectureShortfall
	ChecksSkipped bool
}

// architectureNotAcceptedNext is what the owner does about it.
const architectureNotAcceptedNext = "Fix the code for these points, or, if a rule is wrong, change it in the architecture on the Web Board and accept it; press Enter only to check the same result again."

func (e *architectureNotAcceptedError) Error() string {
	return fmt.Sprintf("%s: architecture compatibility review outcome %q; every contract obligation must be assessed PASS", projectcontext.ErrReviewPending.Error(), e.Outcome)
}

func (e *architectureNotAcceptedError) Unwrap() error { return projectcontext.ErrReviewPending }

// StopReason says which obligations were not accepted and why.
func (e *architectureNotAcceptedError) StopReason() (string, string) {
	var reason strings.Builder
	checks := "The integrated checks passed."
	if e.ChecksSkipped {
		checks = skippedFinalTests
	}
	reason.WriteString(marshal.VerificationNotAccepted + " " + checks + " The independent architecture review withheld delivery.")
	for _, point := range e.points() {
		reason.WriteString(" " + point)
	}
	return reason.String(), architectureNotAcceptedNext
}

func (e *architectureNotAcceptedError) points() []string {
	var points []string
	for _, s := range e.Shortfalls {
		why := strings.TrimRight(strings.Join(strings.Fields(s.Reason), " "), ".")
		if why == "" {
			why = "the independent check could not confirm it"
		}
		if s.Status == "N/A" {
			points = append(points, fmt.Sprintf("Not accepted: %s — N/A. %s.", s.What, why))
			continue
		}
		points = append(points, fmt.Sprintf("Not accepted: %s — %s.", s.What, why))
	}
	return points
}

func (e *architectureNotAcceptedError) bindPause(p *marshal.Pause) {
	p.RefusedPoints, p.RefusedHead = e.points(), e.Head
	if e.hasNA() {
		p.ArchitectureNAReview = e.ReceiptID
	}
}

func (e *architectureNotAcceptedError) hasNA() bool {
	return slices.ContainsFunc(e.Shortfalls, func(s architectureShortfall) bool { return s.Status == "N/A" })
}

// AcceptArchitectureNA records the owner's decision on the N/A assessments
// in the exact paused review. The compatibility receipt and pause stay in force.
func (s *MarshalService) AcceptArchitectureNA(ctx context.Context, runID, receiptID, origin string) (marshal.Run, error) {
	owner, ok := auth.LocalFromContext(ctx)
	if s == nil || s.runtime == nil || !ok || ctx.Value(localControlKey{}) != s.runtime ||
		owner.ProjectID() != s.runtime.ProjectIdentity() || !s.runtime.IsLifecycleOwner() {
		return marshal.Run{}, model.ErrUnauthorized
	}
	if origin != "terminal" && origin != "web" {
		return marshal.Run{}, errors.New("unknown owner action origin")
	}
	writer := s.runWriter(runID)
	if !writer.mu.TryLock() {
		return marshal.Run{}, errors.New("a run operation is still in progress")
	}
	defer writer.mu.Unlock()
	run, revision, err := s.load(ctx, runID)
	if err != nil {
		return marshal.Run{}, err
	}
	p := run.Pause
	if run.State != marshal.AwaitingUser || p == nil || p.Code != marshal.CodeVerificationFailed ||
		receiptID == "" || p.ArchitectureNAReview != receiptID {
		return marshal.Run{}, errors.New("the architecture review on this card changed")
	}
	if p.ArchitectureNAAccepted {
		return run, nil
	}
	event, err := s.decisionEvent(runID, "", events.EventTypeMarshalArchitectureNAAccepted, map[string]any{
		"actor": owner.ID(), "origin": origin, "receipt_id": receiptID, "pause_id": p.NoticeID,
	})
	if err != nil {
		return marshal.Run{}, err
	}
	p.ArchitectureNAAccepted = true
	if err := s.saveWithDecision(ctx, runID, run, revision, &event); err != nil {
		return marshal.Run{}, err
	}
	return run, nil
}

// architectureObligationText names one architecture-review obligation in the
// owner's words, using the accepted contract the review was bound to.
func architectureObligationText(c projectcontext.Contract, id string) string {
	kind, rest, _ := strings.Cut(id, ":")
	index := func(list []string) (string, bool) {
		n, err := strconv.Atoi(rest)
		if err != nil || n < 0 || n >= len(list) {
			return "", false
		}
		return list[n], true
	}
	switch kind {
	case "invariant":
		if text, ok := index(c.Invariants); ok {
			return "the architecture rule \"" + projectcontext.ProjectInvariant(text) + "\""
		}
	case "prohibited":
		if text, ok := index(c.ProhibitedChanges); ok {
			return "the prohibited change \"" + text + "\""
		}
	case "component":
		return "the component " + rest
	case "memory":
		return "the confirmed memory record " + rest
	case "task":
		return "the task " + rest
	case "purpose":
		return "the project's purpose"
	case "goal":
		return "the goal (" + rest + ")"
	}
	return id
}
