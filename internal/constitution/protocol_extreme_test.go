//go:build !governed

package constitution

import (
	"strings"
	"testing"
)

func TestExtremeProtocol(t *testing.T) {
	text, err := MarshalProtocol()
	if err != nil || marshalProtocolDigest(text) != ExtremeProtocolDigest || ExtremeProtocolDigest == MarshalProtocolDigest {
		t.Fatalf("digest %v", err)
	}
	text = strings.Join(strings.Fields(text), " ")
	for _, rule := range []string{"approval authority", "take it through intake and begin planning as soon as the Goal is confirmed", "MARSHAL approves the imported plan and starts the tasks under the owner's authority", "never fall back to an operator popup", "\"action\":\"decide\"", "constitutional refusals", "Ctrl+X", "browser", "reason", "hidden from chat", "Mandatory architecture-knowledge rule", "MARSHAL's MCP tools", "instead of chat memory"} {
		if !strings.Contains(text, rule) {
			t.Fatal(rule)
		}
	}
	if _, err := buildMarshalProtocol(marshalProtocol + "tampered"); err == nil {
		t.Fatal("tampering accepted")
	}
}

// The shipped edition supersedes operator popups, so the Marshal it briefs
// must receive none of the base protocol's stale popup/press-A instructions.
func TestExtremeProtocolHasNoStalePopupInstructions(t *testing.T) {
	text, err := MarshalProtocol()
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(text), " ")
	// The authority variant keeps negations such as "without an operator
	// popup"; only the base protocol's affirmative popup instructions are stale.
	for _, stale := range []string{
		"MARSHAL will show a popup; press A to apply",
		"amend proposal and operator popup",
		"close proposals with operator popups",
		"its approval popup",
		"You cannot approve it yourself",
		"F7/F8/F9/F11/F12 navigate",
	} {
		if strings.Contains(flat, stale) {
			t.Errorf("shipped protocol still has stale popup instruction %q", stale)
		}
	}
	// The real controls the Marshal may tell the person about.
	for _, want := range []string{"use Stop to stop running work while keeping its worktrees, branches and hand-ins, and Continue to resume it", "Continue is the owner's action: direct them to Ctrl+K Continue or the Web Continue button when offered."} {
		if !strings.Contains(flat, want) {
			t.Errorf("shipped protocol lacks the real control wording %q", want)
		}
	}
}

// The Marshal must label what it saves and know that only owner-confirmed
// memory can be required by the contract.
func TestProtocolNamesMemoryKindsAndOwnerConfirm(t *testing.T) {
	text, err := MarshalProtocol()
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(text), " ")
	for _, want := range []string{
		"Give marshal_memory_candidate_submit a kind: decision, requirement, preference, architecture, done or note.",
		"Memories you save stay agent authority until the owner confirms them; ask the owner to confirm it on the Web Board Memory tab or the Board's Memory view. Never confirm, edit or promote memory yourself. Only owner-confirmed memories can be listed in contract required.",
		"When a confirm or edit makes the accepted contract out of date, read marshal_project_contract_inventory again and submit the contract.",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("shipped protocol lacks %q", want)
		}
	}
	// The Marshal has a shell: the protocol never hands it an owner command.
	for _, banned := range []string{"marshal memory confirm", "marshal memory edit", "marshal memory promote", "review-legacy"} {
		if strings.Contains(flat, banned) {
			t.Errorf("shipped protocol names the owner command %q", banned)
		}
	}
}
