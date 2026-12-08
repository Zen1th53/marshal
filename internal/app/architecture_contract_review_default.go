//go:build governed

package app

import "context"

// Community has no project contract waiting for the owner: the review is
// always the model-drafted one.
func (r *Runtime) StartArchitectureReviewFromContract(context.Context, string, string, string, ArchitectureReviewHooks) (*ArchitectureReviewSession, bool, error) {
	return nil, false, nil
}

// AcceptedArchitecture reads the saved owner acceptance for display.
func (r *Runtime) AcceptedArchitecture(ctx context.Context) (int64, string) {
	status, digest, _ := r.acceptedSavedArchitecture(ctx)
	return status.Revision, digest
}

func (r *Runtime) StartAcceptedArchitectureReview(ctx context.Context, _, _ string, want string, hooks ArchitectureReviewHooks) (*ArchitectureReviewSession, error) {
	return r.startAcceptedSavedArchitecture(ctx, want, hooks)
}
