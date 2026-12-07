package tui

import (
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/usage"
)

// Low-limit warnings. A provider's window (or one agy quota group) under
// lowLimitPercent left is one Activity note, once per window per reset
// period; a window at 0% while tasks still wait for that provider is one
// more note naming who can take them. Before a plan runs, one note says
// how much limit its providers have left. Everything here works on the last
// cached reading (board_usage.go): nothing is read on the paint path.

// lowLimitPercent is the percent left under which a window is low.
const lowLimitPercent = 20

// limitWarned is what was said about one window in its current period.
type limitWarned = app.LimitWarned

// windowName is a window label in plain words: "wk" is "weekly", so
// "Claude and GPT wk" reads "Claude and GPT weekly".
func windowName(label string) string {
	return app.QuotaWindowName(label)
}

// resetClock is when a window resets in the owner's words: the time of day
// when that is today ("14:32"), the date and the time on any other day
// ("Nov 26 09:32"), so a reset days away never reads as today's clock.
func resetClock(at, now time.Time) string {
	return app.QuotaResetClock(at, now)
}

// lowWindowText is one low window as the note and the vitals row say it:
// "agy Claude and GPT 5h: 12% left · resets 14:32". A stale reading is
// marked "~" as every other limit figure is.
func lowWindowText(q usage.Quota, win usage.Window, now time.Time) string {
	return app.QuotaLowWindowText(q, win, now)
}

// waitingTasks counts the run's tasks that wait to be dispatched to provider:
// queued, or back for rework.
// lowLimitNotes is the notes a reading calls for, given what was already said
// (warned, updated in place) and the run on the Board (nil for none).
func lowLimitNotes(qs []usage.Quota, b *boardmodel.Board, warned map[string]limitWarned, now time.Time) []string {
	waiting := waitingByProvider(b)
	return app.LowQuotaNotes(qs, waiting, warned, now)
}

func waitingByProvider(b *boardmodel.Board) map[string]int {
	waiting := map[string]int{}
	if b != nil {
		for _, task := range b.Tasks {
			if task.State == boardmodel.TaskQueued || task.State == boardmodel.TaskRework {
				if provider := providerOf(task.Worker); provider != "" {
					waiting[provider]++
				}
			}
		}
	}
	return waiting
}

// warnLowLimits writes the low-limit notes a new reading calls for.
func (w *Workspace) warnLowLimits(qs []usage.Quota, now time.Time) {
	var board *boardmodel.Board
	if p := w.marshalPanel(); p != nil {
		b := p.Board
		board = &b
	}
	var notes []string
	if w.polling != nil {
		var waiting map[string]int
		if board != nil {
			waiting = waitingByProvider(board)
		}
		notes = w.polling.LowQuotaNotes(qs, waiting, now)
	} else {
		w.usage.mu.Lock()
		if w.usage.warned == nil {
			w.usage.warned = map[string]limitWarned{}
		}
		notes = lowLimitNotes(qs, board, w.usage.warned, now)
		w.usage.mu.Unlock()
	}
	for _, n := range notes {
		w.addNote(n, false)
	}
}

// planProviders is the providers the run's unfinished tasks are assigned to,
// in the order they first appear.
func planProviders(b boardmodel.Board) []string {
	var out []string
	for _, t := range b.Tasks {
		if t.State == boardmodel.TaskMerged || t.State == boardmodel.TaskCancelled {
			continue
		}
		if p := providerOf(t.Worker); p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// planLimitText is the one-line limit check for a plan of tasks tasks on
// providers: "Limits: codex 19% weekly (resets 21 Nov), 45% 5h — this plan
// has 18 tasks. Below 20%: codex weekly." low reports whether any window is
// under lowLimitPercent. Each provider shows its two lowest windows and every
// low one; a low window says when it resets.
func planLimitText(qs []usage.Quota, providers []string, tasks int, now time.Time) (text string, low bool) {
	return app.PlanQuotaText(qs, providers, tasks, now)
}

// planStarting reports whether the run's plan is about to run: drafted or
// just approved, with tasks and none finished yet.
func planStarting(b boardmodel.Board) bool {
	if b.Run.ID == "" || b.Run.Total == 0 || b.Run.Done > 0 {
		return false
	}
	switch b.Run.State {
	case marshal.Drafting, marshal.Approved, marshal.Dispatching:
		return true
	}
	return false
}

// planLimits is the limit check for the run's plan on the last reading; ok is
// false before the first reading or when the plan names no provider.
func (w *Workspace) planLimits(p *MarshalPanel) (text string, low, ok bool) {
	if p == nil {
		return "", false, false
	}
	providers := planProviders(p.Board)
	qs, read := w.usageQuotas()
	if !read || len(providers) == 0 {
		return "", false, false
	}
	for _, provider := range providers {
		if !slices.ContainsFunc(qs, func(q usage.Quota) bool { return q.Provider == provider }) {
			return "", false, false
		}
	}
	text, low = planLimitText(qs, providers, p.Board.Run.Total, time.Now())
	return text, low, true
}

// notePlanLimits writes the plan's limit check to Activity once per plan,
// when the plan is about to run and the limits have been read.
func (w *Workspace) notePlanLimits(p *MarshalPanel) {
	if p == nil || !planStarting(p.Board) {
		return
	}
	key := p.Board.Run.ID + ":" + p.Board.PlanID
	done := false
	if w.polling != nil {
		done = w.polling.PlanNoted(key)
	} else {
		w.usage.mu.Lock()
		done = w.usage.planNoted[key]
		w.usage.mu.Unlock()
	}
	if done {
		return
	}
	text, _, ok := w.planLimits(p)
	if !ok {
		return
	}
	if w.polling != nil {
		done = !w.polling.MarkPlanNoted(key)
	} else {
		w.usage.mu.Lock()
		if w.usage.planNoted == nil {
			w.usage.planNoted = map[string]bool{}
		}
		done = w.usage.planNoted[key]
		w.usage.planNoted[key] = true
		w.usage.mu.Unlock()
	}
	if !done {
		w.addNote(text, false)
	}
}
