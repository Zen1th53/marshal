//go:build !governed

package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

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
		if err := s.runtime.draftDeliveryArchitecture(ctx, wait); err != nil {
			return fmt.Errorf("could not draft architecture revision %d: %w", wait.revision, err)
		}
	}
	binding := s.runtime.ProjectContractBinding()
	progress := ""
	for {
		accepted, err := s.runtime.store.ReadAcceptedProjectContract(ctx, binding)
		if err != nil && !errors.Is(err, projectcontext.ErrReviewPending) {
			return err
		}
		if accepted.Digest != "" && accepted.Digest != wait.previous {
			publish(marshal.ArchitectureContinuing)
			return nil
		}
		pending, found, err := s.runtime.store.ReadPendingProjectContract(ctx, binding, "")
		if err != nil {
			return err
		}
		text := marshal.ArchitectureContinuing
		if found {
			text = fmt.Sprintf("Review and Accept revision %d", pending.Revision)
		} else if _, applying, err := s.runtime.store.ReadOwnerAcceptedProjectContract(ctx, binding); err != nil {
			return err
		} else if !applying {
			// The active contract may have changed between the two reads.
			if _, digest := s.runtime.AcceptedArchitecture(ctx); digest != "" && digest != wait.previous {
				publish(marshal.ArchitectureContinuing)
				return nil
			}
			return errors.New("the architecture proposal is no longer available")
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
