//go:build !governed

package app

import (
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// A browser Accept can invalidate the required context of a review already in
// flight. Retry the hand-in once with fresh admission, only when the exact
// proposal that was pending or applying before the review becomes active.
func (s *MarshalService) reviewAutomatically(ctx context.Context, runID, taskID string, charge marshal.Charge, observe MarshalObserver) error {
	return s.retryAfterOwnerAccept(ctx, runID, observe, func() error {
		_, err := s.Review(ctx, runID, taskID, charge)
		return err
	})
}

// retryAfterOwnerAccept runs step (a review, or the final check) and, when
// its only failure is the project context changing under it because the owner
// accepted the architecture revision Marshal was waiting for, runs it once
// more on the fresh context. Any other context change stops as before.
func (s *MarshalService) retryAfterOwnerAccept(ctx context.Context, runID string, observe MarshalObserver, review func() error) error {
	if s.runtime == nil || s.runtime.store == nil {
		return review()
	}
	run, revision, err := s.load(ctx, runID)
	if err != nil || !deferArchitectureGate(run) {
		return review()
	}
	binding := s.runtime.ProjectContractBinding()
	pending, found, err := s.runtime.store.ReadPendingProjectContract(ctx, binding, "")
	if err != nil {
		return review()
	}
	digest := pending.Digest
	if !found {
		applying, accepted, readErr := s.runtime.store.ReadOwnerAcceptedProjectContract(ctx, binding)
		if readErr != nil || !accepted {
			return review()
		}
		digest = applying.Digest
	}

	err = review()
	if !errors.Is(err, projectcontext.ErrChanged) {
		return err
	}
	wait, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	published := false
	for wait.Err() == nil {
		// A pause, amendment or another intervening run change owns the
		// next step. A failed context check itself publishes no verdict.
		current, currentRevision, readErr := s.load(wait, runID)
		if readErr != nil || currentRevision != revision || s.pauseHolds(runID, current) {
			return err
		}
		accepted, acceptedErr := s.runtime.store.ReadAcceptedProjectContract(wait, binding)
		if acceptedErr == nil && accepted.Covers(digest) {
			if observe != nil && !published {
				current.ArchitectureProgress = marshal.ArchitectureContinuing
				observe(current)
			}
			if !published {
				s.noteArchitectureContinuing()
			}
			return review()
		}

		// Only a recorded owner Accept for this exact draft warrants
		// waiting for activation. An unrelated context change still stops.
		applying, found, readErr := s.runtime.store.ReadOwnerAcceptedProjectContract(wait, binding)
		if readErr != nil || !found || applying.Digest != digest {
			// Activation may have committed between the two reads.
			if active, activeErr := s.runtime.store.ReadAcceptedProjectContract(wait, binding); activeErr == nil && active.Covers(digest) {
				continue
			}
			return err
		}
		if !published {
			if observe != nil {
				current.ArchitectureProgress = marshal.ArchitectureContinuing
				observe(current)
			}
			s.noteArchitectureContinuing()
			published = true
		}
		poll, stop := context.WithTimeout(wait, 250*time.Millisecond)
		_, _ = s.waitRunChange(poll, runID, nil)
		stop()
		if wait.Err() == nil {
			if commandErr := s.runCommandSafePoint(ctx, runID); commandErr != nil {
				return commandErr
			}
		}
	}
	return err
}
