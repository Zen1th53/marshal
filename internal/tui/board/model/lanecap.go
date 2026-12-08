package model

import "github.com/Zen1th53/marshal/internal/marshal"

// laneCap is the most lanes a run with these settings dispatches at once,
// when the approved plan allows parallel tasks.
func laneCap(s marshal.Settings) int {
	_, cap := marshal.EffectiveWorkerLimits(s)
	return cap
}
