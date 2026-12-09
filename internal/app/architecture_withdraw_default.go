//go:build governed

package app

import "context"

// withdrawRevisionOnClose: the governed edition has no Marshal-submitted
// project contract, so no revision waits for the owner's Accept.
func (s *MarshalService) withdrawRevisionOnClose(context.Context) (int64, error) { return 0, nil }

// WithdrawnReviewNote: no Marshal-submitted revision is ever withdrawn here.
func (r *Runtime) WithdrawnReviewNote(context.Context, string, int64, string) (string, error) {
	return "", nil
}
