package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/memory/security"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// ownerTestMemory writes a durable Marshal-saved (agent) project memory.
func ownerTestMemory(t *testing.T, r *Runtime, id string, edit func(*model.MemoryRecordV2)) model.MemoryRecordV2 {
	t.Helper()
	now := time.Now().UTC()
	rec := model.MemoryRecordV2{ID: id, ProjectID: r.ProjectID(), Kind: model.MemoryKindSemantic, Lifecycle: model.MemoryDurable, Confidence: model.ConfidenceInferred, Authority: model.AuthorityAgent, Title: "Storage rule " + id, Body: "Use the canonical project store for " + id + ".", Scope: "project", ScopeID: r.ProjectID(), ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, Source: model.MemorySource{Kind: "live_mcp", Reference: "marshal"}, ExtMeta: map[string]any{"provider": "codex"}}
	if edit != nil {
		edit(&rec)
	}
	if err := r.store.WriteMemoryV2(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	stored, err := r.store.GetMemoryV2(t.Context(), r.ProjectID(), id)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

func ownerEnvelope(r *Runtime, rec model.MemoryRecordV2, key string) CommandEnvelope {
	return CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "test", TargetID: rec.ID, ExpectedVersion: rec.Revision, IdempotencyKey: key}
}

func TestCommandConfirmMemoryPromotesAgentRecordToOperator(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	rec := ownerTestMemory(t, r, "MEM-confirm-agent", nil)
	page, err := r.OwnerMemoryList(ctx, MemoryOwnerQuery{View: MemoryOwnerViewAwaiting})
	if err != nil || len(page.Entries) != 1 || page.Entries[0].ID != rec.ID || strings.Join(page.Entries[0].Actions, ",") != "confirm,edit,tombstone" || page.Counts.AwaitingConfirmation != 1 {
		t.Fatalf("awaiting list %+v %v", page, err)
	}
	e := ownerEnvelope(r, rec, "confirm-1")
	req := MemoryConfirmRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: rec.ContentDigest, Category: model.MemoryCategoryDecision, Rationale: "the team agreed"}
	res, err := r.CommandConfirmMemory(ctx, e, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != rec.ID || res.Authority != string(model.AuthorityOperator) || res.Lifecycle != string(model.MemoryDurable) || res.Category != model.MemoryCategoryDecision || res.Revision != rec.Revision+1 || res.AlreadyDone {
		t.Fatalf("confirm result %+v", res)
	}
	stored, err := r.store.GetMemoryV2(t.Context(), r.ProjectID(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !model.MemoryOwnerConfirmed(stored) || stored.ExtMeta["confirmed_by"] == nil || stored.ExtMeta["confirm_rationale"] != "the team agreed" || stored.ExtMeta["category"] != "decision" || stored.LastVerifiedAt == nil || stored.ContentDigest != res.ContentDigest {
		t.Fatalf("stored %+v", stored)
	}
	// A retry of the same command replays; it neither fails nor writes again.
	again, err := r.CommandConfirmMemory(ctx, e, req)
	if err != nil || again.ID != rec.ID || again.Revision != res.Revision {
		t.Fatalf("replay %+v %v", again, err)
	}
	// Confirming owner memory again is a no-op.
	current := stored
	done, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, current, "confirm-2"), MemoryConfirmRequest{MemoryID: current.ID, ExpectedRevision: current.Revision, ExpectedDigest: current.ContentDigest})
	if err != nil || !done.AlreadyDone || done.Revision != current.Revision {
		t.Fatalf("second confirm %+v %v", done, err)
	}
	confirmed, err := r.OwnerMemoryList(ctx, MemoryOwnerQuery{View: MemoryOwnerViewConfirmed, Category: model.MemoryCategoryDecision})
	if err != nil || len(confirmed.Entries) != 1 || confirmed.Counts.Confirmed != 1 || confirmed.Counts.AwaitingConfirmation != 0 {
		t.Fatalf("confirmed list %+v %v", confirmed, err)
	}
	full, err := r.OwnerMemoryRecord(ctx, rec.ID)
	if err != nil || full.Body != rec.Body || full.ConfirmedBy == "" || full.Provider != "codex" || strings.Join(full.Actions, ",") != "edit,tombstone" {
		t.Fatalf("record %+v %v", full, err)
	}
	events, err := r.store.ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	audited := false
	for _, ev := range events {
		if ev.Type == "memory.owner_confirmed" && ev.Data["memory_id"] == rec.ID {
			audited = true
		}
	}
	if !audited {
		t.Fatal("confirm left no audit event")
	}
}

func TestCommandConfirmMemoryApprovesPendingCandidateFirst(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	rec := ownerTestMemory(t, r, "MEM-pending-candidate", func(m *model.MemoryRecordV2) { m.Lifecycle = model.MemoryCandidate })
	r.permissionMu.Lock()
	if r.continuationCandidates == nil {
		r.continuationCandidates = map[string]model.MemoryRecordV2{}
	}
	r.continuationCandidates[rec.ID] = rec
	r.permissionMu.Unlock()
	e := ownerEnvelope(r, rec, "confirm-candidate")
	req := MemoryConfirmRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: rec.ContentDigest}
	res, err := r.CommandConfirmMemory(ctx, e, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Authority != string(model.AuthorityOperator) || res.Lifecycle != string(model.MemoryDurable) || res.Revision != rec.Revision+2 {
		t.Fatalf("result %+v", res)
	}
	if r.pendingContinuationCandidate(rec.ID) {
		t.Fatal("approved candidate is still pending review")
	}
	again, err := r.CommandConfirmMemory(ctx, e, req)
	if err != nil || again.Revision != res.Revision {
		t.Fatalf("replay after approval %+v %v", again, err)
	}
}

func TestCommandConfirmMemoryRefusesStaleRevisionOrDigest(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	rec := ownerTestMemory(t, r, "MEM-stale", nil)
	if _, err := r.CommandConfirmMemory(ctx, CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "test", TargetID: rec.ID, ExpectedVersion: rec.Revision + 1, IdempotencyKey: "stale-rev"}, MemoryConfirmRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision + 1, ExpectedDigest: rec.ContentDigest}); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("stale revision: %v", err)
	}
	if _, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, rec, "stale-digest"), MemoryConfirmRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: strings.Repeat("0", 64)}); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("stale digest: %v", err)
	}
	if _, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, rec, "no-digest"), MemoryConfirmRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("missing digest: %v", err)
	}
	// The envelope must name the same record and revision as the request.
	if _, err := r.CommandConfirmMemory(ctx, CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "test", TargetID: "MEM-other", ExpectedVersion: rec.Revision, IdempotencyKey: "mismatch"}, MemoryConfirmRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: rec.ContentDigest}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("mismatched envelope: %v", err)
	}
	history := ownerTestMemory(t, r, "MEM-IMPORT-history", func(m *model.MemoryRecordV2) { m.Source.Kind = "external" })
	if _, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, history, "history"), MemoryConfirmRequest{MemoryID: history.ID, ExpectedRevision: history.Revision, ExpectedDigest: history.ContentDigest}); !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), "save the decision as its own memory") {
		t.Fatalf("session history confirmed: %v", err)
	}
	stored, _ := r.store.GetMemoryV2(t.Context(), r.ProjectID(), rec.ID)
	if stored.Authority != model.AuthorityAgent || stored.Revision != rec.Revision {
		t.Fatalf("refused confirms changed the record: %+v", stored)
	}
}

func TestCommandConfirmMemoryRequiresLocalOwner(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	rec := ownerTestMemory(t, r, "MEM-owner-only", nil)
	req := MemoryConfirmRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: rec.ContentDigest}
	if _, err := r.CommandConfirmMemory(context.Background(), ownerEnvelope(r, rec, "anon"), req); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("anonymous confirm: %v", err)
	}
	if _, err := r.OwnerMemoryList(context.Background(), MemoryOwnerQuery{}); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("anonymous list: %v", err)
	}
	if _, err := r.OwnerMemoryRecord(context.Background(), rec.ID); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("anonymous read: %v", err)
	}
	foreign := CommandEnvelope{ProjectID: "PROJECT-elsewhere", SessionID: "test", TargetID: rec.ID, ExpectedVersion: rec.Revision, IdempotencyKey: "foreign"}
	if _, err := r.CommandConfirmMemory(ctx, foreign, req); !errors.Is(err, authz.ErrDenied) {
		t.Fatalf("foreign project confirm: %v", err)
	}
	if _, err := r.OwnerMemoryList(ctx, MemoryOwnerQuery{Limit: 51}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("oversized page: %v", err)
	}
	if _, err := r.OwnerMemoryList(ctx, MemoryOwnerQuery{View: "everything"}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("unknown view: %v", err)
	}
}

func TestCommandEditMemorySupersedesWithNewRevision(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	rec := ownerTestMemory(t, r, "MEM-edit-me", func(m *model.MemoryRecordV2) { m.EvidenceIDs = []string{"EVIDENCE-1"} })
	e := ownerEnvelope(r, rec, "edit-1")
	req := MemoryEditRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: rec.ContentDigest, Title: "Storage rule", Body: "Use the canonical project store; never a side file.", Category: model.MemoryCategoryRequirement, Rationale: "clearer"}
	res, err := r.CommandEditMemory(ctx, e, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.PreviousID != rec.ID || res.ID == rec.ID || !strings.HasPrefix(res.ID, "MEM-") || res.Authority != string(model.AuthorityOperator) || res.Category != model.MemoryCategoryRequirement || res.RebindRequired {
		t.Fatalf("edit result %+v", res)
	}
	old, err := r.store.GetMemoryV2(t.Context(), r.ProjectID(), rec.ID)
	if err != nil || old.Lifecycle != model.MemorySuperseded || len(old.SupersededBy) != 1 || old.SupersededBy[0] != res.ID || old.Revision != rec.Revision+1 {
		t.Fatalf("old record %+v %v", old, err)
	}
	revised, err := r.store.GetMemoryV2(t.Context(), r.ProjectID(), res.ID)
	if err != nil || revised.Body != req.Body || revised.Kind != model.MemoryKindSemantic || revised.Source.Kind != "operator_edit" || revised.Source.Reference != rec.ID || len(revised.SupersedesID) != 1 || revised.ExtMeta["provider"] != "codex" || revised.ExtMeta["edit_rationale"] != "clearer" || len(revised.EvidenceIDs) != 1 || !model.MemoryOwnerConfirmed(revised) {
		t.Fatalf("revised record %+v %v", revised, err)
	}
	again, err := r.CommandEditMemory(ctx, e, req)
	if err != nil || again.ID != res.ID || again.PreviousID != rec.ID {
		t.Fatalf("edit replay %+v %v", again, err)
	}
	// Editing the superseded record again is refused; the old revision is stale.
	if _, err := r.CommandEditMemory(ctx, ownerEnvelope(r, rec, "edit-2"), req); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("stale edit: %v", err)
	}
	bad := req
	bad.Title = "two\nlines"
	if _, err := r.CommandEditMemory(ctx, ownerEnvelope(r, rec, "edit-3"), bad); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("multi-line title: %v", err)
	}
	bad = req
	bad.Body = strings.Repeat("x", model.MemoryBodyMaxBytes+1)
	if _, err := r.CommandEditMemory(ctx, ownerEnvelope(r, rec, "edit-4"), bad); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("oversized body: %v", err)
	}
}

func TestCommandTombstoneAndRejectMemory(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	candidate := ownerTestMemory(t, r, "MEM-reject-me", func(m *model.MemoryRecordV2) { m.Lifecycle = model.MemoryCandidate })
	durable := ownerTestMemory(t, r, "MEM-tombstone-me", nil)
	if _, err := r.CommandRejectMemory(ctx, ownerEnvelope(r, durable, "reject-durable"), MemoryDecisionRequest{MemoryID: durable.ID, ExpectedRevision: durable.Revision, ExpectedDigest: durable.ContentDigest}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("reject of a saved memory: %v", err)
	}
	if _, err := r.CommandTombstoneMemory(ctx, ownerEnvelope(r, candidate, "tombstone-candidate"), MemoryDecisionRequest{MemoryID: candidate.ID, ExpectedRevision: candidate.Revision, ExpectedDigest: candidate.ContentDigest, Reason: "old"}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("tombstone of a candidate: %v", err)
	}
	if _, err := r.CommandTombstoneMemory(ctx, ownerEnvelope(r, durable, "tombstone-no-reason"), MemoryDecisionRequest{MemoryID: durable.ID, ExpectedRevision: durable.Revision, ExpectedDigest: durable.ContentDigest}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("tombstone without a reason: %v", err)
	}
	rejected, err := r.CommandRejectMemory(ctx, ownerEnvelope(r, candidate, "reject-1"), MemoryDecisionRequest{MemoryID: candidate.ID, ExpectedRevision: candidate.Revision, ExpectedDigest: candidate.ContentDigest, Reason: "wrong"})
	if err != nil || rejected.Lifecycle != string(model.MemoryRejected) {
		t.Fatalf("reject %+v %v", rejected, err)
	}
	stored, _ := r.store.GetMemoryV2(t.Context(), r.ProjectID(), candidate.ID)
	if stored.ExtMeta["rejected_reason"] != "wrong" || stored.ExtMeta["rejected_by"] == nil {
		t.Fatalf("reject provenance %+v", stored.ExtMeta)
	}
	tombstoned, err := r.CommandTombstoneMemory(ctx, ownerEnvelope(r, durable, "tombstone-1"), MemoryDecisionRequest{MemoryID: durable.ID, ExpectedRevision: durable.Revision, ExpectedDigest: durable.ContentDigest, Reason: "replaced by the new store"})
	if err != nil || tombstoned.Lifecycle != string(model.MemoryTombstoned) {
		t.Fatalf("tombstone %+v %v", tombstoned, err)
	}
	full, err := r.OwnerMemoryRecord(ctx, durable.ID)
	if err != nil || full.TombstoneReason != "replaced by the new store" || len(full.Actions) != 0 {
		t.Fatalf("tombstoned record %+v %v", full, err)
	}
	active, err := r.OwnerMemoryList(ctx, MemoryOwnerQuery{})
	if err != nil || len(active.Entries) != 0 {
		t.Fatalf("active list keeps retired records: %+v %v", active.Entries, err)
	}
}

func TestCommandConfirmMemoryRefusesPastPlanBudget(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	body := strings.Repeat("b", 16000)
	for i := 0; i < 7; i++ {
		ownerTestMemory(t, r, "MEM-big-"+string(rune('a'+i)), func(m *model.MemoryRecordV2) {
			m.Authority = model.AuthorityOperator
			m.Body = body
		})
	}
	rec := ownerTestMemory(t, r, "MEM-one-too-many", func(m *model.MemoryRecordV2) { m.Body = strings.Repeat("c", 4000) })
	_, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, rec, "over-budget"), MemoryConfirmRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: rec.ContentDigest})
	limit, ok := model.LimitOf(err)
	if !ok || limit.Kind != "required_context" || limit.CapBytes != projectcontext.MaximumPacketBytes {
		t.Fatalf("over-budget confirm: %v %+v", err, limit)
	}
	stored, _ := r.store.GetMemoryV2(t.Context(), r.ProjectID(), rec.ID)
	if stored.Authority != model.AuthorityAgent {
		t.Fatal("refused confirm changed the record")
	}
}

// The list offers only what the commands accept: task memory cannot be
// confirmed or edited, another principal's private memory cannot be changed
// at all, and the owner may still retire durable task memory.
func TestOwnerMemoryActionsMatchCommandScopeChecks(t *testing.T) {
	base := model.MemoryRecordV2{ID: "MEM-x", ProjectID: "PROJECT-1", Authority: model.AuthorityAgent, Scope: "project", ScopeID: "PROJECT-1"}
	with := func(edit func(*model.MemoryRecordV2)) model.MemoryRecordV2 {
		r := base
		edit(&r)
		return r
	}
	cases := []struct {
		name string
		rec  model.MemoryRecordV2
		want string
	}{
		{"project candidate", with(func(r *model.MemoryRecordV2) { r.Lifecycle = model.MemoryCandidate }), "confirm,edit,reject"},
		{"project durable agent", with(func(r *model.MemoryRecordV2) { r.Lifecycle = model.MemoryDurable }), "confirm,edit,tombstone"},
		{"run reflection candidate (task)", with(func(r *model.MemoryRecordV2) {
			r.ID, r.Lifecycle, r.Authority, r.Scope, r.ScopeID = "MEM-RUN-1", model.MemoryCandidate, model.AuthorityPolicy, "task", "TASK-1"
		}), "reject"},
		{"task durable agent", with(func(r *model.MemoryRecordV2) { r.Lifecycle, r.Scope, r.ScopeID = model.MemoryDurable, "task", "TASK-1" }), "tombstone"},
		{"own private durable agent", with(func(r *model.MemoryRecordV2) {
			r.Lifecycle, r.Scope, r.ScopeID = model.MemoryDurable, "operator_private", "owner"
		}), "tombstone"},
		{"own agent-scope durable", with(func(r *model.MemoryRecordV2) {
			r.Lifecycle, r.Scope, r.ScopeID = model.MemoryDurable, "agent", "owner"
		}), "tombstone"},
		{"ACL-restricted project durable", with(func(r *model.MemoryRecordV2) {
			r.Lifecycle, r.ACLScope = model.MemoryDurable, "owner"
		}), "tombstone"},
		{"another project's durable", with(func(r *model.MemoryRecordV2) {
			r.Lifecycle, r.ScopeID = model.MemoryDurable, "PROJECT-2"
		}), "tombstone"},
		{"session candidate", with(func(r *model.MemoryRecordV2) {
			r.Lifecycle, r.Scope, r.ScopeID = model.MemoryCandidate, "session", "SESSION-1"
		}), "edit,reject"},
		{"foreign agent durable", with(func(r *model.MemoryRecordV2) {
			r.Lifecycle, r.Scope, r.ScopeID = model.MemoryDurable, "agent", "worker-1"
		}), ""},
		{"foreign private candidate", with(func(r *model.MemoryRecordV2) {
			r.Lifecycle, r.Scope, r.ScopeID = model.MemoryCandidate, "operator_private", "someone"
		}), "reject"},
	}
	for _, c := range cases {
		got := ownerMemoryActions(c.rec, "owner")
		if strings.Join(got, ",") != c.want {
			t.Errorf("%s: actions %v, want %q", c.name, got, c.want)
		}
		for _, a := range got {
			var err error
			switch a {
			case "confirm", "edit":
				err = checkOwnerMemoryScope(c.rec, "owner")
			case "tombstone":
				err = checkOwnerMemoryOwnership(c.rec, "owner")
			}
			if err != nil {
				t.Errorf("%s: offers %s, which the command refuses: %v", c.name, a, err)
			}
		}
	}
	// Confirm and edit refuse every record the awaiting list leaves out, so
	// a confirmed row can always be required by the Marshal's contract.
	for _, refused := range []model.MemoryRecordV2{
		with(func(r *model.MemoryRecordV2) {
			r.Lifecycle, r.Scope, r.ScopeID = model.MemoryDurable, "operator_private", "owner"
		}),
		with(func(r *model.MemoryRecordV2) { r.Lifecycle, r.ACLScope = model.MemoryDurable, "owner" }),
	} {
		if checkOwnerMemoryScope(refused, "owner") == nil || model.MemoryAwaitingConfirmation(refused) {
			t.Errorf("scope check and awaiting list disagree on %+v", refused)
		}
	}
	// A task-scope agent record is neither awaiting nor counted as such.
	task := with(func(r *model.MemoryRecordV2) { r.Lifecycle, r.Scope, r.ScopeID = model.MemoryDurable, "task", "TASK-1" })
	if model.MemoryAwaitingConfirmation(task) {
		t.Fatal("task memory awaits a confirmation it can never get")
	}
}

// Tombstone keeps the v0.4 CLI behaviour for task memory: an owner-confirmed
// task record whose task is gone still counts toward the plan budget, so the
// owner must be able to retire it.
func TestCommandTombstoneRetiresOrphanTaskMemory(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	rec := ownerTestMemory(t, r, "MEM-task-orphan", func(m *model.MemoryRecordV2) {
		m.Authority, m.Scope, m.ScopeID = model.AuthorityOperator, "task", "TASK-gone"
	})
	before, err := r.store.MemoryStatusCounts(t.Context(), r.ProjectID())
	if err != nil || before.Confirmed != 1 {
		t.Fatalf("fixture confirmed = %d %v", before.Confirmed, err)
	}
	binding, err := r.OwnerMemoryRecordToRetire(ctx, rec.ID)
	if err != nil || binding.Revision != rec.Revision || binding.ContentDigest != rec.ContentDigest || strings.Join(binding.Actions, ",") != "tombstone" {
		t.Fatalf("retire binding %+v %v", binding, err)
	}
	req := MemoryDecisionRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: rec.ContentDigest, Reason: "task is gone"}
	e := ownerEnvelope(r, rec, "tombstone-orphan")
	res, err := r.CommandTombstoneMemory(ctx, e, req)
	if err != nil || res.Lifecycle != string(model.MemoryTombstoned) {
		t.Fatalf("tombstone orphan task memory %+v %v", res, err)
	}
	if again, err := r.CommandTombstoneMemory(ctx, e, req); err != nil || again.ID != rec.ID {
		t.Fatalf("replay %+v %v", again, err)
	}
	after, err := r.store.MemoryStatusCounts(t.Context(), r.ProjectID())
	if err != nil || after.Confirmed != 0 {
		t.Fatalf("confirmed after tombstone = %d %v", after.Confirmed, err)
	}
	// Confirm and edit still refuse task memory.
	live := ownerTestMemory(t, r, "MEM-task-live", func(m *model.MemoryRecordV2) { m.Scope, m.ScopeID = "task", "TASK-gone" })
	if _, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, live, "confirm-task"), MemoryConfirmRequest{MemoryID: live.ID, ExpectedRevision: live.Revision, ExpectedDigest: live.ContentDigest}); err == nil {
		t.Fatal("confirm accepted task memory")
	}
}

// A confirmed note, done item or architecture record does not reach workers
// as binding memory: confirm and edit say so and offer the categories that
// do; a decision, requirement or preference carries no such notice.
func TestOwnerConfirmAndEditSayWhenWorkersAreNotBound(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	note := ownerTestMemory(t, r, "MEM-plain-note", nil)
	res, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, note, "confirm-note"), MemoryConfirmRequest{MemoryID: note.ID, ExpectedRevision: note.Revision, ExpectedDigest: note.ContentDigest})
	want := fmt.Sprintf(MemoryNoticeNotBindingFormat, note.ID, model.MemoryCategoryNote)
	if err != nil || res.Category != model.MemoryCategoryNote || !strings.Contains(res.Notice, want) || !strings.Contains(res.Notice, "decision, requirement or preference") {
		t.Fatalf("confirm of a note: %+v %v", res, err)
	}
	stored, _ := r.store.GetMemoryV2(t.Context(), r.ProjectID(), note.ID)
	// Choosing a binding category as the owner relabels it: no notice.
	relabelled, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, stored, "relabel-note"), MemoryConfirmRequest{MemoryID: note.ID, ExpectedRevision: stored.Revision, ExpectedDigest: stored.ContentDigest, Category: model.MemoryCategoryDecision})
	if err != nil || relabelled.Category != model.MemoryCategoryDecision || strings.Contains(relabelled.Notice, "not sent to workers") {
		t.Fatalf("relabel as decision: %+v %v", relabelled, err)
	}
	arch := ownerTestMemory(t, r, "MEM-arch-edit", nil)
	edited, err := r.CommandEditMemory(ctx, ownerEnvelope(r, arch, "edit-arch"), MemoryEditRequest{MemoryID: arch.ID, ExpectedRevision: arch.Revision, ExpectedDigest: arch.ContentDigest, Title: "Layers", Body: "The store sits below the app.", Category: model.MemoryCategoryArchitecture})
	if err != nil || !strings.Contains(edited.Notice, fmt.Sprintf(MemoryNoticeNotBindingFormat, edited.ID, model.MemoryCategoryArchitecture)) {
		t.Fatalf("edit as architecture: %+v %v", edited, err)
	}
	pref := ownerTestMemory(t, r, "MEM-pref", nil)
	bound, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, pref, "confirm-pref"), MemoryConfirmRequest{MemoryID: pref.ID, ExpectedRevision: pref.Revision, ExpectedDigest: pref.ContentDigest, Category: model.MemoryCategoryPreference})
	if err != nil || strings.Contains(bound.Notice, "not sent to workers") {
		t.Fatalf("confirm of a preference: %+v %v", bound, err)
	}
}

// An owner's reason is screened as typed: a key=value secret split by a
// newline never reaches the stored metadata. The default edition redacts
// it; the governed edition refuses the command and changes nothing.
func TestOwnerMemoryReasonIsScreenedForSecrets(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	rec := ownerTestMemory(t, r, "MEM-secret-reason", nil)
	const secret = "Zq8vLm3RtW9xKp2N"
	res, err := r.CommandTombstoneMemory(ctx, ownerEnvelope(r, rec, "tombstone-secret"), MemoryDecisionRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: rec.ContentDigest, Reason: "retired; the db password\n= " + secret})
	stored, getErr := r.store.GetMemoryV2(t.Context(), r.ProjectID(), rec.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	raw := fmt.Sprint(stored.ExtMeta)
	if strings.Contains(raw, secret) {
		t.Fatalf("secret stored in metadata: %s", raw)
	}
	if security.RedactsSecrets {
		if err != nil || res.Lifecycle != string(model.MemoryTombstoned) {
			t.Fatalf("default edition: %+v %v", res, err)
		}
	} else if !errors.Is(err, model.ErrInvalid) || stored.Lifecycle != model.MemoryDurable {
		t.Fatalf("governed edition: %v, lifecycle %s", err, stored.Lifecycle)
	}
}

// The rationale is screened before a pending candidate's approval is
// applied: a refused rationale leaves the candidate pending, unapproved.
func TestConfirmScreensRationaleBeforeApprovingAPendingCandidate(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	rec := ownerTestMemory(t, r, "MEM-pending-secret", func(m *model.MemoryRecordV2) { m.Lifecycle = model.MemoryCandidate })
	r.permissionMu.Lock()
	if r.continuationCandidates == nil {
		r.continuationCandidates = map[string]model.MemoryRecordV2{}
	}
	r.continuationCandidates[rec.ID] = rec
	r.permissionMu.Unlock()
	const secret = "Zq8vLm3RtW9xKp2N"
	res, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, rec, "confirm-pending-secret"), MemoryConfirmRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: rec.ContentDigest, Rationale: "token\n= " + secret})
	stored, _ := r.store.GetMemoryV2(t.Context(), r.ProjectID(), rec.ID)
	if strings.Contains(fmt.Sprint(stored.ExtMeta), secret) {
		t.Fatalf("secret stored: %v", stored.ExtMeta)
	}
	if security.RedactsSecrets {
		if err != nil || res.Authority != string(model.AuthorityOperator) {
			t.Fatalf("default edition: %+v %v", res, err)
		}
		return
	}
	if !errors.Is(err, model.ErrInvalid) || stored.Lifecycle != model.MemoryCandidate || !r.pendingContinuationCandidate(rec.ID) {
		t.Fatalf("governed edition approved before refusing: %v lifecycle=%s", err, stored.Lifecycle)
	}
}

// Rejecting a pending candidate keeps the owner's reason and a receipt: a
// retry with the same key replays the answer instead of conflicting.
func TestRejectPendingCandidateKeepsReasonAndReplays(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	rec := ownerTestMemory(t, r, "MEM-pending-reject", func(m *model.MemoryRecordV2) { m.Lifecycle = model.MemoryCandidate })
	r.permissionMu.Lock()
	if r.continuationCandidates == nil {
		r.continuationCandidates = map[string]model.MemoryRecordV2{}
	}
	r.continuationCandidates[rec.ID] = rec
	r.permissionMu.Unlock()
	e := ownerEnvelope(r, rec, "reject-pending")
	req := MemoryDecisionRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: rec.ContentDigest, Reason: "not our convention"}
	res, err := r.CommandRejectMemory(ctx, e, req)
	if err != nil || res.Lifecycle != string(model.MemoryRejected) {
		t.Fatalf("reject pending %+v %v", res, err)
	}
	stored, _ := r.store.GetMemoryV2(t.Context(), r.ProjectID(), rec.ID)
	if stored.ExtMeta["rejected_reason"] != "not our convention" || stored.ExtMeta["rejected_by"] == nil {
		t.Fatalf("reason dropped: %+v", stored.ExtMeta)
	}
	again, err := r.CommandRejectMemory(ctx, e, req)
	if err != nil || again.ID != rec.ID || again.Revision != res.Revision {
		t.Fatalf("replay %+v %v", again, err)
	}
}

// The Board finishes a Web memory receipt only for a command that
// committed; the check names no record and never replays it.
func TestOwnerMemoryRequestCommitted(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	rec := ownerTestMemory(t, r, "MEM-web-receipt", nil)
	if done, err := r.OwnerMemoryRequestCommitted(ctx, "web-request-1"); err != nil || done {
		t.Fatalf("before the command: %v %v", done, err)
	}
	if _, err := r.CommandConfirmMemory(ctx, ownerEnvelope(r, rec, "web-request-1"), MemoryConfirmRequest{MemoryID: rec.ID, ExpectedRevision: rec.Revision, ExpectedDigest: rec.ContentDigest}); err != nil {
		t.Fatal(err)
	}
	if done, err := r.OwnerMemoryRequestCommitted(ctx, "web-request-1"); err != nil || !done {
		t.Fatalf("after the command: %v %v", done, err)
	}
	if done, _ := r.OwnerMemoryRequestCommitted(ctx, "web-request-2"); done {
		t.Fatal("another key reported committed")
	}
}
