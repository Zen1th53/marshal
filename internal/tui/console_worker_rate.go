package tui

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/store"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// A lane name can be reused, even for a retry of the same task.
type workerRateKey struct {
	run, task, worker, lane, result string
	attempt                         int
	started                         time.Time
}

type workerRates map[workerRateKey]float64

func (rates workerRates) forLane(b boardmodel.Board, run marshal.Run, l boardmodel.Lane) *float64 {
	if len(rates) == 0 {
		return nil
	}
	key, ok := finishedWorker(b, run, l)
	if !ok {
		return nil
	}
	rate, found := rates[key]
	if !found {
		return nil
	}
	return &rate
}

func finishedWorker(b boardmodel.Board, run marshal.Run, l boardmodel.Lane) (workerRateKey, bool) {
	if b.Stale || b.ManualReviewing[l.TaskID] || b.Run.ID == "" || l.Worker == "" || l.TaskID == "" ||
		l.State != boardmodel.LaneIdle || l.Heartbeat || l.Status != "" || l.Wait != "" || !l.Liveness.ModelWaitSince.IsZero() ||
		(l.Liveness.Process != "" && l.Liveness.Process != app.ProcessExited) {
		return workerRateKey{}, false
	}
	row, ok := taskRow(b, l.TaskID)
	if !ok || row.ResultCommit == "" || (row.State != boardmodel.TaskAccepted && row.State != boardmodel.TaskMerged) {
		return workerRateKey{}, false
	}
	// Tailed decisions can already describe a retry while the task snapshot
	// still shows the previous result.
eventsLoop:
	for i := len(b.Events) - 1; i >= 0; i-- {
		e := b.Events[i]
		if e.TaskID != l.TaskID || e.RunID != b.Run.ID {
			continue
		}
		switch e.Type {
		case events.EventTypeMarshalTaskMerged, events.EventTypeMarshalTaskAccepted:
			break eventsLoop
		case events.EventTypeMarshalTaskDispatched, events.EventTypeMarshalTaskReturned,
			events.EventTypeMarshalTaskReassigned, events.EventTypeMarshalTaskHandedIn,
			events.EventTypeMarshalTaskCancelled, events.EventTypeMarshalEscalated:
			return workerRateKey{}, false
		}
	}
	for _, t := range run.Tasks {
		if t.PlanTaskID != l.TaskID {
			continue
		}
		state, known := boardmodel.StateOf(t.State)
		if !known || state != row.State || t.Mode != marshal.Native || t.CarriedResult || t.ImportedResult != nil ||
			t.ResultCommit != row.ResultCommit || t.Worker != row.Worker || marshal.WorkerProviderID(t.Worker) != l.Provider {
			break
		}
		return workerRateKey{run: b.Run.ID, task: l.TaskID, worker: t.Worker, lane: l.Worker,
			result: t.ResultCommit, attempt: app.MarshalReviewAttempt(t), started: l.Started}, true
	}
	return workerRateKey{}, false
}

// readWorkerRates is for snapshot publication only. Keep just the measured
// figure, never the hand-in or observation text, on the panel.
func readWorkerRates(ctx context.Context, get func(context.Context, string, string, int) (store.MarshalRecord[marshal.HandIn], error), p *MarshalPanel) workerRates {
	if p == nil || p.RunID != p.Board.Run.ID || get == nil {
		return nil
	}
	var rates workerRates
	for _, l := range p.Board.Lanes {
		key, ok := finishedWorker(p.Board, p.run, l)
		if !ok {
			continue
		}
		// Native observations have no hand-in attempt number. Only the
		// exact store key binds one to this attempt. Never search backwards.
		h, err := get(ctx, key.run, key.task, key.attempt)
		if err != nil {
			continue
		}
		rate := measuredWorkerRate(key, h.Value)
		if rate == nil {
			continue
		}
		if rates == nil {
			rates = make(workerRates)
		}
		rates[key] = *rate
	}
	return rates
}

func measuredWorkerRate(key workerRateKey, h marshal.HandIn) *float64 {
	if h.Mode != marshal.Native || h.Worker != key.worker || h.ResultCommit != key.result ||
		h.Provider != marshal.WorkerProviderID(key.worker) || (h.Provider != "claude" && h.Provider != "agy") {
		return nil
	}
	// Approved checks occupy the tail, even if one has the same command.
	var raw string
	for _, r := range h.RuntimeObserved[:max(0, len(h.RuntimeObserved)-len(h.CheckResults))] {
		if r.Command != execution.NativeWorkerObservationCommand {
			continue
		}
		body, ok := strings.CutSuffix(r.Output, execution.ProviderObservationRecordSuffix)
		if raw != "" || r.ExitCode != 0 || r.Cut != "" || !ok || body == "" || len(body) > 4096 {
			return nil
		}
		raw = body
	}
	var o execution.ProviderObservation
	if raw == "" || json.Unmarshal([]byte(raw), &o) != nil || execution.ValidateProviderObservation(&o) != nil ||
		o.RunID != key.run || o.TaskID != key.task || o.Provider != h.Provider || o.Attempt != 0 || o.AttemptBasis != "" {
		return nil
	}
	// The native writer emits canonical typed JSON. Reject duplicates,
	// unknown fields and altered records just as the runtime reader does.
	canonical, err := json.Marshal(o)
	u := o.Usage
	if err != nil || string(canonical) != raw || !u.Reported || u.CompletionTokens == nil || u.ModelMs == nil {
		return nil
	}
	rate := float64(*u.CompletionTokens) * 1000 / float64(*u.ModelMs)
	if vm.RateFigure(&rate) == nil {
		return nil
	}
	return &rate
}
