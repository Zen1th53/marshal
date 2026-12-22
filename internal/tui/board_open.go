package tui

import (
	"context"
	"time"
)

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
	if w.executionHost != nil {
		w.observeHostTasks()
	}
	w.recoverSurvivingWorkers(root)
	sweepCodexRules(root)
	w.startPermissionQueue()
	// The Marshal chat starts only after the launch check finished ready (or
	// ready with warnings): the protocol says the Marshal is started only once
	// the doctor passed. afterLaunchCheck runs this once then, immediately if
	// the check is already ready, and never while the project is blocked.
	// A new project's chat also waits for the work-mode choice, so it starts
	// briefed for the mode the owner picks (afterWorkModeChoice).
	w.afterLaunchCheck(func() { w.startChatAfterWorkModeChoice(root) })
}

// What follows belonged to a chat and workers in windows of their own. Files
// that still name it have their own change to come; the last one removes it.

// dockWait bounds one question to the terminal multiplexer.
const dockWait = 5 * time.Second

// chatTitleEvery is how often a chat window's title was held.
const chatTitleEvery = 2 * time.Second

// statusBar was the multiplexer's status line; the frame draws that row.
type statusBar struct{}

func (w *Workspace) startStatus(context.Context) {}
func (w *Workspace) endStatus()                  {}
func (w *Workspace) startDock(context.Context)   {}
func (w *Workspace) endDock()                    {}
func (w *Workspace) dockedChat() string          { return "" }
func (w *Workspace) armChatPopup(bool)           {}

// A pane needs no keys of its own: the Board reads the terminal itself.
func (w *Workspace) bindWorkspaceKeys(context.Context, string, string) error     { return nil }
func (w *Workspace) bindWorkspaceKeysBestEffort(context.Context, string, string) {}

func isPaneID(s string) bool { return len(s) > 1 && s[0] == '%' }

// paneStatus is a worker's own report of its state. A worker without a window
// reports through its session, so no pane has one.
type paneStatus struct{ State, Kind, Msg string }

type paneTap struct{}

func (w *Workspace) tapPane(context.Context, string) func() { return func() {} }
func (w *Workspace) paneStatusOf(string) (paneStatus, bool) { return paneStatus{}, false }

// laneLast is what a lane's last-action column shows for a reported status:
// the message, led by the state when the worker is not simply working.
func (s paneStatus) laneLast() string {
	head := s.State
	if head == "blocked" && s.Kind != "" {
		head += " (" + s.Kind + ")"
	}
	switch {
	case head == "" || head == "working":
		return s.Msg
	case s.Msg == "":
		return head
	default:
		return head + " · " + s.Msg
	}
}
