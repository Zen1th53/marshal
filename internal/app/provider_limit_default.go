//go:build governed

package app

import (
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// providerLimitReason says why dispatch admission would refuse t's provider
// for a limit now ("" when it would not). This edition keeps its quota pause
// and has no per-model limits at dispatch: only the provider's own cooldown
// counts.
func (s *MarshalService) providerLimitReason(_ context.Context, _ marshal.Run, t marshal.Task, now time.Time) string {
	if reason, cooling := providerHealth.Cooling(t.Worker, now); cooling {
		if reason == "" {
			reason = "provider limit"
		}
		return "reached its limit (" + plainCheckCause(errors.New(reason)) + ")"
	}
	return ""
}
