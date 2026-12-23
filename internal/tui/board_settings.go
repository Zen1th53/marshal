package tui

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// boardSettings is the last settings observation for the attached project,
// protected by the workspace lock. Its generation discards reads superseded
// by an applied setting or a change of authority.
type boardSettings struct {
	workMode       string
	modeRevision   int64 // last published choice for this attachment
	deliveryBranch string
	chooseWorkMode bool
	conformance    boardConformance
	generation     uint64
}

type boardConformance struct {
	planID  string
	version int64
	mode    marshal.ConformancePolicy
	locked  bool
}

// boardWorkModeChosen reads the same cached choice used to paint Home.
func (w *Workspace) boardWorkModeChosen() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return !w.boardSettings.chooseWorkMode
}

func (w *Workspace) resetBoardSettingsLocked() {
	w.boardSettings = boardSettings{generation: w.boardSettings.generation + 1}
	w.manualModeSeen.Store(false)
	w.chatBinding.mu.Lock()
	w.chatBinding.modeReady = nil
	w.chatBinding.mu.Unlock()
}

func (w *Workspace) refreshBoardSettings(parent context.Context) {
	w.mu.RLock()
	rt, old, panel := w.runtime, w.boardSettings, w.state.Marshal
	w.mu.RUnlock()
	next := old
	ctx, cancel := context.WithTimeout(parent, 250*time.Millisecond)
	defer cancel()
	if rt != nil {
		st, project := rt.Store(), rt.ProjectID()
		if record, err := st.Project(ctx); err == nil {
			next.deliveryBranch = record.DefaultBranch
		}
		// Read the choice first so a concurrently committed mode cannot
		// be replaced with the default after the choice has been recorded.
		pending, err := st.ProjectNeedsWorkModeChoice(ctx, project)
		if err == nil {
			if record, err := st.GetMarshalSettings(ctx, project); err == nil {
				next.workMode = string(record.Value.EffectiveWorkMode())
				next.chooseWorkMode = pending && record.Revision == 0
			}
		}
	}
	if rt != nil && rt.Marshal() != nil && panel != nil && panel.run.State != marshal.Closed && ctx.Err() == nil {
		mode, locked := rt.Marshal().EffectiveConformancePolicy(ctx, panel.run)
		next.conformance = boardConformance{planID: panel.run.PlanID, version: panel.run.PlanVersion, mode: mode, locked: locked}
	}
	w.mu.Lock()
	changed := old == w.boardSettings && next != old
	if changed {
		w.boardSettings = next
		w.manualModeSeen.Store(next.workMode == string(marshal.WorkModeManual))
	}
	w.mu.Unlock()
	if !changed {
		return
	}
	// The Web Board keeps its frame until something says that it is old.
	w.requestRepaint()
	if old.workMode != "" && (old.workMode != next.workMode || old.chooseWorkMode && !next.chooseWorkMode) {
		w.followWorkMode(parent, next.workMode, old.workMode != next.workMode)
	}
}

// followWorkMode takes over a work mode that another process saved, for example
// a terminal attached to this host. The conversation belongs to the host, so it
// is started or briefed here and not in that terminal. A change made in this
// process has the same record and is followed once. The first saved setting of
// any kind also ends the wait for a choice: then the mode is the same, a chat
// that runs goes on, and one that waited starts.
func (w *Workspace) followWorkMode(ctx context.Context, mode string, changed bool) {
	if w.executionHost == nil || w.store == nil {
		return
	}
	if changes, err := w.store.MarshalSettingsChanges(ctx, w.runtime.ProjectID()); err == nil {
		for _, c := range changes {
			if c.Key == "work-mode" {
				if c.New == mode {
					w.publishSettingChange(c)
					return
				}
				break
			}
		}
	}
	if changed {
		w.workModeChanged(mode)
		return
	}
	w.startBackground(context.Background(), func(context.Context) { w.releaseWorkModeHold() })
}
