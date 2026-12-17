//go:build linux

package tui

import (
	"context"
	"fmt"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tmux"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAcceptanceOwnChatWithoutHistoryGrant(t *testing.T) {
	if Edition() == "Marshal" {
		t.Skip("Marshal reads history without a read grant; TestExtremeReadsApplyAutomatically covers it")
	}
	w, rt := realControlWorkspace(t, "SESSION-own-chat")
	root, dir := rt.ProjectRoot(), t.TempDir()
	old := filepath.Join(dir, "earlier.jsonl")
	if err := os.WriteFile(old, []byte("invalid earlier history must never be decoded\n"), 0600); err != nil {
		t.Fatal(err)
	}
	watch := newNativeHistoryWatch(dir, root)
	w.guardHistoryWatch(watch, "codex")
	watch.consume = func(importer.SessionTranscript) error {
		return fmt.Errorf("history importer ran without its read grant")
	}
	if !w.permissions.queue.Empty() {
		t.Fatal("unsolicited startup history request")
	}
	w.tmuxActiveWins = map[string]*activeTmuxAgent{"marshal-chat": {id: "marshal-chat", provider: "codex", role: "marshal-chat", chatWatch: watch}}
	if _, err := w.prepareChatHistoryWatch(root, watch, ""); err != nil {
		t.Fatal(err)
	}
	data := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":\"chat\",\"cwd\":%q}}\n{\"type\":\"response_item\",\"payload\":{\"type\":\"message\",\"role\":\"assistant\",\"phase\":\"final_answer\",\"content\":[{\"type\":\"output_text\",\"text\":%q}]}}\n", root, `MARSHAL_PROPOSAL {"action":"setting","key":"rework-limit","value":"3"}`)
	if err := os.WriteFile(filepath.Join(dir, "current.jsonl"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := watch.sync(); err != nil {
		t.Fatal(err)
	}
	batch := w.permissions.queue.Take(false)
	if len(batch) != 1 || batch[0].Object != "/marshal settings rework-limit 3" {
		t.Fatalf("proposal missing: %v", batch)
	}
	if loadChatBinding(root).SessionID != "chat" {
		t.Fatal("resume identity missing")
	}
	if rt.HasReadGrant(dir) {
		t.Fatal("own observation granted earlier history")
	}
	// Reopen with a durable identity and a filename independent of that ID.
	saved := loadChatBinding(root)
	if saved.HistoryPath != filepath.Join(dir, "current.jsonl") {
		t.Fatal("current transcript path not retained")
	}
	resumed := newNativeHistoryWatch(dir, root)
	w.guardHistoryWatch(resumed, "codex")
	if _, err := w.prepareChatHistoryWatch(root, resumed, saved.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := resumed.sync(); err != nil {
		t.Fatal(err)
	}
	if !resumed.chatFile(saved.HistoryPath) || resumed.chatFile(old) {
		t.Fatal("reopened chat lost exact transcript binding")
	}
}

func TestAcceptanceIntakeSurvivesProviderSwitch(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-intake")
	emitMarshalIntakeFile(t, w, "Uzbek")
	fresh := NewWorkspace(nil, "project", "session")
	brief := fresh.marshalContinuityBriefing(rt.ProjectRoot(), "protocol")
	if !strings.Contains(brief, "Uzbek") || !strings.Contains(brief, "Work in the saved language from your first message.") {
		t.Fatalf("intake lost: %s", brief)
	}
	if !w.permissions.queue.Empty() {
		t.Fatal("intake requested permission")
	}
}

func TestAcceptancePermissionTargetsClientAndDefersHistory(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "tmux")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf '/dev/pts/7|%%chat|session\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(fake)
	defer tmux.ResetBinaryPath()
	w := NewWorkspace(nil, "project", "session")
	w.tmuxSession = "session"
	w.tmuxMarshalPaneID = "%centre"
	w.tmuxActiveWins = map[string]*activeTmuxAgent{"marshal-chat": {role: "marshal-chat", paneID: "%chat"}}
	target := w.permissionPopupTarget(context.Background(), []permission.Request{{Kind: "marshal-command"}})
	if target != "/dev/pts/7" {
		t.Fatalf("popup target=%q", target)
	}
	w.tmuxActiveWins = nil
	if got := w.permissionPopupTarget(context.Background(), []permission.Request{{Kind: "marshal-command"}}); got != "" {
		t.Fatal("proposal interrupts an unregistered provider pane")
	}
	w.tmuxActiveWins = map[string]*activeTmuxAgent{"marshal-chat": {role: "marshal-chat", paneID: "%chat"}}
	if got := w.permissionPopupTarget(context.Background(), []permission.Request{{Kind: "read"}}); got != "" {
		t.Fatalf("history interrupts chat: %s", got)
	}
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf '/dev/pts/7|%%centre|session\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := w.permissionPopupTarget(context.Background(), []permission.Request{{Kind: "read"}}); got != "/dev/pts/7" {
		t.Fatalf("history unavailable at centre: %s", got)
	}
}

func TestAcceptanceEarlierHistoryPopupForFoundFolder(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-history-intake")
	folder := rt.EarlierWorkFolder("claude")
	w.launch.mu.Lock()
	w.launch.scan = projectScan{Sessions: []scanSessions{{Provider: "claude", Found: 1}}}
	w.launch.mu.Unlock()
	proposal := importer.SessionTranscript{SessionID: "chat", Messages: []importer.Message{{Role: "assistant", Content: `MARSHAL_PROPOSAL {"action":"continue","provider":"claude","path":"` + folder + `"}`}}}
	w.observeMarshalProposals(proposal)
	batch := w.permissions.queue.Take(false)
	if len(batch) != 1 || batch[0].Kind != "read" {
		t.Fatalf("found-folder history request not queued: %v", batch)
	}
	if rt.HasReadGrant(folder) {
		t.Fatal("history proposal granted access without popup")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "tmux")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf '/dev/pts/7|%%chat|session\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(fake)
	defer tmux.ResetBinaryPath()
	w.tmuxSession = "session"
	w.tmuxMarshalPaneID = "%centre"
	w.tmuxActiveWins = map[string]*activeTmuxAgent{"marshal-chat": {paneID: "%chat", role: "marshal-chat"}}
	if got := w.permissionPopupTarget(t.Context(), batch); got != "/dev/pts/7" {
		t.Fatalf("consented history popup not visible in Marshal chat: %s", got)
	}
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nprintf '/dev/pts/7|%%native|session\\n'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := w.permissionPopupTarget(t.Context(), batch); got != "" {
		t.Fatalf("history popup would swallow native keys: %s", got)
	}
}

func TestAcceptanceProposalPopupAppliesOnChatClient(t *testing.T) {
	if Edition() == "Marshal" {
		t.Skip("governed transcript fixture; authenticated MCP raises are covered in the default edition")
	}
	w, rt := realControlWorkspace(t, "SESSION-client-popup")
	w.tmuxActiveWins = map[string]*activeTmuxAgent{"marshal-chat": {role: "marshal-chat", paneID: "%chat"}}
	w.observeMarshalProposals(importer.SessionTranscript{SessionID: "chat", Messages: []importer.Message{{Role: "assistant", Content: `MARSHAL_PROPOSAL {"action":"setting","key":"rework-limit","value":"3"}`}}})
	w.runPermissionQueue(t.Context())
	if settings, err := rt.Store().GetMarshalSettings(t.Context(), rt.ProjectID()); err != nil || settings.Value.ReworkLimit != 2 {
		t.Fatalf("applied without owner: %+v %v", settings, err)
	}
	confirmOwnerRequest(t, w, 'a', "/marshal settings rework-limit 3")
	settings, err := rt.Marshal().Store.GetMarshalSettings(t.Context(), rt.ProjectID())
	if err != nil {
		t.Fatal(err)
	}
	if settings.Value.ReworkLimit != 3 {
		t.Fatal("Inbox approval did not apply proposal")
	}
}
