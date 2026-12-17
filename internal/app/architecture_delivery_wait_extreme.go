//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

// ArchitectureApplyingAccept is the progress shown while the owner's Accept
// is recorded but not applied yet.
const ArchitectureApplyingAccept = "Applying your Accept"

func (s *MarshalService) waitForDeliveryArchitecture(ctx context.Context, runID string, run marshal.Run, wait *architectureDeliveryWait, observe MarshalObserver) error {
	publish := func(progress string) {
		if observe != nil {
			snapshot := run
			snapshot.ArchitectureProgress = progress
			observe(snapshot)
		}
	}
	if wait.head != "" {
		publish(fmt.Sprintf("Drafting revision %d", wait.revision))
		if err := maskProviderError(s.runtime.draftDeliveryArchitecture(ctx, wait)); err != nil {
			return &DeliveryStopError{
				Reason: fmt.Sprintf("Marshal could not draft architecture revision %d for the integrated code: %s.", wait.revision, strings.TrimSuffix(strings.Join(strings.Fields(err.Error()), " "), ".")),
				Next:   "Press Enter to check delivery again, or open Architecture in the Web Board.",
				Cause:  err,
			}
		}
	}
	binding := s.runtime.ProjectContractBinding()
	// While a revision waits for the owner's Accept, /marshal close can tell
	// that wait apart from work in progress.
	defer s.setOwnerWait(runID, OwnerWait{})
	progress := ""
	redrafted := false
	for {
		accepted, err := s.runtime.store.ReadAcceptedProjectContract(ctx, binding)
		if err != nil && !errors.Is(err, projectcontext.ErrReviewPending) {
			return err
		}
		if accepted.Digest != "" && accepted.Digest != wait.previous {
			publish(marshal.ArchitectureContinuing)
			s.noteArchitectureContinuing()
			return nil
		}
		pending, found, err := s.runtime.store.ReadPendingProjectContract(ctx, binding, "")
		if err != nil {
			return err
		}
		text := marshal.ArchitectureContinuing
		if found {
			text = fmt.Sprintf("%s%d", marshal.ArchitectureAcceptProgress, pending.Revision)
			s.setOwnerWait(runID, OwnerWait{Kind: "architecture", Revision: pending.Revision})
		} else if _, applying, err := s.runtime.store.ReadOwnerAcceptedProjectContract(ctx, binding); err != nil {
			return err
		} else if !applying {
			// The active contract may have changed between the two reads.
			if _, digest := s.runtime.AcceptedArchitecture(ctx); digest != "" && digest != wait.previous {
				publish(marshal.ArchitectureContinuing)
				s.noteArchitectureContinuing()
				return nil
			}
			// The revision was withdrawn without the owner's decision. A
			// revision Marshal drafted from the unchanged integrated code is
			// offered once more, as the same contract, so the page the owner
			// has open stays acceptable.
			if wait.head != "" && !redrafted {
				redrafted = true
				if err := s.runtime.draftDeliveryArchitecture(ctx, wait); err == nil {
					if _, found, err := s.runtime.store.ReadPendingProjectContract(ctx, binding, ""); err == nil && found {
						continue
					}
				}
			}
			return architectureWithdrawnStop(wait.revision)
		} else {
			// The owner accepted and the Accept has not applied yet: apply
			// it now. A memory change that alters the revision offers a
			// fresh revision, which the next pass shows for review. Only an
			// applied Accept reads as "accepted · continuing".
			applied, applyErr := s.runtime.ApplyOwnerAcceptedProjectContract(ctx)
			if applied || errors.Is(applyErr, store.ErrArchitectureMemoryChanged) {
				continue
			}
			text = ArchitectureApplyingAccept
		}
		if !found {
			s.setOwnerWait(runID, OwnerWait{})
		}
		if text != progress {
			publish(text)
			progress = text
		}
		// Release the run writer while waiting. Run commands still take
		// effect, and an unrelated stop owns the run if one intervenes.
		poll, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		_, err = s.waitRunChange(poll, runID, nil)
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		if err := s.runCommandSafePoint(ctx, runID); err != nil {
			return err
		}
		current, _, err := s.load(ctx, runID)
		if err != nil {
			return err
		}
		if current.State != marshal.Verifying || current.PlanID != run.PlanID || current.PlanVersion != run.PlanVersion {
			return nil
		}
	}
}

// architectureWithdrawnStop is the stop when the revision that delivery
// waits for left the review without the owner's decision and could not be
// offered again. It says what happened; the run is kept as it is.
func architectureWithdrawnStop(revision int64) error {
	return &DeliveryStopError{
		Reason: fmt.Sprintf("Architecture revision %d was withdrawn before you accepted it.", revision),
		Next:   "Press Enter to check delivery again: Marshal drafts the revision again from the integrated code.",
		Cause:  errors.New("the architecture proposal is no longer available"),
	}
}

// draftDeliveryArchitecture admits a proposal bound to the integrated commit.
// The store's regular browser acceptance and activation checks still apply.
func (r *Runtime) draftDeliveryArchitecture(ctx context.Context, wait *architectureDeliveryWait) error {
	if err := r.store.InitMCPProposals(ctx); err != nil {
		return err
	}
	if _, found, err := r.store.ReadPendingProjectContract(ctx, r.ProjectContractBinding(), ""); err != nil || found {
		return err
	}
	if r.ArchitectureRevisionCommit(ctx) != wait.head {
		return projectcontext.Changed("architecture revision source")
	}
	var registered bool
	var err error
	if wait.previous == "" {
		var draft StructureDraft
		draft, _, _, err = r.admitStructureDraft(ctx, MCPLaunch{ID: StructureLaunch, Owner: StructureLaunch, Provider: StructureLaunch}, wait.head)
		registered = draft.Registered
	} else {
		var draft GeneratedRevision
		draft, _, _, err = r.admitGeneratedRevision(ctx, MCPLaunch{ID: SyncLaunch, Owner: SyncLaunch, Provider: SyncLaunch}, nil, wait)
		registered = draft.Registered
		if err == nil && len(draft.Problems) > 0 {
			return fmt.Errorf("the generated proposal needs corrections: %s", draft.Problems)
		}
	}
	if err != nil || registered {
		return err
	}
	_, digest := r.AcceptedArchitecture(ctx)
	if _, found, err := r.store.ReadPendingProjectContract(ctx, r.ProjectContractBinding(), ""); err != nil || found || digest != wait.previous {
		return err
	}
	return errors.New("the integrated code did not produce a reviewable proposal")
}
