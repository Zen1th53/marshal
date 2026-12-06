package cli

import (
	"bytes"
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

// asOwnerTerminal makes the owner gate see an interactive terminal for the
// rest of the test; the typed answers come from runCLIOwner's input.
func asOwnerTerminal(t *testing.T) {
	t.Helper()
	was := memoryOwnerTerminal
	memoryOwnerTerminal = func(command) bool { return true }
	t.Cleanup(func() { memoryOwnerTerminal = was })
}

// runCLIOwner runs the CLI with input as what the owner types.
func runCLIOwner(t *testing.T, root, input string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code = Execute(context.Background(), root, args, strings.NewReader(input), &out, &errBuf)
	return out.String(), errBuf.String(), code
}

func TestT131MemoryCLIAndOperatorWorkflows(t *testing.T) {
	repo := cliRepo(t)
	ctx := context.Background()
	if _, err := app.Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}

	// 1. Help output should document memory command
	var helpBuf bytes.Buffer
	var helpErr bytes.Buffer
	code := Execute(ctx, repo.Path(), []string{"--help"}, strings.NewReader(""), &helpBuf, &helpErr)
	if code != 0 || !strings.Contains(helpBuf.String(), "memory") {
		t.Fatalf("expected memory in help output, code=%d out=%s err=%s", code, helpBuf.String(), helpErr.String())
	}

	// 2. memory status command
	var outBuf bytes.Buffer
	var errBuf bytes.Buffer
	code = Execute(ctx, repo.Path(), []string{"--json", "memory", "status"}, strings.NewReader(""), &outBuf, &errBuf)
	if code != 0 {
		t.Fatalf("memory status failed, code=%d err=%s", code, errBuf.String())
	}
	if !strings.Contains(outBuf.String(), `"version"`) && !strings.Contains(outBuf.String(), `"healthy"`) {
		t.Fatalf("unexpected JSON status output: %s", outBuf.String())
	}

	// 3. Remember survives a process boundary as an inactive candidate.
	var rememberBuf bytes.Buffer
	var rememberErr bytes.Buffer
	code = Execute(ctx, repo.Path(), []string{"--json", "memory", "remember", "SQLite WAL", "journal_mode=WAL"}, strings.NewReader(""), &rememberBuf, &rememberErr)
	if code != 0 {
		t.Fatalf("memory remember failed, code=%d err=%s", code, rememberErr.String())
	}
	if !strings.Contains(rememberBuf.String(), `"REMEMBERED"`) && !strings.Contains(rememberBuf.String(), "REMEMBERED") {
		t.Fatalf("unexpected remember output: %s", rememberBuf.String())
	}
	var remembered struct {
		ID        string `json:"id"`
		Status    string `json:"status"`
		Lifecycle string `json:"lifecycle"`
	}
	if err := json.Unmarshal(rememberBuf.Bytes(), &remembered); err != nil || remembered.ID == "" || remembered.Status != "REMEMBERED" {
		t.Fatalf("invalid remember receipt: %+v, %v, output=%s", remembered, err, rememberBuf.String())
	}
	// Execute closes its runtime on return. A new invocation must still find
	// the exact record that the previous invocation claimed to remember.
	var showBuf bytes.Buffer
	var showErr bytes.Buffer
	code = Execute(ctx, repo.Path(), []string{"--json", "memory", "show", remembered.ID}, strings.NewReader(""), &showBuf, &showErr)
	if code != 0 || !strings.Contains(showBuf.String(), "journal_mode=WAL") {
		t.Fatalf("remember receipt did not survive runtime reopen, code=%d output=%s err=%s", code, showBuf.String(), showErr.String())
	}
	var persisted struct {
		ID        string `json:"id"`
		Lifecycle string `json:"lifecycle"`
		Title     string `json:"title"`
		Body      string `json:"body"`
	}
	if err := json.Unmarshal(showBuf.Bytes(), &persisted); err != nil || persisted.ID != remembered.ID || persisted.Lifecycle != remembered.Lifecycle || persisted.Title != "SQLite WAL" || persisted.Body != "journal_mode=WAL" {
		t.Fatalf("remembered record mismatch after reopen: %+v, %v, output=%s", persisted, err, showBuf.String())
	}
	outBuf.Reset()
	errBuf.Reset()
	code = Execute(ctx, repo.Path(), []string{"--json", "memory", "status"}, strings.NewReader(""), &outBuf, &errBuf)
	var status struct {
		Total int `json:"total"`
	}
	if code != 0 || json.Unmarshal(outBuf.Bytes(), &status) != nil || status.Total != 1 {
		t.Fatalf("memory status lost remembered record, code=%d output=%s err=%s", code, outBuf.String(), errBuf.String())
	}
	runtime, err := app.Open(ctx, repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	events, err := runtime.Store().ListEvents(ctx)
	if err != nil {
		runtime.Close()
		t.Fatal(err)
	}
	runtime.Close()
	approved := false
	for _, event := range events {
		if event.Type == "PERMISSION_DECIDED" && event.Data["kind"] == "memory" && event.Data["object"] == remembered.ID && event.Data["allow"] == true && event.Data["source"] == "operator memory review" {
			approved = true
		}
	}
	if !approved {
		t.Fatal("remembered record lacks a durable operator review decision")
	}

	var recallBuf bytes.Buffer
	var recallErr bytes.Buffer
	code = Execute(ctx, repo.Path(), []string{"--json", "memory", "recall", "SQLite", "WAL"}, strings.NewReader(""), &recallBuf, &recallErr)
	if code != 0 {
		t.Fatalf("memory recall failed, code=%d err=%s", code, recallErr.String())
	}
	var recalled struct {
		Results []struct {
			ID string `json:"id"`
		} `json:"results"`
	}
	if err := json.Unmarshal(recallBuf.Bytes(), &recalled); err != nil || len(recalled.Results) != 1 || recalled.Results[0].ID != remembered.ID {
		t.Fatalf("recall did not return the exact persisted record: %+v, %v, output=%s", recalled, err, recallBuf.String())
	}

	// 4. memory promote dry-run
	var promoteBuf bytes.Buffer
	var promoteErr bytes.Buffer
	code = Execute(ctx, repo.Path(), []string{"--json", "memory", "promote", "MEM-123", "--dry-run"}, strings.NewReader(""), &promoteBuf, &promoteErr)
	if code != 0 {
		t.Fatalf("memory promote dry-run failed, code=%d err=%s", code, promoteErr.String())
	}
	if !strings.Contains(promoteBuf.String(), `"dry_run": true`) && !strings.Contains(promoteBuf.String(), `"dry_run":true`) {
		t.Fatalf("expected dry-run flag in promote output: %s", promoteBuf.String())
	}
}

func TestMemoryListOmitsTombstonedUnlessRequested(t *testing.T) {
	repo := cliRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := runCLI(t, repo.Path(), "memory", "list", "--help")
	if code != 0 || !strings.Contains(stdout, "--include-tombstoned") {
		t.Fatalf("memory list help omits tombstone flag, code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	remember := func(title string) string {
		t.Helper()
		stdout, stderr, code := runCLI(t, repo.Path(), "--json", "memory", "remember", title, title+" body")
		if code != 0 {
			t.Fatalf("remember %q failed, code=%d stderr=%q", title, code, stderr)
		}
		var receipt struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(stdout), &receipt); err != nil || receipt.ID == "" {
			t.Fatalf("invalid remember receipt %q: %v", stdout, err)
		}
		return receipt.ID
	}
	activeID := remember("Active convention")
	tombstonedID := remember("Retired convention")
	if _, stderr, code := runCLI(t, repo.Path(), "memory", "tombstone", tombstonedID, "--reason=retired in test"); code != 0 {
		t.Fatalf("tombstone failed, code=%d stderr=%q", code, stderr)
	}

	type listOutput struct {
		Items []struct {
			ID        string `json:"id"`
			Lifecycle string `json:"lifecycle"`
		} `json:"items"`
	}
	list := func(extra ...string) listOutput {
		t.Helper()
		args := append([]string{"--json", "memory", "list"}, extra...)
		stdout, stderr, code := runCLI(t, repo.Path(), args...)
		if code != 0 {
			t.Fatalf("memory list %v failed, code=%d stderr=%q", extra, code, stderr)
		}
		var result listOutput
		if err := json.Unmarshal([]byte(stdout), &result); err != nil {
			t.Fatalf("invalid memory list output %q: %v", stdout, err)
		}
		return result
	}

	defaultList := list()
	if len(defaultList.Items) != 1 || defaultList.Items[0].ID != activeID {
		t.Fatalf("default list includes inactive records: %+v", defaultList.Items)
	}
	withTombstoned := list("--include-tombstoned")
	lifecycles := make(map[string]string, len(withTombstoned.Items))
	for _, item := range withTombstoned.Items {
		lifecycles[item.ID] = item.Lifecycle
	}
	if len(withTombstoned.Items) != 2 || lifecycles[activeID] == "" || lifecycles[tombstonedID] != "tombstoned" {
		t.Fatalf("explicit tombstone listing is incomplete: %+v", withTombstoned.Items)
	}
}

func TestMemoryRememberInvalidKindListsValidKinds(t *testing.T) {
	repo := cliRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	_, stderr, code := runCLI(t, repo.Path(), "memory", "remember", "Title", "Body", "--kind=unknown")
	if code != 2 {
		t.Fatalf("invalid kind exit code=%d stderr=%q", code, stderr)
	}
	const validKinds = "working, semantic, episodic, decision, procedural, finding, handoff, checkpoint, failure"
	want := `invalid memory kind "unknown"; valid kinds: ` + validKinds
	if !strings.Contains(stderr, want) {
		t.Fatalf("invalid kind error does not list every valid kind: got %q, want substring %q", stderr, want)
	}
}

func TestDocumentedMemoryRecallExample(t *testing.T) {
	repo := cliRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	// Keep this record and query in sync with docs/memory-and-mcp.md.
	stdout, stderr, code := runCLI(t, repo.Path(), "--json", "memory", "remember", "API Style", "All endpoints must return JSON with camelCase keys")
	if code != 0 {
		t.Fatalf("documented remember example failed, code=%d stderr=%q", code, stderr)
	}
	var remembered struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(stdout), &remembered); err != nil || remembered.ID == "" {
		t.Fatalf("invalid remember receipt %q: %v", stdout, err)
	}
	stdout, stderr, code = runCLI(t, repo.Path(), "--json", "memory", "recall", "endpoints return JSON")
	if code != 0 {
		t.Fatalf("documented recall example failed, code=%d stderr=%q", code, stderr)
	}
	var recalled struct {
		Results []struct {
			ID string `json:"id"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(stdout), &recalled); err != nil || len(recalled.Results) != 1 || recalled.Results[0].ID != remembered.ID {
		t.Fatalf("documented recall example did not find its record: %+v, %v, output=%q", recalled, err, stdout)
	}
}

func TestMemoryConfirmEditReviewLegacyCLI(t *testing.T) {
	repo := cliRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	asOwnerTerminal(t)
	run := func(args ...string) string {
		t.Helper()
		stdout, stderr, code := runCLI(t, repo.Path(), append([]string{"--json", "memory"}, args...)...)
		if code != 0 {
			t.Fatalf("memory %v failed, code=%d stderr=%q", args, code, stderr)
		}
		return stdout
	}
	// owner runs a gated command with the typed confirmation.
	owner := func(typed string, args ...string) string {
		t.Helper()
		stdout, stderr, code := runCLIOwner(t, repo.Path(), typed+"\n", append([]string{"--json", "memory"}, args...)...)
		if code != 0 {
			t.Fatalf("memory %v failed, code=%d stderr=%q", args, code, stderr)
		}
		return stdout
	}
	remember := func(title string, extra ...string) string {
		t.Helper()
		var receipt struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(run(append([]string{"remember", title, title + " body"}, extra...)...)), &receipt); err != nil || receipt.ID == "" {
			t.Fatalf("remember %q: %v", title, err)
		}
		return receipt.ID
	}
	decision := remember("Use the canonical store", "--category=decision")
	editable := remember("Prefer small commits")
	legacy := remember("Old convention")

	var status app.MemoryStatusReport
	if err := json.Unmarshal([]byte(run("status")), &status); err != nil || status.AwaitingConfirmation != 3 || status.ByCategory["decision"] != 1 {
		t.Fatalf("status before confirm %+v %v", status, err)
	}

	var confirmed app.MemoryOwnerResult
	if err := json.Unmarshal([]byte(owner(memoryConsentToken(decision), "confirm", decision, "--category=requirement", "--rationale=agreed in review")), &confirmed); err != nil || confirmed.ID != decision || confirmed.Authority != "operator" || confirmed.Category != model.MemoryCategoryRequirement {
		t.Fatalf("confirm %+v %v", confirmed, err)
	}
	if _, stderr, code := runCLI(t, repo.Path(), "memory", "confirm", editable, "--revision=1"); code == 0 || !strings.Contains(stderr, "--digest") {
		t.Fatalf("confirm with a revision but no digest: code=%d stderr=%q", code, stderr)
	}

	if err := os.MkdirAll(filepath.Join(repo.Path(), "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo.Path(), "notes", "commits.md"), []byte("Keep commits small and focused.\nOne change per commit."), 0o600); err != nil {
		t.Fatal(err)
	}
	var edited app.MemoryOwnerResult
	if err := json.Unmarshal([]byte(owner(memoryConsentToken(editable), "edit", editable, "--body-file=notes/commits.md", "--category=preference")), &edited); err != nil || edited.PreviousID != editable || edited.ID == editable || edited.Category != model.MemoryCategoryPreference {
		t.Fatalf("edit %+v %v", edited, err)
	}
	var shown struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if err := json.Unmarshal([]byte(run("show", edited.ID)), &shown); err != nil || shown.Title != "Prefer small commits" || !strings.Contains(shown.Body, "One change per commit.") {
		t.Fatalf("edited record %+v %v", shown, err)
	}

	var list struct {
		Items []app.MemoryOwnerEntry `json:"items"`
	}
	if err := json.Unmarshal([]byte(run("list", "--view=confirmed")), &list); err != nil || len(list.Items) != 2 {
		t.Fatalf("confirmed list %+v %v", list, err)
	}

	var review struct {
		Items     []app.MemoryOwnerEntry `json:"items"`
		Confirmed int                    `json:"confirmed"`
		Notice    string                 `json:"notice"`
	}
	if err := json.Unmarshal([]byte(run("review-legacy")), &review); err != nil || len(review.Items) != 1 || review.Items[0].ID != legacy || review.Confirmed != 0 {
		t.Fatalf("review-legacy %+v %v", review, err)
	}
	human, stderr, code := runCLI(t, repo.Path(), "memory", "review-legacy")
	if code != 0 || !strings.Contains(human, "note (1)") || !strings.Contains(human, legacy) {
		t.Fatalf("review-legacy text code=%d out=%q err=%q", code, human, stderr)
	}
	// No contract is accepted in this project, so none goes out of date.
	if err := json.Unmarshal([]byte(owner("confirm 1", "review-legacy", "--confirm")), &review); err != nil || review.Confirmed != 1 || review.Notice != "" {
		t.Fatalf("review-legacy --confirm %+v %v", review, err)
	}
	if err := json.Unmarshal([]byte(run("status")), &status); err != nil || status.AwaitingConfirmation != 0 || status.Confirmed != 3 {
		t.Fatalf("status after review %+v %v", status, err)
	}

	if _, _, code := runCLI(t, repo.Path(), "memory", "reject", decision); code == 0 {
		t.Fatal("reject of a saved memory succeeded")
	}
	var tombstoned struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(owner(memoryConsentToken(decision), "tombstone", decision, "--reason=superseded by the new layout")), &tombstoned); err != nil || tombstoned.Status != "TOMBSTONED_OK" {
		t.Fatalf("tombstone %+v %v", tombstoned, err)
	}
}

// The owner can still retire task memory from the CLI, also when its task is
// gone: it counts toward the confirmed budget. Confirm still refuses it.
func TestMemoryTombstoneCLIRetiresTaskMemory(t *testing.T) {
	ctx := context.Background()
	repo := cliRepo(t)
	if _, err := app.Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	rt, err := app.Open(ctx, repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	write := func(id string, authority model.MemoryAuthority) {
		t.Helper()
		rec := model.MemoryRecordV2{ID: id, ProjectID: rt.ProjectID(), Kind: model.MemoryKindSemantic, Lifecycle: model.MemoryDurable, Confidence: model.ConfidenceInferred, Authority: authority, Title: "Task rule " + id, Body: "Task-only rule " + id + ".", Scope: "task", ScopeID: "TASK-gone", ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, Source: model.MemorySource{Kind: "live_mcp", Reference: "marshal"}}
		if err := rt.Store().WriteMemoryV2(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	write("MEM-task-owner", model.AuthorityOperator)
	write("MEM-task-agent", model.AuthorityAgent)
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	asOwnerTerminal(t)
	if _, stderr, code := runCLIOwner(t, repo.Path(), memoryConsentToken("MEM-task-agent")+"\n", "memory", "confirm", "MEM-task-agent"); code == 0 || strings.Contains(stderr, "did not match") || strings.Contains(stderr, "interactive terminal") {
		t.Fatalf("confirm of task memory: code=%d stderr=%q", code, stderr)
	}
	var before app.MemoryStatusReport
	if stdout, stderr, code := runCLI(t, repo.Path(), "--json", "memory", "status"); code != 0 || json.Unmarshal([]byte(stdout), &before) != nil || before.Confirmed != 1 {
		t.Fatalf("status before: code=%d stderr=%q %+v", code, stderr, before)
	}
	stdout, stderr, code := runCLIOwner(t, repo.Path(), memoryConsentToken("MEM-task-owner")+"\n", "--json", "memory", "tombstone", "MEM-task-owner", "--reason=task is gone")
	if code != 0 {
		t.Fatalf("tombstone task memory: code=%d stderr=%q", code, stderr)
	}
	var res struct {
		ID     string `json:"memory_id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(stdout), &res); err != nil || res.ID != "MEM-task-owner" || res.Status != "TOMBSTONED_OK" {
		t.Fatalf("tombstone %q %v", stdout, err)
	}
	var status app.MemoryStatusReport
	stdout, stderr, code = runCLI(t, repo.Path(), "--json", "memory", "status")
	if code != 0 {
		t.Fatalf("status: code=%d stderr=%q", code, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), &status); err != nil || status.Confirmed != 0 {
		t.Fatalf("confirmed after tombstone %+v %v", status, err)
	}
}

// Without a terminal (an agent's tool call, a pipe) confirm, edit, promote and
// review-legacy --confirm refuse and change nothing, and a wrong typed answer
// at a terminal refuses too. This is a speed bump, not a boundary: a process
// of the same user that allocates a pseudo-terminal passes it.
func TestMemoryOwnerCommandsNeedTheOwnerAtATerminal(t *testing.T) {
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
	id := receipt.ID
	token := memoryConsentToken(id)
	if err := os.WriteFile(filepath.Join(repo.Path(), "body.md"), []byte("Indent with spaces."), 0o600); err != nil {
		t.Fatal(err)
	}
	gated := [][]string{
		{"memory", "confirm", id},
		{"memory", "edit", id, "--body=Indent with spaces."},
		{"memory", "edit", id, "--body-file=body.md"},
		{"memory", "promote", id},
		{"memory", "review-legacy", "--confirm"},
	}
	status := func() app.MemoryStatusReport {
		t.Helper()
		var s app.MemoryStatusReport
		out, errText, code := runCLI(t, repo.Path(), "--json", "memory", "status")
		if code != 0 || json.Unmarshal([]byte(out), &s) != nil {
			t.Fatalf("status: code=%d stderr=%q", code, errText)
		}
		return s
	}
	// Not a terminal, even with the right answer on stdin.
	for _, args := range gated {
		_, errText, code := runCLIOwner(t, repo.Path(), token+"\n"+"confirm 1\n", args...)
		if code != 3 || !strings.Contains(errText, "interactive terminal") || !strings.Contains(errText, "Web Board Memory tab") {
			t.Fatalf("%v without a terminal: code=%d stderr=%q", args, code, errText)
		}
	}
	if s := status(); s.Confirmed != 0 || s.AwaitingConfirmation != 1 {
		t.Fatalf("a refused command changed memory: %+v", s)
	}
	asOwnerTerminal(t)
	for _, args := range gated {
		_, errText, code := runCLIOwner(t, repo.Path(), "yes\n", args...)
		if code != 3 || !strings.Contains(errText, "did not match") {
			t.Fatalf("%v with a wrong answer: code=%d stderr=%q", args, code, errText)
		}
		if _, errText, code = runCLIOwner(t, repo.Path(), "", args...); code != 3 {
			t.Fatalf("%v with no answer: code=%d stderr=%q", args, code, errText)
		}
	}
	if s := status(); s.Confirmed != 0 || s.AwaitingConfirmation != 1 {
		t.Fatalf("a refused command changed memory: %+v", s)
	}
	// The owner sees the whole record before typing.
	out, errText, code := runCLIOwner(t, repo.Path(), token+"\n", "memory", "confirm", id)
	if code != 0 || !strings.Contains(errText, "Indent with tabs.") || !strings.Contains(errText, "Type "+token) {
		t.Fatalf("owner confirm: code=%d out=%q stderr=%q", code, out, errText)
	}
	if s := status(); s.Confirmed != 1 {
		t.Fatalf("owner confirm did not apply: %+v", s)
	}
}

// Tombstone needs a reason, and its dry run reads the record and makes the
// same checks instead of always reporting success.
func TestMemoryTombstoneCLIReasonAndDryRun(t *testing.T) {
	repo := cliRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	stdout, _, code := runCLI(t, repo.Path(), "--json", "memory", "remember", "Old rule", "Old rule body")
	var receipt struct {
		ID string `json:"id"`
	}
	if code != 0 || json.Unmarshal([]byte(stdout), &receipt) != nil {
		t.Fatalf("remember: %q", stdout)
	}
	if _, stderr, code := runCLI(t, repo.Path(), "memory", "tombstone", receipt.ID); code != 2 || !strings.Contains(stderr, "--reason") {
		t.Fatalf("tombstone without a reason: code=%d stderr=%q", code, stderr)
	}
	if _, stderr, code := runCLI(t, repo.Path(), "memory", "tombstone", "MEM-missing", "--reason=gone", "--dry-run"); code == 0 {
		t.Fatalf("dry run of a missing record succeeded: stderr=%q", stderr)
	}
	out, stderr, code := runCLI(t, repo.Path(), "memory", "tombstone", receipt.ID, "--reason=replaced", "--dry-run")
	if code != 0 || !strings.Contains(out, "would be tombstoned") {
		t.Fatalf("dry run: code=%d out=%q stderr=%q", code, out, stderr)
	}
	if _, stderr, code := runCLI(t, repo.Path(), "memory", "tombstone", receipt.ID, "--reason=replaced"); code != 0 {
		t.Fatalf("tombstone: code=%d stderr=%q", code, stderr)
	}
	if _, stderr, code := runCLI(t, repo.Path(), "memory", "tombstone", receipt.ID, "--reason=again", "--dry-run"); code == 0 {
		t.Fatalf("dry run of a tombstoned record succeeded: stderr=%q", stderr)
	}
}

// The top-level help names every memory owner command.
func TestTopLevelHelpNamesMemoryOwnerCommands(t *testing.T) {
	out, _, _ := runCLI(t, t.TempDir(), "--help")
	for _, sub := range []string{"confirm", "edit", "reject", "review-legacy", "tombstone"} {
		if !strings.Contains(out, "| "+sub+" ") {
			t.Errorf("top-level help omits memory %s", sub)
		}
	}
}

// CLI remember holds the title and body limits owner Edit holds, so it
// never saves a record Edit would then refuse.
func TestMemoryRememberCLIHoldsEditLimits(t *testing.T) {
	repo := cliRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	if _, stderr, code := runCLI(t, repo.Path(), "memory", "remember", strings.Repeat("t", model.MemoryTitleMaxBytes+1), "body"); code != 2 || !strings.Contains(stderr, "title") {
		t.Fatalf("long title: code=%d stderr=%q", code, stderr)
	}
	if _, stderr, code := runCLI(t, repo.Path(), "memory", "write", "Title", strings.Repeat("b", model.MemoryBodyMaxBytes+1)); code != 2 || !strings.Contains(stderr, "body") {
		t.Fatalf("long body: code=%d stderr=%q", code, stderr)
	}
}
