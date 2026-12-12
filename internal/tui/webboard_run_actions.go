package tui

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// Delivery and amendment denial bind the revision of the displayed run.
var webRunOps = []string{"run/close", "run/amend.deny"}

func webRunOp(op string) bool { return slices.Contains(webRunOps, op) }

// webWorkOp is any op entering a run writer rather than the settings writer.
func webWorkOp(op string) bool {
	return webboard.IsManualOp(op) || strings.HasPrefix(op, "task/") || strings.HasPrefix(op, "lane/") || strings.HasPrefix(op, "run/")
}

func webRunBinding(run marshal.Run, extra string) string {
	raw, _ := json.Marshal(struct {
		Plan    string
		Version int64
		Scope   string
		Extra   string
	}{run.PlanID, run.PlanVersion, run.ApprovalScopeDigest, extra})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// webRunCapabilities lists the run-wide ops the current run takes now.
func (w *Workspace) webRunCapabilities(service *app.MarshalService, run marshal.Run, runID string, revision int64) []webboard.SettingCapability {
	m := w.marshalSession()
	m.mu.Lock()
	pending, amended := m.pending != nil, m.amended
	m.mu.Unlock()
	target := webboard.Target{Kind: "run", ID: runID}
	add := func(caps []webboard.SettingCapability, op string, rev int64, binding string) []webboard.SettingCapability {
		return append(caps, webboard.SettingCapability{Op: op, Target: target, RunID: runID, Revision: rev, AttemptID: binding})
	}
	var caps []webboard.SettingCapability
	hostIdle := false
	if w.executionClient != nil {
		snapshot, err := w.executionClient.Snapshot(w.workers.context(), control.MarshalExecution{ID: runID})
		if err != nil {
			return nil
		}
		hostIdle = !snapshot.MarshalExecution.Running
		if review := snapshot.MarshalExecution.PendingAmendment; review != nil {
			if snapshot.MarshalExecution.Running {
				return nil
			}
			// Durable reviews do not depend on terminal-local amendment flags.
			return add(nil, "run/amend.deny", review.CurrentRevision, "host-amend:"+review.Digest)
		}
	}
	if run.State == marshal.Closed || run.State == marshal.Drafting {
		return nil
	}
	if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual && w.executionClient != nil && hostIdle && run.State == marshal.Verifying && run.CommandFence == "" && run.Operation == nil && run.Pause == nil && !pending && !amended {
		merged := len(run.Tasks) > 0
		for _, task := range run.Tasks {
			merged = merged && task.State == marshal.Merged
		}
		if merged {
			caps = add(caps, "run/close", revision, webRunBinding(run, "close"))
		}
	}
	if amended {
		caps = add(caps, "run/amend.deny", revision, webRunBinding(run, "amend"))
	}
	return caps
}

// webRunCommand rechecks the admitted binding against the run now, records
// the start in the journal and returns the effect to run after the commit.
func (w *Workspace) webRunCommand(i store.WebIntent, _ webboard.SettingPayload, service *app.MarshalService, authority *runtimeControlAuthority) (func() webboard.Result, webboard.Result) {
	record, err := service.Store.GetMarshalRun(context.Background(), service.ProjectID, i.RunID)
	if err != nil {
		return nil, refusedErr(err)
	}
	bound := false
	for _, c := range w.webRunCapabilities(service, record.Value, i.RunID, record.Revision) {
		if c.Op == i.Op && c.AttemptID == i.AttemptID && c.Revision == i.Revision {
			bound = true
		}
	}
	if !bound {
		return nil, refused("The run, its approved plan or its workers changed; refresh and try again.")
	}
	if err = w.store.StartWebRequest(context.Background(), i, i.AttemptID); err != nil {
		return nil, refused("Your command could not be written to the run's history; try again.")
	}
	finish := func(status, code string, effects []string, r webboard.Result) webboard.Result {
		_ = w.store.FinishWebRequest(context.Background(), i, store.WebReceipt{RequestID: i.RequestID, Status: status, Code: code, Revision: i.Revision, Effects: effects, Result: r.Text})
		w.requestRepaint()
		return r
	}
	return func() webboard.Result {
		ctx := context.Background()
		switch i.Op {
		case "run/close":
			_, err := w.executionClient.Submit(authority.localControl.Context(ctx), control.Command{
				RequestID: i.RequestID, IdempotencyKey: i.RequestID, ProjectID: authority.runtime.ProjectIdentity(), SessionID: w.sessionID,
				TargetID: i.RunID, ExpectedRevision: i.Revision, Operation: control.MarshalClose{},
			})
			if err != nil {
				return finish("refused", "refused", nil, refusedErr(err))
			}
			return finish("applied", "close_submitted", []string{"run-close"}, webboard.Result{Status: "done", Text: "Delivery approved; the host will verify the result and move the target branch."})
		case "run/amend.deny":
			var text string
			var err error
			if w.executionClient != nil {
				_, err = w.executionClient.Submit(authority.localControl.Context(ctx), control.Command{
					RequestID: i.RequestID, IdempotencyKey: i.RequestID, ProjectID: authority.runtime.ProjectIdentity(),
					SessionID: w.sessionID, TargetID: i.RunID, ExpectedRevision: i.Revision,
					Operation: control.MarshalAmendDecide{Digest: strings.TrimPrefix(i.AttemptID, "host-amend:"), Approve: false},
				})
				text = "Amendment denial submitted to the host."
			} else {
				text, err = w.marshalAmendDeny()
			}
			if err != nil {
				return finish("refused", "refused", []string{}, refusedErr(err))
			}
			return finish("applied", "applied", []string{"amendment-denied"}, webboard.Result{Status: "done", Text: text})

		}
		return finish("refused", "refused", []string{}, refused("This run operation is unavailable."))
	}, webboard.Result{Status: "started"}
}
