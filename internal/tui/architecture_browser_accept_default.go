//go:build governed

package tui

import (
	"context"
	"encoding/json"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
)

// Community has no project-contract instruction, so the browser Accept needs
// no before-hook and is never blocked on a project summary.
func (w *Workspace) beforeBrowserAccept() func(context.Context, json.RawMessage) error { return nil }

func (w *Workspace) browserAcceptBlocked() func() string { return nil }

// startArchitectureReviewSession is always the model-drafted review here.
func (w *Workspace) startArchitectureReviewSession(ctx context.Context, rt *app.Runtime, provider, goal string) (*app.ArchitectureReviewSession, error) {
	if provider == "" {
		var err error
		_, provider, _, err = w.marshalService(ctx, "")
		if err != nil {
			return nil, err
		}
	}
	return rt.StartArchitectureReviewForSession(ctx, provider, goal, w.sessionID, w.architectureReviewHooks())
}

func (*Workspace) startManualContractReview(context.Context, *app.Runtime, string) (*app.ArchitectureReviewSession, error) {
	return nil, model.ErrUnavailable
}

func (*Workspace) architectureSessionCurrent(context.Context, *app.ArchitectureReviewSession) (bool, error) {
	return true, nil
}

// wakeMarshalAfterAccept does nothing here: Community's Marshal is told in its
// inbox only.
func (w *Workspace) wakeMarshalAfterAccept(bool) {}

// architectureSubmitted is always true here: Community has no project contract.
func (*Workspace) architectureSubmitted() bool { return true }

// applyOwnerAcceptedContract does nothing here: Community has no project
// contract; the browser Accept itself is the acceptance.
func (*Workspace) applyOwnerAcceptedContract(context.Context) (bool, error) { return false, nil }

// architectureMemoryChanged is never true here: Community has no project
// contract to re-base.
func architectureMemoryChanged(error) bool { return false }

func (*Workspace) acceptWithoutDiagram(ownerGate) error { return model.ErrUnavailable }
