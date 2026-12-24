//go:build linux && !governed

package tui

import (
	"encoding/json"
	"strings"
	"testing"
)

// The Marshal's answer to a request for the Web is the card, not a command. Only a
// turn of the owner's own raises it.
func TestMarshalOffersTheWebPage(t *testing.T) {
	w, lease := contractSchemaWorkspace(t)
	enableManualPlanningForTest(t, w)
	ask := func(id string) (json.RawMessage, error) {
		w.proposalMCP.mu.Lock()
		defer w.proposalMCP.mu.Unlock()
		out, handled, err := w.manualOrderMCP(t.Context(), lease, json.RawMessage(`{"submission_id":"`+id+`","proposal":{"action":"stage","stage":"web"}}`))
		if !handled {
			t.Fatal("not taken")
		}
		return out, err
	}
	if _, err := ask("notice"); err == nil || w.webPageOffer() != "" {
		t.Fatalf("a turn that is not the owner's raised the card: %v", err)
	}
	w.chat.mu.Lock()
	w.chat.turnID, w.chat.turnOwner = "turn", true
	w.chat.mu.Unlock()
	out, err := ask("owner")
	if err != nil {
		t.Fatal(err)
	}
	if s := string(out); w.webPageOffer() == "" || !strings.Contains(s, "Open the Web page") || !strings.Contains(s, "click") || strings.Contains(s, "/marshal") {
		t.Fatalf("receipt %s", s)
	}
	for _, n := range w.noteList() {
		if strings.Contains(n.Text, "Tell the owner") {
			t.Fatalf("Activity shows the Marshal's own part: %q", n.Text)
		}
	}
}
