//go:build linux

package tui

import (
	"context"
	"fmt"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
)

func TestPermissionPopupRecordsBatchedDecisions(t *testing.T) {
	if Edition() == "Marshal" {
		t.Skip("Marshal applies reads automatically instead of a popup batch; TestExtremeReadsApplyAutomatically covers it")
	}
	w, runtime := realControlWorkspace(t, "SESSION-popup-batch", false)
	first, second := t.TempDir(), t.TempDir()
	req := permission.Request{Kind: "read", Object: first, Scope: "this session only, read-only", Who: "Marshal", Reason: "Continue earlier work"}
	w.queuePermission(req)
	w.queuePermission(req)
	req.Object = second
	w.queuePermission(req)
	w.runPermissionQueue(t.Context())
	if items := w.boardInbox(); len(items) != 2 || runtime.HasReadGrant(first) || runtime.HasReadGrant(second) {
		t.Fatalf("unconfirmed requests: %+v", items)
	}
	confirmOwnerRequest(t, w, 'a', first)
	if !runtime.HasReadGrant(first) || runtime.HasReadGrant(second) {
		t.Fatal("first approval must cover only the first folder")
	}
	confirmOwnerRequest(t, w, 'a', second)
	if !runtime.HasReadGrant(first) || !runtime.HasReadGrant(second) {
		t.Fatal("Inbox did not grant the displayed objects")
	}
	events, err := runtime.Store().ListEvents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	decisions := 0
	for _, event := range events {
		if strings.Contains(event.Type, "PERMISSION_DECIDED") {
			decisions++
		}
	}
	if decisions != 2 {
		t.Fatalf("duplicate or missing decisions: %d", decisions)
	}
}

func TestLargeMemoryBatchRoutesToPerEntryReview(t *testing.T) {
	if Edition() == "Marshal" {
		t.Skip("Marshal applies reads automatically and never opens an operator popup; TestExtremeReadsApplyAutomatically covers it")
	}
	w, runtime := realControlWorkspace(t, "SESSION-overflow", false)
	ctx := context.Background()
	for i := 0; i < 88; i++ {
		_, _, err := runtime.ProposeContinuation(ctx, importer.SessionTranscript{SessionID: fmt.Sprintf("earlier-%d", i), Provider: "claude", CWD: runtime.ProjectRoot(), Messages: []importer.Message{{Role: "assistant", Content: fmt.Sprintf("Project fact: handoff %d", i)}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	var requests []permission.Request
	for _, rec := range runtime.ContinuationCandidates() {
		requests = append(requests, memoryPermission(rec))
	}
	requests = append(requests, permission.Request{Kind: "read", Object: t.TempDir()}, permission.Request{Kind: "read", Object: t.TempDir()})
	popup, review := partitionPermissionBatch(requests)
	if len(popup) != 2 || len(review) != 88 {
		t.Fatalf("popup=%d review=%d", len(popup), len(review))
	}
	// Drive the real queue: the read popup allows, while no memory decision is made.
	dir := t.TempDir()
	fake := filepath.Join(dir, "tmux")
	if err := os.WriteFile(fake, []byte("#!/bin/bash\nif [[ $* == *'#{client_height} #{client_width}'* ]]; then echo '40 120'; exit; fi\nif [[ $1 == list-clients ]]; then printf 'client|%%marshal|session\\n'; exit; fi\nif [[ $1 == display-message ]]; then printf '%%marshal\\n'; exit; fi\nif [[ $1 == display-popup ]]; then printf A | bash -c \"${@: -1}\"; exit; fi\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(fake)
	defer tmux.ResetBinaryPath()
	w.tmuxPath, w.tmuxSession = fake, "session"
	w.tmuxMarshalPaneID = "%marshal"
	for _, req := range requests {
		w.permissions.queue.Add(req)
	}
	queueCtx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	w.runPermissionQueue(queueCtx)
	if !w.permissions.queue.Empty() {
		t.Fatal("permission queue did not drain")
	}
	records, err := runtime.Store().ListMemoryV2(ctx, store.MemoryQueryFilter{ProjectID: runtime.ProjectID()})
	if err != nil || len(records) != 88 || len(runtime.ContinuationCandidates()) != 88 {
		t.Fatalf("overflow lost durable review candidates: %d %v", len(records), err)
	}
	for _, rec := range records {
		if rec.Lifecycle != model.MemoryCandidate {
			t.Fatalf("unreviewed candidate became active: %s %s", rec.ID, rec.Lifecycle)
		}
	}
	events, err := runtime.Store().ListEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == "PERMISSION_DECIDED" && event.Data["kind"] == "memory" {
			t.Fatal("overflow received blanket memory decision")
		}
	}
	for page := 1; page <= 18; page++ {
		text, err := w.cmd.handleMemoryReview(ctx, []string{"review", fmt.Sprint(page)})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(text, "MEM-IMPORT-") > permission.MaxPopupItems {
			t.Fatal("review page overflow")
		}
	}
	id := runtime.ContinuationCandidates()[0].ID
	if _, err := w.cmd.handleMemoryReview(ctx, []string{"allow", id}); err != nil {
		t.Fatal(err)
	}
	records, err = runtime.Store().ListMemoryV2(ctx, store.MemoryQueryFilter{ProjectID: runtime.ProjectID()})
	if err != nil || len(records) != 88 {
		t.Fatalf("per-entry allow: %v %v", records, err)
	}
	approved, err := runtime.Store().GetMemoryV2(ctx, runtime.ProjectID(), id)
	if err != nil || approved.Lifecycle != model.MemoryDurable {
		t.Fatalf("per-entry approval: record=%+v err=%v", approved, err)
	}
}

func TestPermissionQueueSmallTerminalDecidesOnlyVisibleRequest(t *testing.T) {
	if Edition() == "Marshal" {
		t.Skip("Marshal applies reads automatically and never opens an operator popup; TestExtremeReadsApplyAutomatically covers it")
	}
	w, runtime := realControlWorkspace(t, "SESSION-visible-pages", false)
	dir, err := os.MkdirTemp("", "uaD-popup-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	for _, path := range []string{first, second} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{first, second} {
		w.permissions.queue.Add(permission.Request{Kind: "read", Object: path})
	}
	w.runPermissionQueue(t.Context())
	if runtime.HasReadGrant(first) || runtime.HasReadGrant(second) {
		t.Fatal("grant before owner confirmation")
	}
	// Three rows leave space for just the selected item and the prompt.
	checkVisible := func(want, hidden string) {
		t.Helper()
		w.inboxView.Update(w.boardInbox())
		screen := strings.Join(w.inboxView.Render(80, 3, layout.Compact), "\n")
		if !strings.Contains(screen, want) || strings.Contains(screen, hidden) {
			t.Fatalf("expected only %q in the Inbox: %s", want, screen)
		}
	}
	checkVisible(first, second)
	confirmOwnerRequest(t, w, 'a', first)
	if runtime.HasReadGrant(second) {
		t.Fatal("approval reached another folder")
	}
	checkVisible(second, first)
	confirmOwnerRequest(t, w, 'd', second)
	if !runtime.HasReadGrant(first) || runtime.HasReadGrant(second) || len(w.boardInbox()) != 0 {
		t.Fatal("independent Inbox decisions failed")
	}
}

// Only confirm the request actually selected by the Inbox, including its typed gate.
func confirmOwnerRequest(t *testing.T, w *Workspace, action rune, object string) {
	t.Helper()
	w.inboxView.Update(w.boardInbox())
	item, ok := w.inboxView.Current()
	if !ok || item.Request.Object != object || !w.inboxView.Begin(action) {
		t.Fatalf("expected %q selected for %c, got %+v", object, action, item)
	}
	w.inboxView.Input(item.Canonical)
	decision, ok := w.inboxView.Confirm()
	if !ok {
		t.Fatal("owner confirmation failed")
	}
	if err := w.decideInbox(t.Context(), decision); err != nil {
		t.Fatal(err)
	}
}
