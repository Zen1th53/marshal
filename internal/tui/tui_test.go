package tui

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestSilenceByDefaultMessageFiltering(t *testing.T) {
	msgs := []model.AgentMessage{
		{ID: "1", Kind: model.MessageQuestion, Content: "Chatter question 1"},
		{ID: "2", Kind: model.MessageAnswer, Content: "Chatter answer 1"},
		{ID: "3", Kind: model.MessageFinding, Content: "Crucial finding on schema"},
		{ID: "4", Kind: model.MessageHandoffProposal, Content: "Handoff to QA for testing"},
		{ID: "5", Kind: model.MessageClaimChallenge, Content: "Disagreement on claim X"},
	}

	filtered := MeaningfulMessages(msgs)

	if len(filtered) != 3 {
		t.Fatalf("expected 3 meaningful messages filtered, got %d", len(filtered))
	}
	for _, m := range filtered {
		if m.Kind == model.MessageQuestion || m.Kind == model.MessageAnswer {
			t.Fatalf("raw chatter %s was not silenced", m.Kind)
		}
	}
}

func TestSecretRedaction(t *testing.T) {
	raw := "Agent sent token Bearer eyJhbGciOiJIUzI1NiJ9.test and secret sk-1234567890abcdef123456 and api_key: 'supersecretpass'"
	redacted := RedactContent(raw, []string{"supersecretpass"})

	if strings.Contains(redacted, "eyJhbGciOiJIUzI1NiJ9.test") {
		t.Fatalf("bearer token leaked: %s", redacted)
	}
	if strings.Contains(redacted, "sk-1234567890abcdef123456") {
		t.Fatalf("sk token leaked: %s", redacted)
	}
	if strings.Contains(redacted, "supersecretpass") {
		t.Fatalf("explicit secret leaked: %s", redacted)
	}
	if !strings.Contains(redacted, "Bearer [REDACTED]") {
		t.Fatalf("expected Bearer [REDACTED] in output: %s", redacted)
	}
	if !strings.Contains(redacted, "sk-[REDACTED]") {
		t.Fatalf("expected sk-[REDACTED] in output: %s", redacted)
	}
}

func TestInteractiveWorkspaceAndCommands(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")

	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	sessionID := "sess-interactive-test"
	ws := NewWorkspace(st, "proj-1", sessionID)

	// List registered providers.
	out, err := ws.ExecuteCommand(ctx, "/roster")
	if err != nil {
		t.Fatalf("execute /roster error: %v", err)
	}
	if !strings.Contains(out, "claude") || !strings.Contains(out, "codex") {
		t.Fatalf("unexpected agents output: %s", out)
	}

	// Test 4: Checkpoint creation
	out, err = ws.ExecuteCommand(ctx, "/checkpoint")
	if err != nil {
		t.Fatalf("execute /checkpoint error: %v", err)
	}
	if !strings.Contains(out, "unavailable") {
		t.Fatalf("unexpected checkpoint output: %s", out)
	}

	// Test 5: Rollback
	out, err = ws.ExecuteCommand(ctx, "/rollback cp-not-created")
	if err != nil {
		t.Fatalf("execute /rollback error: %v", err)
	}
	if out != msgNothingChanged {
		t.Fatalf("unexpected rollback output: %s", out)
	}

	// Test 6: Why explanation
	out, err = ws.ExecuteCommand(ctx, "/why")
	if err != nil {
		t.Fatalf("execute /why error: %v", err)
	}
	if !strings.HasPrefix(out, "ADVISORY ROUTING EXPLANATION (NOT APPLIED):") {
		t.Fatalf("unexpected why output: %s", out)
	}

	// Exercise the workspace run loop with /help and /quit.
	in := strings.NewReader("/help\n/help all\n/quit\n")
	var outBuf bytes.Buffer
	err = ws.Run(ctx, in, &outBuf)
	if err != nil {
		t.Fatalf("Run loop failed: %v", err)
	}
	runOutput := outBuf.String()
	if !strings.Contains(runOutput, "Talk to the Marshal: /marshal chat") || !strings.Contains(runOutput, "/help all") {
		t.Fatalf("expected short overview in Run output:\n%s", runOutput)
	}
	if !strings.Contains(runOutput, "MARSHAL Terminal Workspace Commands") {
		t.Fatalf("expected /help text in Run output:\n%s", runOutput)
	}
	if !strings.Contains(runOutput, "/roster") {
		t.Fatalf("expected full help output in Run:\n%s", runOutput)
	}
	if !strings.Contains(runOutput, "Exiting MARSHAL terminal workspace") {
		t.Fatalf("expected exit notice in Run output:\n%s", runOutput)
	}
}

func TestFrameApprovalsSection(t *testing.T) {
	th := NewTheme(ThemeDefault, true, true)
	c := NewComposer(th)
	state := UIState{
		ProjectID: "proj-test",
		PendingApprovals: []model.Approval{
			{
				ID:          "apr-99",
				Operation:   model.FilesystemWrite,
				Target:      "internal/core.go",
				RequestedBy: "codex",
				Status:      model.ApprovalRequested,
			},
		},
	}

	frame := BuildFrame(state, th, "", c, nil, 80, 30)
	joined := strings.Join(frame.Body, "\n")
	if !strings.Contains(joined, "Pending Approvals") {
		t.Fatalf("expected Pending Approvals in frame body:\n%s", joined)
	}
	if !strings.Contains(joined, "apr-99") || !strings.Contains(joined, "/approve apr-99") {
		t.Fatalf("expected apr-99 and approval action in body:\n%s", joined)
	}
}

func TestFrameScrollOffsetAndIndicator(t *testing.T) {
	th := NewTheme(ThemeDefault, true, true)
	c := NewComposer(th)
	state := UIState{
		ProjectID: "proj-test",
	}

	frame := BuildFrame(state, th, "", c, nil, 80, 20)
	frame.ScrollOffset = 5
	frame.UnreadCount = 3
	lines, _ := frame.Lines(80, 20)

	foundIndicator := false
	for _, l := range lines {
		if strings.Contains(l, "5 lines scrolled") && strings.Contains(l, "3 new events") {
			foundIndicator = true
			break
		}
	}
	if !foundIndicator {
		t.Fatalf("expected scroll indicator in lines:\n%s", strings.Join(lines, "\n"))
	}
}
