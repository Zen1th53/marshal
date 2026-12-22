package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// ownerMemory is the owner memory API of app.Runtime that the Web Board's
// Memory tab and the terminal Memory view use.
type ownerMemory interface {
	ProjectIdentity() string
	OwnerMemoryList(context.Context, app.MemoryOwnerQuery) (app.MemoryOwnerPage, error)
	OwnerMemoryRecord(context.Context, string) (app.MemoryOwnerRecord, error)
	CommandConfirmMemory(context.Context, app.CommandEnvelope, app.MemoryConfirmRequest) (app.MemoryOwnerResult, error)
	CommandEditMemory(context.Context, app.CommandEnvelope, app.MemoryEditRequest) (app.MemoryOwnerResult, error)
	CommandRejectMemory(context.Context, app.CommandEnvelope, app.MemoryDecisionRequest) (app.MemoryOwnerResult, error)
	CommandTombstoneMemory(context.Context, app.CommandEnvelope, app.MemoryDecisionRequest) (app.MemoryOwnerResult, error)
}

// ownerMemoryOverride replaces ownerMemoryAuthority in tests.
var ownerMemoryOverride func(w *Workspace) (ownerMemory, func(context.Context) context.Context, bool)

// ownerMemoryAuthority returns the owner memory API and the wrapper that
// gives a context the local owner's authority, or ok false when the runtime
// or local control is unavailable.
func ownerMemoryAuthority(w *Workspace) (ownerMemory, func(context.Context) context.Context, bool) {
	if ownerMemoryOverride != nil {
		return ownerMemoryOverride(w)
	}
	a, ok := w.controlSource().Authority.(*runtimeControlAuthority)
	if !ok || a == nil || a.runtime == nil || a.localControl == nil {
		return nil, nil, false
	}
	return a.runtime, a.localControl.Context, true
}

// webMemoryCapabilities are the four owner memory ops, offered only while
// the runtime and the local owner's authority are ready. The per-record
// compare-and-set is the payload's memoryRevision and memoryDigest.
func (w *Workspace) webMemoryCapabilities() []webboard.SettingCapability {
	if _, _, ok := ownerMemoryAuthority(w); !ok {
		return nil
	}
	out := make([]webboard.SettingCapability, 0, len(webboard.MemoryOps))
	for _, op := range webboard.MemoryOps {
		out = append(out, webboard.SettingCapability{Op: op, Target: webboard.Target{Kind: "memory", ID: "project"}, Revision: 0})
	}
	return out
}

// webMemorySource reads owner memory for GET /api/memory and
// /api/memory/record with the local owner's authority.
func (w *Workspace) webMemorySource() webboard.MemorySource {
	return webboard.MemorySource{
		List: func(ctx context.Context, q webboard.MemoryQuery) (webboard.MemoryList, error) {
			owner, local, ok := ownerMemoryAuthority(w)
			if !ok {
				return webboard.MemoryList{}, authz.ErrDenied
			}
			page, err := owner.OwnerMemoryList(local(ctx), app.MemoryOwnerQuery{View: app.MemoryOwnerView(q.View), Category: model.MemoryCategory(q.Category), Query: q.Query, After: q.After, Limit: q.Limit,
				// The question about imported memories opens this view.
				IncludeSessions: q.View == string(app.MemoryOwnerViewCandidate)})
			if err != nil {
				return webboard.MemoryList{}, err
			}
			var out webboard.MemoryList
			return out, convertJSON(page, &out)
		},
		Record: func(ctx context.Context, id string) (webboard.MemoryRecord, error) {
			owner, local, ok := ownerMemoryAuthority(w)
			if !ok {
				return webboard.MemoryRecord{}, authz.ErrDenied
			}
			rec, err := owner.OwnerMemoryRecord(local(ctx), id)
			if err != nil {
				return webboard.MemoryRecord{}, err
			}
			var out webboard.MemoryRecord
			return out, convertJSON(rec, &out)
		},
	}
}

// convertJSON copies one JSON shape into its mirror, so the field names
// cannot drift between app and webboard.
func convertJSON(from, to any) error {
	raw, err := json.Marshal(from)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, to)
}

// webMemoryCommand runs an admitted memory/* command: the fence check and
// the journal start under admission, the owner command after it.
func (w *Workspace) webMemoryCommand(a webboard.Action) webboard.Result {
	if a.Command == nil || a.Commit == nil {
		return refused("Memory authority is unavailable.")
	}
	i := *a.Command
	p, err := webboard.AdmittedMemoryPayload(i.Value, a.Memory)
	if err != nil || p.Key != i.Key || !webboard.IsMemoryOp(i.Op) {
		return refused("Invalid memory change.")
	}
	var execute func() webboard.Result
	result := a.Commit(func() webboard.Result {
		w.mu.RLock()
		st := w.store
		current := st != nil && w.settingsProjectLocked() == i.ProjectID && webboard.SettingsEpoch(w.webSettingsFenceLocked()) == i.ProjectEpoch
		w.mu.RUnlock()
		if !current {
			return refused("The project or session changed.")
		}
		owner, local, ok := ownerMemoryAuthority(w)
		if !ok {
			return refused("Local owner authority is unavailable.")
		}
		if err := st.StartWebRequest(context.Background(), i, i.Key); err != nil {
			return refused("The memory journal could not be recorded.")
		}
		execute = func() webboard.Result {
			text, err := runOwnerMemoryOp(local(context.Background()), owner, "web", i.Op, i.RequestID, p)
			status, r := "applied", webboard.Result{Status: "done", Text: text}
			if err != nil {
				text = ownerMemoryRefusal(err)
				status, r = "refused", refused(text)
			}
			if e := st.FinishWebRequest(context.Background(), i, store.WebReceipt{RequestID: i.RequestID, Status: status, Code: status, Revision: i.Revision, Effects: []string{"memory"}, Result: text}); e != nil {
				return refused("Check the memory receipt before retrying.")
			}
			w.wakeMemory()
			w.requestRepaint()
			return r
		}
		return webboard.Result{Status: "started"}
	})
	if execute != nil {
		return execute()
	}
	return result
}

// runOwnerMemoryOp runs one owner memory op through the app command and
// returns its owner-facing answer.
func runOwnerMemoryOp(ctx context.Context, owner ownerMemory, session, op, idempotency string, p webboard.SettingPayload) (string, error) {
	e := app.CommandEnvelope{ProjectID: owner.ProjectIdentity(), SessionID: session, TargetID: p.Key, ExpectedVersion: p.MemoryRevision, IdempotencyKey: idempotency}
	decision := app.MemoryDecisionRequest{MemoryID: p.Key, ExpectedRevision: p.MemoryRevision, ExpectedDigest: p.MemoryDigest, Reason: p.Reason}
	var res app.MemoryOwnerResult
	var err error
	var done string
	switch op {
	case "memory/confirm":
		res, err = owner.CommandConfirmMemory(ctx, e, app.MemoryConfirmRequest{MemoryID: p.Key, ExpectedRevision: p.MemoryRevision, ExpectedDigest: p.MemoryDigest, Category: model.MemoryCategory(p.Category), Rationale: p.Reason})
		done = "Confirmed " + p.Key + " as owner memory."
		if res.AlreadyDone {
			done = p.Key + " is already owner memory."
		}
	case "memory/edit":
		res, err = owner.CommandEditMemory(ctx, e, app.MemoryEditRequest{MemoryID: p.Key, ExpectedRevision: p.MemoryRevision, ExpectedDigest: p.MemoryDigest, Title: p.Title, Body: p.Body, Category: model.MemoryCategory(p.Category), Rationale: p.Reason})
		done = fmt.Sprintf("Saved %s as owner memory; it supersedes %s.", res.ID, p.Key)
	case "memory/reject":
		res, err = owner.CommandRejectMemory(ctx, e, decision)
		done = "Rejected " + p.Key + "."
	case "memory/tombstone":
		res, err = owner.CommandTombstoneMemory(ctx, e, decision)
		done = "Tombstoned " + p.Key + "."
	default:
		return "", fmt.Errorf("%w: unknown memory operation", model.ErrInvalid)
	}
	if err != nil {
		return "", err
	}
	return ownerMemoryAnswer(done, res), nil
}

// ownerMemoryAnswer is the success line, then the contract notice when the
// change made the accepted contract out of date.
func ownerMemoryAnswer(done string, res app.MemoryOwnerResult) string {
	if notice := strings.TrimSpace(res.Notice); notice != "" {
		return done + " " + notice
	}
	return done
}

// ownerMemoryRefusal is the owner-facing text of a refused memory command.
func ownerMemoryRefusal(err error) string {
	if limit, ok := model.LimitOf(err); ok && strings.TrimSpace(limit.Action) != "" {
		return RedactContent(limit.Action, nil)
	}
	switch {
	case errors.Is(err, model.ErrConflict):
		return "This memory changed since you opened it; reload it and try again."
	case errors.Is(err, authz.ErrDenied):
		return "Local owner authority is unavailable."
	case errors.Is(err, model.ErrNotFound):
		return "This memory is gone or not visible to you; reload the list."
	}
	return RedactContent(err.Error(), nil)
}
