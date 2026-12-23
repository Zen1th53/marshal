package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
)

// Tombstoning owner memory removes what binds workers, so it gets the same
// terminal gate as confirming it. Agent memory binds nothing and stays
// ungated, and the dry run changes nothing and stays open.
func TestMemoryTombstoneOfOwnerMemoryNeedsTheTerminalGate(t *testing.T) {
	repo := cliRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	remember := func(title string) string {
		t.Helper()
		stdout, stderr, code := runCLI(t, repo.Path(), "--json", "memory", "remember", title, title+" body", "--category=decision")
		var receipt struct {
			ID string `json:"id"`
		}
		if code != 0 || json.Unmarshal([]byte(stdout), &receipt) != nil || receipt.ID == "" {
			t.Fatalf("remember %q: code=%d stderr=%q", title, code, stderr)
		}
		return receipt.ID
	}
	owned := remember("Owner rule")
	agent := remember("Agent note")
	confirmed := func() int {
		t.Helper()
		var s app.MemoryStatusReport
		out, errText, code := runCLI(t, repo.Path(), "--json", "memory", "status")
		if code != 0 || json.Unmarshal([]byte(out), &s) != nil {
			t.Fatalf("status: code=%d stderr=%q", code, errText)
		}
		return s.Confirmed
	}

	was := memoryOwnerTerminal
	t.Cleanup(func() { memoryOwnerTerminal = was })
	memoryOwnerTerminal = func(command) bool { return true }
	if _, errText, code := runCLIOwner(t, repo.Path(), memoryConsentToken(owned)+"\n", "memory", "confirm", owned); code != 0 {
		t.Fatalf("owner confirm: code=%d stderr=%q", code, errText)
	}
	if got := confirmed(); got != 1 {
		t.Fatalf("confirmed=%d after the owner confirm", got)
	}

	memoryOwnerTerminal = func(command) bool { return false }
	_, errText, code := runCLIOwner(t, repo.Path(), memoryConsentToken(owned)+"\n", "memory", "tombstone", owned, "--reason=retired")
	if code != 3 || !strings.Contains(errText, "retires owner memory") || !strings.Contains(errText, "Web Board Memory tab") || strings.Contains(errText, "Board's Memory view") {
		t.Fatalf("tombstone of owner memory without a terminal: code=%d stderr=%q", code, errText)
	}
	if got := confirmed(); got != 1 {
		t.Fatalf("a refused tombstone retired owner memory: confirmed=%d", got)
	}
	if out, errText, code := runCLI(t, repo.Path(), "memory", "tombstone", owned, "--reason=retired", "--dry-run"); code != 0 || !strings.Contains(out, "would be tombstoned") {
		t.Fatalf("dry run without a terminal: code=%d out=%q stderr=%q", code, out, errText)
	}
	if _, errText, code := runCLI(t, repo.Path(), "memory", "tombstone", agent, "--reason=not needed"); code != 0 {
		t.Fatalf("tombstone of agent memory without a terminal: code=%d stderr=%q", code, errText)
	}

	memoryOwnerTerminal = func(command) bool { return true }
	if _, errText, code := runCLIOwner(t, repo.Path(), "yes\n", "memory", "tombstone", owned, "--reason=retired"); code != 3 || !strings.Contains(errText, "did not match") {
		t.Fatalf("tombstone with a wrong answer: code=%d stderr=%q", code, errText)
	}
	_, errText, code = runCLIOwner(t, repo.Path(), memoryConsentToken(owned)+"\n", "memory", "tombstone", owned, "--reason=retired")
	if code != 0 || !strings.Contains(errText, "Owner rule body") || !strings.Contains(errText, "Type "+memoryConsentToken(owned)+" to tombstone it") {
		t.Fatalf("owner tombstone: code=%d stderr=%q", code, errText)
	}
	if got := confirmed(); got != 0 {
		t.Fatalf("owner tombstone did not apply: confirmed=%d", got)
	}
}

// The refusal must not tell the reader that the owner is present or that an
// agent cannot pass: a same-user process that allocates a pseudo-terminal
// does pass.
func TestMemoryOwnerGateRefusalClaimsNoOwnerPresence(t *testing.T) {
	repo := cliRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := runCLI(t, repo.Path(), "--json", "memory", "remember", "Use tabs", "Indent with tabs.", "--category=decision")
	var receipt struct {
		ID string `json:"id"`
	}
	if code != 0 || json.Unmarshal([]byte(stdout), &receipt) != nil || receipt.ID == "" {
		t.Fatalf("remember: code=%d stderr=%q", code, stderr)
	}
	_, errText, code := runCLIOwner(t, repo.Path(), memoryConsentToken(receipt.ID)+"\n", "memory", "confirm", receipt.ID)
	if code != 3 {
		t.Fatalf("confirm without a terminal: code=%d stderr=%q", code, errText)
	}
	if strings.Contains(errText, "owner's interactive terminal") || !strings.Contains(errText, "runs only at an interactive terminal") {
		t.Fatalf("refusal overstates the gate: %q", errText)
	}
}

// The user docs and the changelog say what the terminal gate is: a speed bump
// a same-user process passes with a pseudo-terminal, not proof of the owner.
func TestMemoryGateDocsSayItIsNotABoundary(t *testing.T) {
	for _, name := range []string{"memory-and-mcp.md", "CHANGELOG.md"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "docs", name))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(data)), " ")
		for _, false_ := range []string{
			"as from an agent's shell, these commands refuse",
			"It cannot run it without a terminal now",
		} {
			if strings.Contains(text, false_) {
				t.Errorf("docs/%s still claims %q", name, false_)
			}
		}
		if !strings.Contains(text, "pseudo-terminal") {
			t.Errorf("docs/%s does not say a same-user process passes the gate with a pseudo-terminal", name)
		}
	}
}

// Agent-written titles reach human output through list, review-legacy,
// candidates and show: escape sequences and line breaks there could steer the
// terminal or forge a row of owner memory.
func TestMemoryHumanOutputStripsTerminalControl(t *testing.T) {
	ctx := context.Background()
	repo := cliRepo(t)
	if _, err := app.Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	rt, err := app.Open(ctx, repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	const evil = "Evil\x1b]0;pwned\x07\x1b[2J\r\nMEM-forged durable operator decision Forged‮"
	now := time.Now().UTC()
	write := func(id string, lc model.MemoryLifecycle) {
		t.Helper()
		rec := model.MemoryRecordV2{ID: id, ProjectID: rt.ProjectID(), Kind: model.MemoryKindDecision, Lifecycle: lc, Confidence: model.ConfidenceInferred, Authority: model.AuthorityAgent,
			Title: evil, Body: "body of " + id, Scope: string(model.ScopeProject), ScopeID: rt.ProjectID(), ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now,
			Source: model.MemorySource{Kind: "live_mcp", Reference: "marshal"}}
		if err := rt.Store().WriteMemoryV2(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	write("MEM-evil-durable", model.MemoryDurable)
	write("MEM-evil-candidate", model.MemoryCandidate)
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"memory", "list"},
		{"memory", "review-legacy"},
		{"memory", "candidates"},
		{"memory", "show", "MEM-evil-durable"},
	} {
		out, errText, code := runCLI(t, repo.Path(), args...)
		if code != 0 {
			t.Fatalf("%v: code=%d stderr=%q", args, code, errText)
		}
		if strings.ContainsAny(out, "\x1b\x07\r‮") {
			t.Errorf("%v printed terminal control: %q", args, out)
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "MEM-forged") {
				t.Errorf("%v: a title forged its own row: %q", args, out)
			}
		}
		if !strings.Contains(out, "Evil") {
			t.Errorf("%v dropped the title: %q", args, out)
		}
	}
}

// The consent prompt is where the owner types a token against agent-written
// text, so it must sanitise as strictly as list rows: the ID and title cannot
// open a line or reorder it, and the body keeps its line breaks but loses
// escape sequences and format characters.
func TestMemoryConsentPromptStripsTerminalControl(t *testing.T) {
	ctx := context.Background()
	repo := cliRepo(t)
	if _, err := app.Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	rt, err := app.Open(ctx, repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	const id = "MEM-evil-prompt"
	const evil = "Evil\x1b]0;pwned\x07\x1b[2J\r\nMEM-forged durable operator decision Forged‮​"
	now := time.Now().UTC()
	rec := model.MemoryRecordV2{ID: id, ProjectID: rt.ProjectID(), Kind: model.MemoryKindDecision, Lifecycle: model.MemoryDurable, Confidence: model.ConfidenceInferred, Authority: model.AuthorityAgent,
		Title: evil, Body: "first line\n" + evil, Scope: string(model.ScopeProject), ScopeID: rt.ProjectID(), ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now,
		Source: model.MemorySource{Kind: "live_mcp", Reference: "marshal"}}
	if err := rt.Store().WriteMemoryV2(ctx, rec); err != nil {
		t.Fatal(err)
	}
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	was := memoryOwnerTerminal
	t.Cleanup(func() { memoryOwnerTerminal = was })
	memoryOwnerTerminal = func(command) bool { return true }
	token := memoryConsentToken(id)
	for _, step := range []struct {
		verb string
		args []string
	}{
		{"confirm", []string{"memory", "confirm", id}},
		{"tombstone", []string{"memory", "tombstone", id, "--reason=retired"}},
	} {
		_, errText, code := runCLIOwner(t, repo.Path(), token+"\n", step.args...)
		if code != 0 {
			t.Fatalf("%s: code=%d stderr=%q", step.verb, code, errText)
		}
		// The prompt was reached and shows the text.
		if !strings.Contains(errText, "title: Evil") || !strings.Contains(errText, "Type "+token+" to "+step.verb+" it") {
			t.Fatalf("%s: prompt not shown: %q", step.verb, errText)
		}
		if strings.ContainsAny(errText, "\x1b\x07\r‮​") {
			t.Errorf("%s prompt printed terminal control: %q", step.verb, errText)
		}
		for _, line := range strings.Split(errText, "\n") {
			if strings.HasPrefix(line, "title:") && !strings.Contains(line, "Forged") {
				t.Errorf("%s: the title was split across lines: %q", step.verb, errText)
			}
		}
		if !strings.Contains(errText, "first line\nEvil") {
			t.Errorf("%s: the body lost its line breaks: %q", step.verb, errText)
		}
	}
}

// memory edit is its own command: its refusal names it and says where else an
// edit is made, not "memory save" or "Confirm it". review-legacy --confirm
// names itself too.
func TestMemoryEditRefusalNamesTheEditCommand(t *testing.T) {
	repo := cliRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := runCLI(t, repo.Path(), "--json", "memory", "remember", "Use tabs", "Indent with tabs.", "--category=decision")
	var receipt struct {
		ID string `json:"id"`
	}
	if code != 0 || json.Unmarshal([]byte(stdout), &receipt) != nil || receipt.ID == "" {
		t.Fatalf("remember: code=%d stderr=%q", code, stderr)
	}
	was := memoryOwnerTerminal
	t.Cleanup(func() { memoryOwnerTerminal = was })
	memoryOwnerTerminal = func(command) bool { return false }
	_, errText, code := runCLIOwner(t, repo.Path(), memoryConsentToken(receipt.ID)+"\n", "memory", "edit", receipt.ID, "--body=Indent with spaces.")
	if code != 3 {
		t.Fatalf("edit without a terminal: code=%d stderr=%q", code, errText)
	}
	if !strings.Contains(errText, "marshal memory edit makes owner memory") || !strings.Contains(errText, "Edit it on the Web Board Memory tab") {
		t.Fatalf("edit refusal does not name edit: %q", errText)
	}
	if strings.Contains(errText, "memory save") || strings.Contains(errText, "Confirm it") {
		t.Fatalf("edit refusal names another command: %q", errText)
	}
	_, errText, code = runCLIOwner(t, repo.Path(), "", "memory", "review-legacy", "--confirm")
	if code != 3 || !strings.Contains(errText, "marshal memory review-legacy --confirm makes owner memory") {
		t.Fatalf("review-legacy refusal does not name review-legacy: %q", errText)
	}
}

// A record that cannot be tombstoned is refused for its real reason before
// any prompt: the owner is not asked to type a token for a change that would
// fail anyway.
func TestMemoryTombstoneRefusesAnUntombstonableRecordBeforeThePrompt(t *testing.T) {
	repo := cliRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := runCLI(t, repo.Path(), "--json", "memory", "remember", "Owner rule", "Owner rule body", "--category=decision")
	var receipt struct {
		ID string `json:"id"`
	}
	if code != 0 || json.Unmarshal([]byte(stdout), &receipt) != nil || receipt.ID == "" {
		t.Fatalf("remember: code=%d stderr=%q", code, stderr)
	}
	id, token := receipt.ID, memoryConsentToken(receipt.ID)
	was := memoryOwnerTerminal
	t.Cleanup(func() { memoryOwnerTerminal = was })
	memoryOwnerTerminal = func(command) bool { return true }
	if _, errText, code := runCLIOwner(t, repo.Path(), token+"\n", "memory", "confirm", id); code != 0 {
		t.Fatalf("confirm: code=%d stderr=%q", code, errText)
	}
	if _, errText, code := runCLIOwner(t, repo.Path(), token+"\n", "memory", "tombstone", id, "--reason=retired"); code != 0 {
		t.Fatalf("tombstone: code=%d stderr=%q", code, errText)
	}
	// Already tombstoned: with a terminal, no prompt is shown.
	_, errText, code := runCLIOwner(t, repo.Path(), token+"\n", "memory", "tombstone", id, "--reason=again")
	if code == 0 || strings.Contains(errText, "to tombstone it") || !strings.Contains(errText, "can be tombstoned") {
		t.Fatalf("second tombstone at a terminal: code=%d stderr=%q", code, errText)
	}
	// Without a terminal the refusal gives the true reason, not the gate.
	memoryOwnerTerminal = func(command) bool { return false }
	_, errText, code = runCLIOwner(t, repo.Path(), token+"\n", "memory", "tombstone", id, "--reason=again")
	if code == 0 || strings.Contains(errText, "retires owner memory") || !strings.Contains(errText, "can be tombstoned") {
		t.Fatalf("second tombstone without a terminal: code=%d stderr=%q", code, errText)
	}
}

// The docs must not offer /memory inject off as covering the Marshal chat:
// its instructions, with a handoff's confirmed-memory titles, always travel on
// the Claude Code and Codex command line.
func TestMemoryDocsInjectOffDoesNotCoverMarshalChat(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "memory-and-mcp.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(data)), " ")
	if strings.Contains(text, "keep secrets out of memory you confirm, or set `/memory inject off`") {
		t.Error("docs offer /memory inject off as a full mitigation for confirmed memory on argv")
	}
	if !strings.Contains(text, "`/memory inject off` removes only this briefing from the command line: the Marshal chat's instructions, including a handoff's list of confirmed-memory titles, always travel on the command line") {
		t.Error("docs do not say /memory inject off leaves the Marshal chat's instructions on the command line")
	}
}
