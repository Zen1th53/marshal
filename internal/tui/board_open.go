package tui

import (
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// stateFolderRefusedNote says why nothing starts on a state folder that is not
// this project's own.
const stateFolderRefusedNote = "Marshal can't use this folder's state directory. Run marshal doctor in a terminal to see why."

// InitTmux is OpenBoard under its old name, for the one caller that still uses
// it. That caller's change removes it.
func (w *Workspace) InitTmux(root string) { w.OpenBoard(root) }

// OpenBoard starts what belongs to an open Board of the project at root: the
// workers that still run are found again, the owner's decisions are queued,
// and the Marshal chat starts once the launch check is ready. It does this
// once for a workspace; root "" is the workspace's own project.
func (w *Workspace) OpenBoard(root string) {
	if w.dock.opened.Swap(true) {
		return
	}
	if root == "" {
		root = w.providerRoot()
	}
	if err := statepath.Validate(root); err != nil {
		w.RecordActivity(stateFolderRefusedNote)
		return
	}
	if w.executionHost != nil {
		w.observeHostTasks()
	}
	w.recoverSurvivingWorkers(root)
	sweepCodexRules(root)
	app.SweepAgyGuard(root)
	w.startPermissionQueue()
	// The Marshal chat starts only after the launch check finished ready (or
	// ready with warnings): the protocol says the Marshal is started only once
	// the doctor passed. afterLaunchCheck runs this once then, immediately if
	// the check is already ready, and never while the project is blocked.
	// A new project's chat also waits for the work-mode choice, so it starts
	// briefed for the mode the owner picks (afterWorkModeChoice).
	w.afterLaunchCheck(func() { w.startChatAfterWorkModeChoice(root) })
}
