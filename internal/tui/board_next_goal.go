package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// A new goal is the Board's context from the moment the owner states it,
// not only once it starts building. The first sign of it is the Marshal's
// requirements card for it (or the confirmed goal itself, when it is written
// without a card). From then on the run that closed before it is history:
// its "what next?" card, its unanswered question, its finished counts on Now and
// the DONE header go away everywhere (the terminal Board, o, the Inbox, the
// Web Home), and the Board shows the new goal's stage. The closed run stays
// in Activity and in the run history.

// nextGoalMark is a new goal given after the run afterRun closed.
type nextGoalMark struct {
	at       time.Time
	afterRun string
}

// closedRunNow is the run the Board shows as closed now: the published
// panel when it is closed, else the stored last finished run; "" for none.
func (w *Workspace) closedRunNow() string {
	w.mu.RLock()
	p := w.state.Marshal
	w.mu.RUnlock()
	if p != nil {
		if p.State == marshal.Closed || p.run.State == marshal.Closed {
			return p.RunID
		}
		return ""
	}
	if last := w.lastRun.Load(); last != nil && last.panel != nil {
		return last.panel.RunID
	}
	return ""
}

// noteNextGoal records that the owner gave a new goal after the closed run
// on the Board, and retires that run's decisions: its "what next?" card and
// an unanswered question the Marshal asked before the new goal. It does
// nothing while a run is open or when no run has closed yet.
func (w *Workspace) noteNextGoal(now time.Time) {
	run := w.closedRunNow()
	if run == "" {
		return
	}
	if cur := w.nextGoalMark(); cur == nil || cur.afterRun != run {
		mark := &nextGoalMark{at: now, afterRun: run}
		w.nextGoal.Store(mark)
		w.saveNextGoal(mark)
	}
	if w.currentNext() != nil {
		w.clearNext()
	}
	if a := w.currentAsk(); a != nil && a.At.Before(now) && !a.answerPending() {
		w.clearAsk()
	}
	w.requestRepaint()
}

// closedRunRetired reports whether p is a closed run a later goal took
// over from: the Board shows the new goal instead of it.
func (w *Workspace) closedRunRetired(p *MarshalPanel) bool {
	if p == nil || p.RunID == "" || p.State != marshal.Closed && p.run.State != marshal.Closed {
		return false
	}
	mark := w.nextGoalMark()
	return mark != nil && mark.afterRun == p.RunID
}

// nextGoalStarted reports whether a goal given after the last closed run
// is under way: requirements, architecture or planning, no run yet.
func (w *Workspace) nextGoalStarted() bool {
	mark := w.nextGoalMark()
	return mark != nil && mark.afterRun != "" && mark.afterRun == w.closedRunNow()
}

// goalReplaced reports whether next is another goal than prev: the owner
// stated a new one (a later revision of the active goal with other words).
func goalReplaced(prev, next model.GoalContract) bool {
	if prev.ID == "" || next.ID == "" {
		return false
	}
	text := func(g model.GoalContract) string {
		return strings.Join(strings.Fields(firstNonEmpty(g.DesiredOutcome, g.OriginalRequest)), " ")
	}
	return text(prev) != "" && text(prev) != text(next)
}

// nextGoalFile keeps the mark across a restart: a Marshal restarted while
// the next goal's requirements are drafted does not bring the closed run's
// "What next?" back.
const nextGoalFile = "next-goal.json"

type nextGoalSaved struct {
	AfterRun string    `json:"after_run"`
	At       time.Time `json:"at"`
}

func (w *Workspace) nextGoalPath() string {
	if w == nil || w.runtime == nil || w.runtime.ProjectRoot() == "" {
		return ""
	}
	return filepath.Join(w.runtime.ProjectRoot(), statepath.DirName, nextGoalFile)
}

// nextGoalMark is the mark in memory, read once from disk after a restart.
func (w *Workspace) nextGoalMark() *nextGoalMark {
	if mark := w.nextGoal.Load(); mark != nil {
		return mark
	}
	if !w.nextGoalRead.CompareAndSwap(false, true) {
		return w.nextGoal.Load()
	}
	path := w.nextGoalPath()
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var saved nextGoalSaved
	if json.Unmarshal(data, &saved) != nil || saved.AfterRun == "" {
		return nil
	}
	mark := &nextGoalMark{at: saved.At, afterRun: saved.AfterRun}
	w.nextGoal.CompareAndSwap(nil, mark)
	return w.nextGoal.Load()
}

// saveNextGoal writes the mark (temp file, then rename). A failure only
// loses it across a restart, so it is logged, not shown.
func (w *Workspace) saveNextGoal(mark *nextGoalMark) {
	path := w.nextGoalPath()
	if path == "" {
		return
	}
	data, _ := json.Marshal(nextGoalSaved{AfterRun: mark.afterRun, At: mark.at.UTC()})
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.logTUIError("save the next-goal mark", err)
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		w.logTUIError("save the next-goal mark", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		w.logTUIError("save the next-goal mark", err)
	}
}
