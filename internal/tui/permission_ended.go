package tui

import (
	"context"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/permission"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// endedRequestLine says what became of a request whose asker is gone.
func endedRequestLine(req permission.Request) string {
	if req.Kind == "network" {
		return "The network request for " + cleanBoard(req.Object) + " ended with the worker that asked. Nothing was allowed."
	}
	return "The request to use your " + cleanBoard(req.Object) + " sign-in was not answered in time and expired. Nothing was allowed; the step that asked did not start."
}

// retireEndedRequest takes a request nobody waits for any more off every list
// that shows it, so it never stands in front of a live one. It decides
// nothing for the owner beyond recording that the network request ended.
func (w *Workspace) retireEndedRequest(ctx context.Context, req permission.Request) {
	if req.Kind == "network" {
		_ = w.decidePermission(ctx, req, false, "expired run request")
	}
	if w.executionHost != nil {
		w.executionHost.ResolvePermission(req.Key())
	}
	w.permissions.mu.Lock()
	before := len(w.permissions.inbox)
	delete(w.permissions.outstanding, req.Key())
	w.permissions.inbox = slices.DeleteFunc(w.permissions.inbox, func(p permission.Request) bool { return p.Key() == req.Key() })
	removed := len(w.permissions.inbox) != before
	w.permissions.mu.Unlock()
	if removed || w.executionHost != nil {
		w.RecordActivity(endedRequestLine(req))
	}
	w.requestRepaint()
}

// runningStepAsks reports whether a running step waits for this very answer.
// Only such a request may be answered while a command runs: the command is
// what asked. It gives a use of a sign-in or an address to that step and
// changes nothing else; plans, deliveries and merges keep waiting.
func runningStepAsks(req permission.Request) bool {
	switch req.Kind {
	case "credential", "credential-bound", "network":
		return true
	}
	return false
}

// answerWaitsForOwner reports whether a running step waits for an answer now.
// The opening screen gives way to it: the request does not wait for the
// project check to finish.
func (w *Workspace) answerWaitsForOwner() bool {
	return slices.ContainsFunc(w.boardInboxItems(w.pendingInboxRequests(), time.Now()), func(it boardmodel.InboxItem) bool {
		return runningStepAsks(it.Request)
	})
}
