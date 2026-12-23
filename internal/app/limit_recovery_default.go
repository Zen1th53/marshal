//go:build governed

package app

import (
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// This edition keeps its out-of-limit pause an owner card: moving a task to
// another provider is the owner's choice here (/marshal reassign, or the
// card's Enter), and a provider-limit pause escalates its task, which only
// the owner retries. Nothing here recovers by itself.

// limitPauseUntil: this edition records no reset time on its limit pause.
func limitPauseUntil(error, time.Time) time.Time { return time.Time{} }

// reviewLimitPause is false: a review no provider can take keeps its own card.
func (s *MarshalService) reviewLimitPause(marshal.Run, *marshal.Pause, error) bool { return false }

// LimitPauseRecoverable is false: the owner decides every limit pause here.
func LimitPauseRecoverable(marshal.Run, int) bool { return false }

// RecoversLimitPause is false: no run's limit pause is recovered by the host.
func (h *ExecutionHost) RecoversLimitPause(string, marshal.Run) bool { return false }

func (h *ExecutionHost) startLimitRecovery() {}
