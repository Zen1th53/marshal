package tui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// fakeOwnerMemory records the owner commands it was asked to run.
type fakeOwnerMemory struct {
	mu        sync.Mutex
	envelopes []app.CommandEnvelope
	confirms  []app.MemoryConfirmRequest
	edits     []app.MemoryEditRequest
	decisions []app.MemoryDecisionRequest
	contexts  []context.Context
	err       error
	result    app.MemoryOwnerResult
}

type ownerKey struct{}

func (f *fakeOwnerMemory) ProjectIdentity() string { return "identity" }
func (f *fakeOwnerMemory) OwnerMemoryList(ctx context.Context, q app.MemoryOwnerQuery) (app.MemoryOwnerPage, error) {
	return app.MemoryOwnerPage{Entries: []app.MemoryOwnerEntry{{ID: "MEM-0a1b", Title: "Use tabs", Category: model.MemoryCategoryDecision, Actions: []string{"confirm"}}}, Next: string(q.View) + "|" + string(q.Category), Counts: app.MemoryStatusReport{AwaitingConfirmation: 1}}, nil
}
func (f *fakeOwnerMemory) OwnerMemoryRecord(ctx context.Context, id string) (app.MemoryOwnerRecord, error) {
	if ctx.Value(ownerKey{}) == nil {
		return app.MemoryOwnerRecord{}, errors.New("read without the owner's context")
	}
	return app.MemoryOwnerRecord{MemoryOwnerEntry: app.MemoryOwnerEntry{ID: id, Title: "Use tabs"}, Body: "Indent with tabs."}, nil
}
func (f *fakeOwnerMemory) record(ctx context.Context, e app.CommandEnvelope) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.envelopes = append(f.envelopes, e)
	f.contexts = append(f.contexts, ctx)
}
func (f *fakeOwnerMemory) CommandConfirmMemory(ctx context.Context, e app.CommandEnvelope, r app.MemoryConfirmRequest) (app.MemoryOwnerResult, error) {
	f.record(ctx, e)
	f.mu.Lock()
	f.confirms = append(f.confirms, r)
	f.mu.Unlock()
	return f.result, f.err
}
func (f *fakeOwnerMemory) CommandEditMemory(ctx context.Context, e app.CommandEnvelope, r app.MemoryEditRequest) (app.MemoryOwnerResult, error) {
	f.record(ctx, e)
	f.mu.Lock()
	f.edits = append(f.edits, r)
	f.mu.Unlock()
	res := f.result
	res.ID = "MEM-new"
	return res, f.err
}
func (f *fakeOwnerMemory) CommandRejectMemory(ctx context.Context, e app.CommandEnvelope, r app.MemoryDecisionRequest) (app.MemoryOwnerResult, error) {
	f.record(ctx, e)
	f.mu.Lock()
	f.decisions = append(f.decisions, r)
	f.mu.Unlock()
	return f.result, f.err
}
func (f *fakeOwnerMemory) CommandTombstoneMemory(ctx context.Context, e app.CommandEnvelope, r app.MemoryDecisionRequest) (app.MemoryOwnerResult, error) {
	return f.CommandRejectMemory(ctx, e, r)
}

func useFakeOwnerMemory(t *testing.T, f *fakeOwnerMemory) {
	t.Helper()
	ownerMemoryOverride = func(*Workspace) (ownerMemory, func(context.Context) context.Context, bool) {
		if f == nil {
			return nil, nil, false
		}
		return f, func(ctx context.Context) context.Context { return context.WithValue(ctx, ownerKey{}, true) }, true
	}
	t.Cleanup(func() { ownerMemoryOverride = nil })
}

func memoryCapability(t *testing.T, w *Workspace, op string) webboard.SettingCapability {
	t.Helper()
	for _, c := range w.webSettingsStateContext(t.Context()).Capabilities {
		if c.Op == op {
			return c
		}
	}
	t.Fatalf("missing capability %s", op)
	return webboard.SettingCapability{}
}

// memoryTestAction admits a memory command as serveCommand does: the intent's
// key is the memory ID the payload names.
func memoryTestAction(t *testing.T, w *Workspace, cap webboard.SettingCapability, requestID string, payload webboard.SettingPayload) webboard.Action {
	t.Helper()
	state := w.webSettingsStateContext(t.Context())
	raw, _ := json.Marshal(payload)
	i := store.WebIntent{ProjectID: state.ProjectID, ProjectEpoch: webboard.SettingsEpoch(state.Fence), Owner: "owner", Session: "browser", RequestID: requestID, Digest: cap.Op + string(raw), Op: cap.Op, Key: payload.Key, TargetKind: cap.Target.Kind, Value: webboard.MemoryJournalValue(payload), Revision: cap.Revision}
	if _, err := w.store.AdmitWebSetting(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	return webboard.Action{Kind: "cmd", Command: &i, Memory: &payload, Commit: func(effect func() webboard.Result) webboard.Result { return effect() }}
}

const webMemoryDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// TestWebMemoryConfirmRunsOwnerCommand: a Web confirm runs the owner
// command with the record's own compare-and-set, the Board's request
// identity as idempotency key and the local owner's context, and its
// receipt carries the contract notice.
func TestWebMemoryConfirmRunsOwnerCommand(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "memory-confirm")
	useFakeOwnerMemory(t, nil)
	for _, c := range w.webSettingsStateContext(t.Context()).Capabilities {
		if c.Target.Kind == "memory" {
			t.Fatalf("memory capability %s offered without local owner authority", c.Op)
		}
	}
	f := &fakeOwnerMemory{result: app.MemoryOwnerResult{ID: "MEM-0a1b", ContractStale: true, Notice: app.MemoryNoticeContractStale}}
	useFakeOwnerMemory(t, f)
	cap := memoryCapability(t, w, "memory/confirm")
	if cap.Target != (webboard.Target{Kind: "memory", ID: "project"}) || cap.Revision != 0 {
		t.Fatalf("capability %+v", cap)
	}
	for _, op := range webboard.MemoryOps {
		memoryCapability(t, w, op)
	}
	a := memoryTestAction(t, w, cap, "00112233445566778899aabbccddeeff", webboard.SettingPayload{Key: "MEM-0a1b", MemoryRevision: 7, MemoryDigest: webMemoryDigest, Category: "requirement", Reason: "agreed"})
	res := w.webMemoryCommand(a)
	if res.Status != "done" || !strings.HasPrefix(res.Text, "Confirmed MEM-0a1b as owner memory.") || !strings.Contains(res.Text, app.MemoryNoticeContractStale) {
		t.Fatalf("result %+v", res)
	}
	f.mu.Lock()
	e, r, ctx := f.envelopes[0], f.confirms[0], f.contexts[0]
	f.mu.Unlock()
	want := app.CommandEnvelope{ProjectID: "identity", SessionID: "web", TargetID: "MEM-0a1b", ExpectedVersion: 7, IdempotencyKey: a.Command.RequestID}
	if e != want {
		t.Fatalf("envelope %+v, want %+v", e, want)
	}
	if r != (app.MemoryConfirmRequest{MemoryID: "MEM-0a1b", ExpectedRevision: 7, ExpectedDigest: webMemoryDigest, Category: model.MemoryCategoryRequirement, Rationale: "agreed"}) {
		t.Fatalf("confirm request %+v", r)
	}
	if ctx.Value(ownerKey{}) == nil {
		t.Fatal("the owner command ran without the local owner's context")
	}
	receipt, err := w.store.WebReceipt(t.Context(), a.Command.ProjectID, a.Command.Owner, a.Command.RequestID, a.Command.Digest)
	if err != nil || receipt.Status != "applied" || receipt.Result != res.Text {
		t.Fatalf("receipt %+v %v", receipt, err)
	}

	// A stale record is refused with the reload sentence, and the receipt says so.
	f.err = model.ErrConflict
	edit := memoryTestAction(t, w, memoryCapability(t, w, "memory/edit"), "00112233445566778899aabbccddee10", webboard.SettingPayload{Key: "MEM-0a1c", MemoryRevision: 2, MemoryDigest: webMemoryDigest, Title: "Use tabs", Body: "Indent with tabs."})
	res = w.webMemoryCommand(edit)
	if res.Status != "refused" || res.Text != "This memory changed since you opened it; reload it and try again." {
		t.Fatalf("stale edit %+v", res)
	}
	receipt, err = w.store.WebReceipt(t.Context(), edit.Command.ProjectID, edit.Command.Owner, edit.Command.RequestID, edit.Command.Digest)
	if err != nil || receipt.Status != "refused" || receipt.Result != res.Text {
		t.Fatalf("stale receipt %+v %v", receipt, err)
	}
	f.mu.Lock()
	gotEdit := f.edits[0]
	f.mu.Unlock()
	if gotEdit.Title != "Use tabs" || gotEdit.Body != "Indent with tabs." || gotEdit.ExpectedRevision != 2 {
		t.Fatalf("edit request %+v", gotEdit)
	}

	// A command whose payload names another record than its key is refused
	// before anything runs.
	f.err = nil
	bad := memoryTestAction(t, w, memoryCapability(t, w, "memory/tombstone"), "00112233445566778899aabbccddee11", webboard.SettingPayload{Key: "MEM-0a1d", MemoryRevision: 1, MemoryDigest: webMemoryDigest, Reason: "old"})
	bad.Command.Key = "MEM-other"
	if res := w.webMemoryCommand(bad); res.Status != "refused" {
		t.Fatalf("mismatched key ran: %+v", res)
	}
	f.mu.Lock()
	n := len(f.envelopes)
	f.mu.Unlock()
	if n != 2 {
		t.Fatalf("%d owner commands ran, want 2", n)
	}

	// The read source asks with the owner's context and mirrors the JSON.
	src := w.webMemorySource()
	list, err := src.List(t.Context(), webboard.MemoryQuery{View: "awaiting", Category: "decision", Limit: 5})
	if err != nil || len(list.Entries) != 1 || list.Entries[0].Category != "decision" || list.Next != "awaiting|decision" || list.Counts.AwaitingConfirmation != 1 {
		t.Fatalf("list %+v %v", list, err)
	}
	rec, err := src.Record(t.Context(), "MEM-0a1b")
	if err != nil || rec.Body != "Indent with tabs." {
		t.Fatalf("record %+v %v", rec, err)
	}
}

// TestWebMemoryRefusalTexts maps the owner command's refusals to plain
// sentences.
func TestWebMemoryRefusalTexts(t *testing.T) {
	limit := model.NewLimitError(errors.New("over budget"), model.Limit{Kind: "required_context", Action: "Tombstone or merge old owner memory first."})
	for err, want := range map[error]string{
		model.ErrConflict: "This memory changed since you opened it; reload it and try again.",
		limit:             "Tombstone or merge old owner memory first.",
		model.ErrNotFound: "This memory is gone or not visible to you; reload the list.",
	} {
		if got := ownerMemoryRefusal(err); got != want {
			t.Errorf("%v: %q, want %q", err, got, want)
		}
	}
}

// TestWebMemoryConfirmEndToEnd confirms a durable agent record through the
// real runtime: it becomes operator authority.
func TestWebMemoryConfirmEndToEnd(t *testing.T) {
	w, rt := receiptTestWorkspace(t, "memory-e2e")
	if _, _, ok := ownerMemoryAuthority(w); !ok {
		t.Skip("local owner authority is unavailable in this environment")
	}
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	now := time.Now().UTC().Truncate(time.Second)
	rec := model.MemoryRecordV2{ID: "MEM-" + hex.EncodeToString(raw), ProjectID: rt.ProjectID(), Kind: model.MemoryKindDecision, Lifecycle: model.MemoryDurable, Confidence: model.ConfidenceInferred, Authority: model.AuthorityAgent, Title: "Use tabs", Body: "Indent Go code with tabs.", Scope: string(model.ScopeProject), ScopeID: rt.ProjectID(), ObservedAt: now, IngestedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, Source: model.MemorySource{Kind: "live_mcp"}}
	rec.ContentDigest = rec.CanonicalDigest()
	if err := w.store.WriteMemoryV2(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	stored, err := w.store.GetMemoryV2(t.Context(), rt.ProjectID(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	a := memoryTestAction(t, w, memoryCapability(t, w, "memory/confirm"), "00112233445566778899aabbccddee20", webboard.SettingPayload{Key: rec.ID, MemoryRevision: stored.Revision, MemoryDigest: stored.ContentDigest})
	if res := w.webMemoryCommand(a); res.Status != "done" {
		t.Fatalf("confirm %+v", res)
	}
	got, err := w.store.GetMemoryV2(t.Context(), rt.ProjectID(), rec.ID)
	if err != nil || got.Authority != model.AuthorityOperator {
		t.Fatalf("after confirm %+v %v", got.Authority, err)
	}
}
