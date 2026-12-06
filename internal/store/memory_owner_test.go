package store

import (
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
)

func ownerTestRecord(id string, now time.Time) model.MemoryRecordV2 {
	return model.MemoryRecordV2{ID: id, ProjectID: "PROJECT-local", Kind: model.MemoryKindSemantic, Lifecycle: model.MemoryDurable, Confidence: model.ConfidenceInferred, Authority: model.AuthorityAgent, Title: "Title " + id, Body: "Body of " + id, Scope: "project", ScopeID: "PROJECT-local", ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, Source: model.MemorySource{Kind: "live_mcp", Reference: "marshal"}}
}

func TestOwnerMemoryCategorySQLMatchesModel(t *testing.T) {
	s := projectStore(t)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	fixtures := []model.MemoryRecordV2{}
	add := func(id string, edit func(*model.MemoryRecordV2)) {
		r := ownerTestRecord(id, now)
		edit(&r)
		fixtures = append(fixtures, r)
	}
	for _, c := range model.MemoryCategories() {
		category := c
		add("MEM-meta-"+string(c), func(r *model.MemoryRecordV2) { r.ExtMeta = map[string]any{"category": string(category)} })
	}
	add("MEM-meta-bad", func(r *model.MemoryRecordV2) {
		r.Kind = model.MemoryKindDecision
		r.ExtMeta = map[string]any{"category": "Decision"}
	})
	add("MEM-meta-number", func(r *model.MemoryRecordV2) { r.ExtMeta = map[string]any{"category": 7} })
	add("MEM-egm", func(r *model.MemoryRecordV2) { r.Source.Kind = "egm" })
	add("MEM-egm-decision", func(r *model.MemoryRecordV2) { r.Source.Kind = "egm"; r.Kind = model.MemoryKindDecision })
	add("MEM-decision", func(r *model.MemoryRecordV2) { r.Kind = model.MemoryKindDecision })
	add("MEM-note", func(r *model.MemoryRecordV2) { r.Kind = model.MemoryKindProcedural })
	for _, r := range fixtures {
		if err := s.WriteMemoryV2(t.Context(), r); err != nil {
			t.Fatal(r.ID, err)
		}
	}
	rows, err := s.db.QueryContext(t.Context(), `SELECT m.memory_id, `+memoryCategorySQL+` FROM memory_records_v2 m WHERE m.project_id='PROJECT-local'`)
	if err != nil {
		t.Fatal(err)
	}
	sqlCategory := map[string]string{}
	for rows.Next() {
		var id, c string
		if err := rows.Scan(&id, &c); err != nil {
			t.Fatal(err)
		}
		sqlCategory[id] = c
	}
	rows.Close()
	for _, r := range fixtures {
		stored, err := s.GetMemoryV2(t.Context(), "PROJECT-local", r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if want := string(model.MemoryCategoryOf(stored)); sqlCategory[r.ID] != want {
			t.Errorf("%s: SQL category %q, model %q", r.ID, sqlCategory[r.ID], want)
		}
	}
	// The category filter uses the same expression.
	decisions, err := s.ListOwnerMemory(t.Context(), OwnerMemoryFilter{ProjectID: "PROJECT-local", Actor: "owner", Category: model.MemoryCategoryDecision, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range decisions {
		if model.MemoryCategoryOf(r) != model.MemoryCategoryDecision {
			t.Fatalf("decision filter returned %s (%s)", r.ID, model.MemoryCategoryOf(r))
		}
	}
	if len(decisions) != 3 { // ext_meta decision, invalid meta on a decision kind, decision kind
		t.Fatalf("decision filter returned %d records", len(decisions))
	}
	counts, err := s.MemoryStatusCounts(t.Context(), "PROJECT-local")
	if err != nil {
		t.Fatal(err)
	}
	if counts.Total != len(fixtures) || counts.Awaiting != len(fixtures) || counts.Confirmed != 0 || counts.ByCategory["architecture"] != 3 || counts.ByAuthority["agent"] != len(fixtures) {
		t.Fatalf("counts %+v", counts)
	}
}

func TestOwnerMemoryListVisibilityPagingAndCounts(t *testing.T) {
	s := projectStore(t)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	write := func(r model.MemoryRecordV2) {
		t.Helper()
		if err := s.WriteMemoryV2(t.Context(), r); err != nil {
			t.Fatal(r.ID, err)
		}
	}
	for i, id := range []string{"MEM-a", "MEM-b", "MEM-c"} {
		r := ownerTestRecord(id, base.Add(time.Duration(i)*time.Minute))
		write(r)
	}
	confirmed := ownerTestRecord("MEM-confirmed", base.Add(10*time.Minute))
	confirmed.Authority = model.AuthorityOperator
	write(confirmed)
	candidate := ownerTestRecord("MEM-candidate", base.Add(11*time.Minute))
	candidate.Lifecycle = model.MemoryCandidate
	write(candidate)
	session := ownerTestRecord("MEM-session", base.Add(12*time.Minute))
	session.Scope, session.ScopeID = "session", "SESSION-1"
	write(session)
	history := ownerTestRecord("MEM-IMPORT-history", base.Add(13*time.Minute))
	history.Source.Kind = "external"
	write(history)
	foreign := ownerTestRecord("MEM-foreign", base.Add(14*time.Minute))
	foreign.Scope, foreign.ScopeID = "operator_private", "someone-else"
	write(foreign)
	private := ownerTestRecord("MEM-private", base.Add(15*time.Minute))
	private.ACLScope = "someone-else"
	write(private)

	all, err := s.ListOwnerMemory(t.Context(), OwnerMemoryFilter{ProjectID: "PROJECT-local", Actor: "owner", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, r := range all {
		ids = append(ids, r.ID)
	}
	if len(ids) != 5 || ids[0] != "MEM-candidate" || ids[4] != "MEM-a" {
		t.Fatalf("owner list without sessions = %v", ids)
	}
	withSessions, err := s.ListOwnerMemory(t.Context(), OwnerMemoryFilter{ProjectID: "PROJECT-local", Actor: "owner", IncludeSessions: true, Limit: 50})
	if err != nil || len(withSessions) != 7 {
		t.Fatalf("owner list with sessions = %d %v", len(withSessions), err)
	}
	// Keyset paging: newest first, two at a time, no gaps or repeats.
	seen := []string{}
	f := OwnerMemoryFilter{ProjectID: "PROJECT-local", Actor: "owner", Limit: 2}
	for {
		page, err := s.ListOwnerMemory(t.Context(), f)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page {
			seen = append(seen, r.ID)
		}
		if len(page) < 2 {
			break
		}
		last := page[len(page)-1]
		f.AfterUpdated, f.AfterID = last.UpdatedAt, last.ID
	}
	if len(seen) != 5 || seen[0] != ids[0] || seen[4] != ids[4] {
		t.Fatalf("paged %v, want %v", seen, ids)
	}
	found, err := s.ListOwnerMemory(t.Context(), OwnerMemoryFilter{ProjectID: "PROJECT-local", Actor: "owner", Query: "OF mem-b", Limit: 50})
	if err != nil || len(found) != 1 || found[0].ID != "MEM-b" {
		t.Fatalf("search = %+v %v", found, err)
	}
	if _, err := s.ReadOwnerMemory(t.Context(), "PROJECT-local", "owner", "MEM-foreign"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("foreign private record readable: %v", err)
	}
	if _, err := s.ReadOwnerMemory(t.Context(), "PROJECT-local", "owner", "MEM-private"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("ACL-restricted record readable: %v", err)
	}
	counts, err := s.MemoryStatusCounts(t.Context(), "PROJECT-local")
	if err != nil {
		t.Fatal(err)
	}
	wantBytes := len(confirmed.Title) + len(confirmed.Body)
	if counts.Total != 9 || counts.Candidates != 1 || counts.Confirmed != 1 || counts.ConfirmedBytes != wantBytes || counts.SessionHistory != 2 || counts.Awaiting != 3 {
		t.Fatalf("counts %+v", counts)
	}
}

func TestReviseMemoryIsAtomicAndCAS(t *testing.T) {
	s := projectStore(t)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	old := ownerTestRecord("MEM-old", now)
	if err := s.WriteMemoryV2(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	stored, err := s.GetMemoryV2(t.Context(), "PROJECT-local", old.ID)
	if err != nil {
		t.Fatal(err)
	}
	next := ownerTestRecord("MEM-new", now.Add(time.Minute))
	next.Authority, next.Source = model.AuthorityOperator, model.MemorySource{Kind: "operator_edit", Reference: old.ID}
	next.Body = "Owner wording"

	if _, _, err := s.ReviseMemory(t.Context(), "PROJECT-local", old.ID, stored.Revision+1, stored.ContentDigest, next); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("stale revision: %v", err)
	}
	if _, _, err := s.ReviseMemory(t.Context(), "PROJECT-local", old.ID, stored.Revision, "0000000000000000000000000000000000000000000000000000000000000000", next); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("stale digest: %v", err)
	}
	// The replacement collides with an existing row: the supersede must roll back.
	clash := ownerTestRecord("MEM-clash", now)
	if err := s.WriteMemoryV2(t.Context(), clash); err != nil {
		t.Fatal(err)
	}
	collide := next
	collide.ID = clash.ID
	if _, _, err := s.ReviseMemory(t.Context(), "PROJECT-local", old.ID, stored.Revision, stored.ContentDigest, collide); err == nil {
		t.Fatal("colliding replacement accepted")
	}
	// A command bound to another target is refused before any write.
	cmd := WithCommand(t.Context(), CommandRecord{ProjectID: "PROJECT-local", TargetID: "MEM-other", ExpectedVersion: stored.Revision})
	if _, _, err := s.ReviseMemory(cmd, "PROJECT-local", old.ID, stored.Revision, stored.ContentDigest, next); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("mismatched command: %v", err)
	}
	unchanged, err := s.GetMemoryV2(t.Context(), "PROJECT-local", old.ID)
	if err != nil || unchanged.Revision != stored.Revision || unchanged.Lifecycle != model.MemoryDurable || len(unchanged.SupersededBy) != 0 {
		t.Fatalf("failed revisions changed the old record: %+v %v", unchanged, err)
	}
	if _, err := s.GetMemoryV2(t.Context(), "PROJECT-local", next.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("failed revisions wrote the replacement: %v", err)
	}

	superseded, revised, err := s.ReviseMemory(t.Context(), "PROJECT-local", old.ID, stored.Revision, stored.ContentDigest, next)
	if err != nil {
		t.Fatal(err)
	}
	if superseded.Lifecycle != model.MemorySuperseded || superseded.Revision != stored.Revision+1 || len(superseded.SupersededBy) != 1 || superseded.SupersededBy[0] != next.ID {
		t.Fatalf("old record %+v", superseded)
	}
	if revised.ID != next.ID || len(revised.SupersedesID) != 1 || revised.SupersedesID[0] != old.ID || revised.ContentDigest != revised.CanonicalDigest() || revised.Body != "Owner wording" {
		t.Fatalf("new record %+v", revised)
	}
	if _, _, err := s.ReviseMemory(t.Context(), "PROJECT-local", old.ID, stored.Revision, stored.ContentDigest, next); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("second revise of the same revision: %v", err)
	}
}

func TestMemoryOverviewConfirmQueue(t *testing.T) {
	s := projectStore(t)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i, id := range []string{"MEM-q1", "MEM-q2", "MEM-q3"} {
		r := ownerTestRecord(id, base.Add(time.Duration(i)*time.Minute))
		if i == 2 {
			r.ExtMeta = map[string]any{"category": "requirement"}
		}
		if err := s.WriteMemoryV2(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	candidate := ownerTestRecord("MEM-q-candidate", base)
	candidate.Lifecycle = model.MemoryCandidate
	session := ownerTestRecord("MEM-q-session", base.Add(time.Hour))
	session.Scope, session.ScopeID = "session", "SESSION-1"
	owner := ownerTestRecord("MEM-q-owner", base.Add(time.Hour))
	owner.Authority = model.AuthorityOperator
	for _, r := range []model.MemoryRecordV2{candidate, session, owner} {
		if err := s.WriteMemoryV2(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	overview, err := s.MemoryOverview(t.Context(), "PROJECT-local", MemoryOverviewLimits{Queue: 2})
	if err != nil {
		t.Fatal(err)
	}
	if overview.AwaitingConfirmation != 3 || len(overview.ConfirmQueue) != 2 || overview.ConfirmQueue[0].ID != "MEM-q3" || overview.ConfirmQueue[0].Category != model.MemoryCategoryRequirement || overview.ConfirmQueue[0].Lifecycle != model.MemoryDurable || overview.ConfirmQueue[0].ContentDigest == "" {
		t.Fatalf("confirm queue %d %+v", overview.AwaitingConfirmation, overview.ConfirmQueue)
	}
	if len(overview.ReviewQueue) != 1 || overview.ReviewQueue[0].ID != "MEM-q-candidate" || overview.ReviewQueue[0].Lifecycle != model.MemoryCandidate || overview.ReviewQueue[0].Category != model.MemoryCategoryNote || overview.ReviewQueue[0].ContentDigest == "" {
		t.Fatalf("review queue %+v", overview.ReviewQueue)
	}
	// Owner-confirmed memory is counted as memory status counts it and
	// listed newest first.
	counts, err := s.MemoryStatusCounts(t.Context(), "PROJECT-local")
	if err != nil {
		t.Fatal(err)
	}
	if overview.ConfirmedCount != 1 || counts.Confirmed != overview.ConfirmedCount || len(overview.Confirmed) != 1 || overview.Confirmed[0].ID != "MEM-q-owner" || overview.Confirmed[0].Authority != model.AuthorityOperator {
		t.Fatalf("confirmed %d (status %d) %+v", overview.ConfirmedCount, counts.Confirmed, overview.Confirmed)
	}
}

// The awaiting predicate is one rule in Go and SQL: the counts, the TUI
// confirm queue and the owner list's awaiting view list only memory the owner
// can confirm. Task, private and ACL-restricted memory never awaits.
func TestMemoryAwaitingSQLMatchesModelAndExcludesUnconfirmable(t *testing.T) {
	s := projectStore(t)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	fixtures := []model.MemoryRecordV2{}
	add := func(id string, edit func(*model.MemoryRecordV2)) {
		r := ownerTestRecord(id, now.Add(time.Duration(len(fixtures))*time.Minute))
		edit(&r)
		if err := s.WriteMemoryV2(t.Context(), r); err != nil {
			t.Fatal(id, err)
		}
		fixtures = append(fixtures, r)
	}
	add("MEM-project", func(*model.MemoryRecordV2) {})
	add("MEM-verified", func(r *model.MemoryRecordV2) { r.Lifecycle = model.MemoryVerified })
	add("MEM-task", func(r *model.MemoryRecordV2) { r.Scope, r.ScopeID = "task", "TASK-1" })
	add("MEM-own-private", func(r *model.MemoryRecordV2) { r.Scope, r.ScopeID = "operator_private", "owner" })
	add("MEM-foreign-agent", func(r *model.MemoryRecordV2) { r.Scope, r.ScopeID = "agent", "worker-1" })
	add("MEM-acl", func(r *model.MemoryRecordV2) { r.ACLScope = "someone-else" })
	add("MEM-session", func(r *model.MemoryRecordV2) { r.Scope, r.ScopeID = "session", "SESSION-1" })
	add("MEM-IMPORT-x", func(r *model.MemoryRecordV2) { r.Source.Kind = "external" })
	add("MEM-candidate", func(r *model.MemoryRecordV2) { r.Lifecycle = model.MemoryCandidate })
	add("MEM-operator", func(r *model.MemoryRecordV2) { r.Authority = model.AuthorityOperator })

	rows, err := s.db.QueryContext(t.Context(), `SELECT m.memory_id FROM memory_records_v2 m WHERE m.project_id=? AND `+memoryAwaitingSQL, "PROJECT-local")
	if err != nil {
		t.Fatal(err)
	}
	sqlAwaiting := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		sqlAwaiting[id] = true
	}
	rows.Close()
	want := 0
	for _, r := range fixtures {
		stored, err := s.GetMemoryV2(t.Context(), "PROJECT-local", r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if model.MemoryAwaitingConfirmation(stored) != sqlAwaiting[r.ID] {
			t.Errorf("%s: SQL awaiting %v, model %v", r.ID, sqlAwaiting[r.ID], !sqlAwaiting[r.ID])
		}
		if sqlAwaiting[r.ID] {
			want++
		}
	}
	if want != 2 || !sqlAwaiting["MEM-project"] || !sqlAwaiting["MEM-verified"] {
		t.Fatalf("awaiting = %v, want only MEM-project and MEM-verified", sqlAwaiting)
	}
	counts, err := s.MemoryStatusCounts(t.Context(), "PROJECT-local")
	if err != nil || counts.Awaiting != want {
		t.Fatalf("counts awaiting = %d %v, want %d", counts.Awaiting, err, want)
	}
	overview, err := s.MemoryOverview(t.Context(), "PROJECT-local", MemoryOverviewLimits{Queue: 20})
	if err != nil || overview.AwaitingConfirmation != want || len(overview.ConfirmQueue) != want {
		t.Fatalf("overview awaiting = %d queue %+v %v", overview.AwaitingConfirmation, overview.ConfirmQueue, err)
	}
	for _, it := range overview.ConfirmQueue {
		if !sqlAwaiting[it.ID] {
			t.Fatalf("confirm queue lists %s", it.ID)
		}
	}
	listed, err := s.ListOwnerMemory(t.Context(), OwnerMemoryFilter{ProjectID: "PROJECT-local", Actor: "owner", Awaiting: true, Limit: 50})
	if err != nil || len(listed) != want {
		t.Fatalf("awaiting view = %d %v", len(listed), err)
	}
}

// Confirming keeps created_at, so the owner-confirmed set is read by its own
// filter: an old confirmed decision survives any number of newer rows.
func TestListMemoryOwnerConfirmedIgnoresNewerRows(t *testing.T) {
	s := projectStore(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	old := ownerTestRecord("MEM-old-decision", base)
	old.Authority = model.AuthorityOperator
	old.UpdatedAt = base.Add(time.Hour)
	if err := s.WriteMemoryV2(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		r := ownerTestRecord("MEM-new-"+string(rune('a'+i)), base.Add(time.Duration(i+2)*time.Hour))
		r.Lifecycle = model.MemoryCandidate
		if err := s.WriteMemoryV2(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	window, err := s.ListMemoryV2(t.Context(), MemoryQueryFilter{ProjectID: "PROJECT-local", Scope: model.ScopeProject, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range window {
		if r.ID == old.ID {
			t.Fatal("fixture: the old decision should fall outside the newest-created window")
		}
	}
	confirmed, err := s.ListMemoryV2(t.Context(), MemoryQueryFilter{ProjectID: "PROJECT-local", Scope: model.ScopeProject, OwnerConfirmed: true, Limit: 10})
	if err != nil || len(confirmed) != 1 || confirmed[0].ID != old.ID {
		t.Fatalf("owner-confirmed read = %+v %v", confirmed, err)
	}
}

// A tombstone finds task memory whose task row is gone; ordinary owner reads
// do not, and neither read shows another principal's ACL-restricted memory.
func TestReadOwnerMemoryToRetireFindsOrphanTaskMemory(t *testing.T) {
	s := projectStore(t)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	orphan := ownerTestRecord("MEM-orphan-task", now)
	orphan.Scope, orphan.ScopeID, orphan.Authority = "task", "TASK-gone", model.AuthorityOperator
	restricted := ownerTestRecord("MEM-orphan-acl", now)
	restricted.Scope, restricted.ScopeID, restricted.ACLScope = "task", "TASK-gone", "someone-else"
	for _, r := range []model.MemoryRecordV2{orphan, restricted} {
		if err := s.WriteMemoryV2(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ReadOwnerMemory(t.Context(), "PROJECT-local", "owner", orphan.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("owner read of orphan task memory = %v, want not found", err)
	}
	if got, err := s.ReadOwnerMemoryToRetire(t.Context(), "PROJECT-local", "owner", orphan.ID); err != nil || got.ID != orphan.ID {
		t.Fatalf("retire read = %+v %v", got, err)
	}
	if _, err := s.ReadOwnerMemoryToRetire(t.Context(), "PROJECT-local", "owner", restricted.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("retire read of ACL-restricted memory = %v, want not found", err)
	}
}
