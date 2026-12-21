//go:build linux && governed

package tui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/inbox"
)

// Chat proposals wait for the owner on a From-you card.
func TestMarshalProposalWaitsInInboxWithoutPopup(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-surfaces", false)
	dir := t.TempDir()
	fake := filepath.Join(dir, "tmux")
	t.Setenv("POPUP_FIXTURE", dir)
	script := `#!/bin/bash
if [[ $* == *'#{client_height} #{client_width}'* ]]; then echo '40 120'; exit; fi
case "$1" in
 list-clients)
  if [[ -f "$POPUP_FIXTURE/centre" ]]; then printf 'client|%%centre|session\n'; else printf 'client|%%chat|session\n'; fi;;
 display-message) echo 3.3a;;
 switch-client) printf '%s\n' "$*" > "$POPUP_FIXTURE/navigation"; touch "$POPUP_FIXTURE/centre";;
 display-popup)
  printf popup\\n >> "$POPUP_FIXTURE/calls"
  if [[ -f "$POPUP_FIXTURE/centre" ]]; then printf A; else printf '\033[23~'; fi | bash -c "${@: -1}";;
 *) exit 1;;
esac
`
	if err := os.WriteFile(fake, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(fake)
	defer tmux.ResetBinaryPath()
	w.tmuxSession = "session"
	w.tmuxPath = fake
	w.tmuxMarshalPaneID = "%centre"
	w.tmuxActiveWins = map[string]*activeTmuxAgent{"marshal-chat": {role: "marshal-chat", paneID: "%chat"}}
	w.observeMarshalProposals(importer.SessionTranscript{SessionID: "chat", Messages: []importer.Message{{Role: "assistant", Content: `MARSHAL_PROPOSAL {"action":"setting","key":"control","value":"strict"}`}}})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	w.runPermissionQueue(ctx)
	if calls, _ := os.ReadFile(filepath.Join(dir, "calls")); len(calls) != 0 {
		t.Fatalf("a popup was opened for a From-you request: %q", calls)
	}
	if navigation, _ := os.ReadFile(filepath.Join(dir, "navigation")); len(navigation) != 0 {
		t.Fatalf("the proposal navigated the client: %q", navigation)
	}
	pending := w.pendingInboxRequests()
	if len(pending) != 1 || pending[0].Object != "/marshal settings control strict" {
		t.Fatalf("expected one setting proposal in the inbox: %+v", pending)
	}
	events, err := rt.Store().ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == "PERMISSION_DECIDED" {
			t.Fatalf("decided without the owner: %v", event.Data)
		}
	}
	req := pending[0]
	item := model.NewInboxItem(req)
	if err := w.decideInbox(t.Context(), inbox.Decision{RequestKey: req.Key(), Canonical: item.Canonical, Blast: inbox.Blast(item), Action: 'A', Allow: true}); err != nil {
		t.Fatal(err)
	}
	settings, err := rt.Marshal().Store.GetMarshalSettings(t.Context(), rt.ProjectID())
	if err != nil || string(settings.Value.Control) != "strict" {
		t.Fatalf("approved setting was not applied: %+v, %v", settings, err)
	}
	events, err = rt.Store().ListEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range events {
		if event.Type == "PERMISSION_DECIDED" {
			count++
			if event.Data["allow"] != true {
				t.Fatalf("unexpected denial: %v", event.Data)
			}
		}
	}
	if count != 1 || len(w.pendingInboxRequests()) != 0 {
		t.Fatalf("decisions=%d pending=%+v", count, w.pendingInboxRequests())
	}
}
