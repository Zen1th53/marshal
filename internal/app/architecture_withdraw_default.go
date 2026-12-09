//go:build governed

package app

import "context"

// withdrawRevisionOnClose: the governed edition has no Marshal-submitted
// project contract, so no revision waits for the owner's Accept.
func (s *MarshalService) withdrawRevisionOnClose(context.Context) (int64, error) { return 0, nil }
