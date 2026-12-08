//go:build governed

package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func (*MarshalService) waitForDeliveryArchitecture(_ context.Context, _ string, _ marshal.Run, wait *architectureDeliveryWait, _ MarshalObserver) error {
	return wait
}

func (s *MarshalService) reviewAutomatically(ctx context.Context, runID, taskID string, charge marshal.Charge, _ MarshalObserver) error {
	_, err := s.Review(ctx, runID, taskID, charge)
	return err
}

func (*MarshalService) retryAfterOwnerAccept(_ context.Context, _ string, _ MarshalObserver, step func() error) error {
	return step()
}
