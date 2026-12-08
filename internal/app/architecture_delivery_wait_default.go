//go:build governed

package app

import (
	"context"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func (*MarshalService) waitForDeliveryArchitecture(_ context.Context, _ string, _ marshal.Run, wait *architectureDeliveryWait, _ MarshalObserver) error {
	return wait
}
