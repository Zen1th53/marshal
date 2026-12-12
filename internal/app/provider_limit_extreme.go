//go:build !governed

package app

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// providerLimitReason says why dispatch admission would refuse t's provider
// for a limit now ("" when it would not): the model group the task runs on has
// no limit left, that model is in a cooldown, the provider's own limit reads
// 0%, or its provider-wide cooldown holds. It asks the same predicate as the
// owner-worker refusal (workerLimitReason), judged on the model the launch
// names. It changes no run or task; like that refusal it may switch a Codex
// account's home (switchCodexHomeForDispatch) so the judgment reads the same
// limits admission reads.
func (s *MarshalService) providerLimitReason(ctx context.Context, run marshal.Run, t marshal.Task, now time.Time) string {
	model := usedModel(t.Worker, s.taskModel(ctx, run, t, now))
	return s.workerLimitReason(t.Worker, model, now)
}
