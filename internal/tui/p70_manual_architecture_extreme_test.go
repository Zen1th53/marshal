//go:build !governed

package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// P70: in a fresh Manual project the Board offers no Accept before anything
// is drafted; "Draft the architecture of this project from the code" asked
// in the chat stores revision 1 in seconds with no model, the Board then
// offers "Accept the architecture (rev 1)", the review opens with Accept, and
// the Accept makes it the project's architecture.
func TestP70ManualChatDraftsArchitectureFromCodeAndAccepts(t *testing.T) {
	t.Run("three files", func(t *testing.T) { p70ManualChatDraft(t, p70ThreeFiles) })
	t.Run("few hundred files", func(t *testing.T) { p70ManualChatDraft(t, p70FewHundredFiles) })
}

// p70ThreeFiles is the reproduction's repo: wc.py, test_wc.py, README.md.
func p70ThreeFiles(t *testing.T, root string) int {
	p70Write(t, root, "wc.py", "import sys\n\n\ndef count(text):\n    return len(text.split())\n")
	p70Write(t, root, "test_wc.py", "from wc import count\n\n\ndef test_count():\n    assert count(\"a b\") == 2\n")
	p70Write(t, root, "README.md", "# wc\n\nCounts words.\n")
	return 3
}

// p70FewHundredFiles is 20 Python packages of 16 files and a README.
func p70FewHundredFiles(t *testing.T, root string) int {
	n := 0
	for p := range 20 {
		pkg := fmt.Sprintf("pkg%02d", p)
		p70Write(t, root, pkg+"/__init__.py", "")
		n++
		for f := range 15 {
			body := fmt.Sprintf("def f%d():\n    return %d\n", f, f)
			if p > 0 && f == 0 {
				body = fmt.Sprintf("from pkg%02d import m00\n\n", p-1) + body
			}
			p70Write(t, root, fmt.Sprintf("%s/m%02d.py", pkg, f), body)
			n++
		}
	}
	p70Write(t, root, "README.md", "# mid\n")
	return n + 1
}

func p70Write(t *testing.T, root, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func p70Repo(t *testing.T, session string, write func(*testing.T, string) int) (*Workspace, *app.Runtime, int) {
	t.Helper()
	w, rt := receiptTestWorkspace(t, session)
	root := rt.ProjectRoot()
	files := write(t, root)
	gitOutputInDir(t, root, "add", "-A")
	gitOutputInDir(t, root, "commit", "-m", "fixture")
	return w, rt, files
}

// B, through the real setup order: the work mode is not chosen yet (Auto
// by default), the Board paints and reads the review, then the owner
// chooses Manual. Nothing is drafted and no Accept is offered.
func TestP70FreshManualAfterModeChoiceOffersNoAccept(t *testing.T) {
	w, _, _ := p70Repo(t, "p70-mode-choice", p70ThreeFiles)
	ctx := t.Context()
	w.refreshGates(ctx)
	_ = w.flowInputs()
	if status, err := w.archSrc().ArchitectureStatus(ctx); err != nil || status.Exists {
		t.Fatalf("before the choice: status %+v, %v", status, err)
	}
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	w.workModeChanged(string(marshal.WorkModeManual))
	w.refreshGates(ctx)
	if pending, err := w.readPendingContract(ctx); err != nil || pending != nil {
		t.Fatalf("a revision exists before any request: %+v, %v", pending, err)
	}
	if w.architectureAcceptPending() {
		t.Fatal("Accept offered in a fresh Manual project")
	}
	in := w.flowInputs()
	if line, _ := fromYou(in); strings.Contains(line, "Accept") {
		t.Fatalf("fresh Manual From you = %q", line)
	}
	t.Logf("P70 fresh Manual From you: %q", firstSet(func() string { l, _ := fromYou(in); return l }(), "nothing"))
}

func p70ManualChatDraft(t *testing.T, write func(*testing.T, string) int) {
	w, rt, files := p70Repo(t, "p70-manual-architecture", write)
	ctx := t.Context()
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	w.manualModeSeen.Store(true)
	launch := launchArchitectureBrowser
	t.Cleanup(func() { launchArchitectureBrowser = launch })
	launchArchitectureBrowser = func(context.Context, string) error { return nil }

	// B: a fresh Manual project, nothing asked: no Accept anywhere.
	w.refreshGates(ctx)
	if w.architectureAcceptPending() {
		t.Fatal("a fresh Manual project offers an architecture Accept")
	}
	if line, _ := fromYou(w.flowInputs()); strings.Contains(line, "Accept") {
		t.Fatalf("fresh Manual From you = %q", line)
	}
	if gates := w.ownerGates(nil); len(gates) != 0 {
		t.Fatalf("fresh Manual gates = %+v", gates)
	}

	// A: the chat's architecture stage stores a revision in seconds.
	started := time.Now()
	reply, err := w.manualPlanningCommand(ctx, manualChatStagePrefix+"architecture", "Draft the architecture of this project from the code.", nil)
	elapsed := time.Since(started)
	if err != nil || !strings.Contains(reply, "Revision 1 waits for your Accept") || !strings.Contains(reply, "with no model") {
		t.Fatalf("chat architecture stage: %q, %v", reply, err)
	}
	t.Logf("P70 %d files: chat stage reply after %s: %s", files, elapsed, reply)
	if elapsed > 15*time.Second {
		t.Fatalf("the Manual architecture stage took %s", elapsed)
	}
	if w.manualStage.Load() != nil {
		t.Fatal("the stage mark (\"still drafting\") outlived the stage")
	}
	pending, err := w.readPendingContract(ctx)
	if err != nil || pending == nil || pending.Revision != 1 || pending.Launch != app.StructureLaunch {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	if !w.architectureAcceptPending() {
		t.Fatal("the stored revision is not offered for Accept")
	}
	in := w.flowInputs()
	if line, _ := fromYou(in); line != "Accept the architecture (rev 1)" {
		t.Fatalf("From you after the draft = %q", line)
	}
	t.Logf("P70 Board From you: %s", architectureAcceptLine(in.archRev))

	// The review opens with Accept (not read only) on the stored revision.
	review := w.liveArchitectureReview(ownerGate{contractDigest: pending.Digest})
	if review == nil {
		t.Fatal("no live review for the stored revision")
	}
	state := manualReviewRequest(t, review.URL, false, nil)
	if fmt.Sprint(state["revision"]) != "1" {
		t.Fatalf("review revision = %v", state["revision"])
	}
	t.Logf("P70 review opened on revision %v", state["revision"])

	// The Accept in the review makes it the project's architecture.
	accepted := manualReviewRequest(t, review.URL, true, state)
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, digest := rt.AcceptedArchitecture(ctx); digest != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the Accept did not make the architecture accepted: %+v", accepted)
		}
		time.Sleep(100 * time.Millisecond)
	}
	w.refreshGates(ctx)
	if w.architectureAcceptPending() {
		t.Fatal("Accept is still offered after the revision was accepted")
	}
	_, digest := rt.AcceptedArchitecture(ctx)
	t.Logf("P70 after Accept: accepted digest %s…, Accept no longer offered", digest[:19])
}

// Review finding 1: a failed draft keeps its cause and gives the owner a next
// step, and the chat's manualPlainError shows it whole.
func TestP70DraftFailureNamesCauseAndNextStep(t *testing.T) {
	cause := errors.New("database is locked")
	for _, tc := range []struct {
		what, next string
	}{
		{"Drafting the architecture from the code failed", structureDraftAgainNext},
		{"The pending architecture could not be read", structureDraftReadNext},
	} {
		err := manualPlainError(structureDraftFailure(tc.what, cause, tc.next))
		text := err.Error()
		if !strings.HasPrefix(text, tc.what+": database is locked.") || !strings.HasSuffix(text, tc.next) {
			t.Fatalf("chat text = %q", text)
		}
		if !errors.Is(err, cause) {
			t.Fatalf("the cause is lost: %v", err)
		}
		if !strings.Contains(tc.next, "/marshal architecture") {
			t.Fatalf("next step names no action: %q", tc.next)
		}
		t.Logf("P70 chat failure: %s", text)
	}
}

// Review finding 2: a stored revision whose review could not be prepared is
// not offered for Accept; From you names the failure and the key that tries
// again, and the Accept comes back once the review opens.
func TestP70FailedReviewPreparationOffersNoAccept(t *testing.T) {
	w, _, _ := p70Repo(t, "p70-prepare-failure", p70ThreeFiles)
	ctx := t.Context()
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	w.manualModeSeen.Store(true)
	launch := launchArchitectureBrowser
	t.Cleanup(func() { launchArchitectureBrowser = launch })
	launchArchitectureBrowser = func(context.Context, string) error { return nil }

	if _, err := w.manualPlanningCommand(ctx, manualChatStagePrefix+"architecture", "Draft the architecture of this project from the code.", nil); err != nil {
		t.Fatal(err)
	}
	pending, err := w.readPendingContract(ctx)
	if err != nil || pending == nil {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	// The review goes away and a new try to prepare it fails.
	m := w.marshalSession()
	m.mu.Lock()
	live := m.architecture
	m.architecture = nil
	m.mu.Unlock()
	if live != nil {
		_ = live.Close()
	}
	w.beginStructureReviewPrepare(pending.Digest)
	w.architecturePrepared(pending.Digest, nil, errors.New("the review server could not start"))
	w.refreshGates(ctx)

	if w.architectureAcceptPending() {
		t.Fatal("Accept offered for a revision whose review could not be prepared")
	}
	in := w.flowInputs()
	line, _ := fromYou(in)
	if strings.Contains(line, "Accept the architecture") || !strings.Contains(line, "could not be prepared: the review server could not start.") || !strings.Contains(line, "Press a on the Board to try again") {
		t.Fatalf("From you after a failed preparation = %q", line)
	}
	for _, g := range w.ownerGates(nil) {
		if g.kind == decisionArchitecture && strings.Contains(g.title, "Accept") {
			t.Fatalf("gate still offers Accept: %+v", g)
		}
	}
	t.Logf("P70 From you after a failed preparation: %s", line)

	// The owner's a on the Board (what the line tells them) prepares the
	// review again; once it is up the Accept is offered again.
	// (This fixture has no screen, so the Board's Home key handler is
	// driven directly: handleBoardKey hands a Home rune to it.)
	if !w.handleHomeKey(KeyEvent{Type: KeyRune, Rune: 'a'}) {
		t.Fatal("a on the Board was not taken")
	}
	deadline := time.Now().Add(15 * time.Second)
	for w.liveArchitectureReview(ownerGate{contractDigest: pending.Digest}) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("a on the Board did not prepare the review again; answer %q", dvOutput(w))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !w.architectureAcceptPending() {
		t.Fatal("Accept not offered after the review opened")
	}
	if line, _ := fromYou(w.flowInputs()); line != "Accept the architecture (rev 1)" {
		t.Fatalf("From you after the retry = %q", line)
	}
}

// p70NoAccept fails when anything the owner reads offers an Accept for the
// pending revision: the predicate, From you (terminal and Web read the same
// NOW line) and the gate titles.
func p70NoAccept(t *testing.T, w *Workspace, when string) string {
	t.Helper()
	if w.architectureAcceptPending() {
		t.Fatalf("%s: Accept offered", when)
	}
	line, _ := fromYou(w.flowInputs())
	if strings.Contains(line, "Accept") {
		t.Fatalf("%s: From you = %q", when, line)
	}
	for _, g := range w.ownerGates(nil) {
		if g.kind == decisionArchitecture && strings.Contains(g.title, "Accept") {
			t.Fatalf("%s: gate offers Accept: %+v", when, g)
		}
		if g.kind == decisionArchitecture {
			if d := w.architectureDecision(g, time.Now()); strings.HasPrefix(d.card.Title, "Accept") {
				t.Fatalf("%s: card title = %q", when, d.card.Title)
			}
		}
	}
	return line
}

// p70WaitAccept presses a on the Board and waits until the review of digest
// is up and From you offers the Accept of revision 1.
func p70WaitAccept(t *testing.T, w *Workspace, digest string) {
	t.Helper()
	if !w.handleHomeKey(KeyEvent{Type: KeyRune, Rune: 'a'}) {
		t.Fatal("a on the Board was not taken")
	}
	deadline := time.Now().Add(15 * time.Second)
	for w.liveArchitectureReview(ownerGate{contractDigest: digest}) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("a on the Board did not open the review; answer %q", dvOutput(w))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !w.architectureAcceptPending() {
		t.Fatal("Accept not offered after the review opened")
	}
	if line, _ := fromYou(w.flowInputs()); line != "Accept the architecture (rev 1)" {
		t.Fatalf("From you once the review is up = %q", line)
	}
}

// Rebuild finding 1, reopen: the revision survives a restart, the review and
// the recorded failure do not. The reopened Board offers no Accept until the
// owner's a brings that revision's review up.
func TestP70ReopenAfterFailedPreparationOffersNoAcceptUntilReviewOpens(t *testing.T) {
	w, rt, _ := p70Repo(t, "p70-reopen", p70ThreeFiles)
	ctx := t.Context()
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	w.manualModeSeen.Store(true)
	launch := launchArchitectureBrowser
	t.Cleanup(func() { launchArchitectureBrowser = launch })
	launchArchitectureBrowser = func(context.Context, string) error { return nil }
	start := architectureContractReviewStart
	t.Cleanup(func() { architectureContractReviewStart = start })
	architectureContractReviewStart = func(*Workspace, context.Context, *app.Runtime, string) (*app.ArchitectureReviewSession, error) {
		return nil, errors.New("the review server could not start")
	}
	_, err := w.manualPlanningCommand(ctx, manualChatStagePrefix+"architecture", "Draft the architecture of this project from the code.", nil)
	if err == nil || !strings.Contains(err.Error(), "No Accept is offered until it opens") {
		t.Fatalf("failed preparation in the chat: %v", err)
	}
	pending, err := w.readPendingContract(ctx)
	if err != nil || pending == nil || pending.Revision != 1 {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	p70NoAccept(t, w, "after the failed preparation")
	architectureContractReviewStart = start

	// Reopen: a new workspace on the same project; its memory has no review
	// and no record of the failure, the stored revision is still there.
	status, err := rt.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	re := NewWorkspace(rt.Store(), string(status.Project.ID), "p70-reopened")
	re.workDir = rt.ProjectRoot()
	re.AttachRuntime(rt, projectid.ID(rt.ProjectIdentity()))
	t.Cleanup(re.Close)
	re.manualModeSeen.Store(true)
	re.refreshGates(ctx)
	line := p70NoAccept(t, re, "reopened")
	if !strings.Contains(line, "revision 1 is stored but its review is not open") || !strings.Contains(line, "Press a on the Board") {
		t.Fatalf("reopened From you = %q", line)
	}
	t.Logf("P70 reopened From you: %s", line)
	// The painted Board too: neither Now nor From you speaks of an Accept.
	for _, row := range strings.Split(activeGoalFrameText(re, 120, 40), "\n") {
		if trimmed := strings.TrimSpace(row); (strings.HasPrefix(trimmed, "Now") || strings.HasPrefix(trimmed, "From you")) && strings.Contains(strings.ToLower(trimmed), "accept") {
			t.Fatalf("reopened Board row offers an Accept: %q", trimmed)
		}
	}
	p70WaitAccept(t, re, pending.Digest)
}

// Rebuild finding 1, during the first preparation: a gate refresh while the
// review of the just-stored revision is still being built offers no Accept;
// the Accept comes once that review is up.
func TestP70GateRefreshDuringInitialPreparationOffersNoAccept(t *testing.T) {
	w, _, _ := p70Repo(t, "p70-during-prepare", p70ThreeFiles)
	ctx := t.Context()
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	w.manualModeSeen.Store(true)
	launch := launchArchitectureBrowser
	t.Cleanup(func() { launchArchitectureBrowser = launch })
	launchArchitectureBrowser = func(context.Context, string) error { return nil }
	start := architectureContractReviewStart
	t.Cleanup(func() { architectureContractReviewStart = start })
	entered, release := make(chan struct{}), make(chan struct{})
	architectureContractReviewStart = func(w *Workspace, ctx context.Context, rt *app.Runtime, digest string) (*app.ArchitectureReviewSession, error) {
		close(entered)
		<-release
		return w.startManualContractReview(ctx, rt, digest)
	}
	done := make(chan error, 1)
	go func() {
		_, err := w.manualPlanningCommand(ctx, manualChatStagePrefix+"architecture", "Draft the architecture of this project from the code.", nil)
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("the stage ended before preparing the review: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("the review preparation never started")
	}
	w.refreshGates(ctx)
	pending, _ := w.readPendingContract(ctx)
	if pending == nil {
		close(release)
		t.Fatal("no stored revision while its review is prepared")
	}
	line := p70NoAccept(t, w, "during the first preparation")
	close(release)
	if !strings.Contains(line, "is being prepared") {
		t.Fatalf("From you during preparation = %q", line)
	}
	t.Logf("P70 From you during preparation: %s", line)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !w.architectureAcceptPending() {
		t.Fatal("Accept not offered once the review is up")
	}
	if line, _ := fromYou(w.flowInputs()); line != "Accept the architecture (rev 1)" {
		t.Fatalf("From you once the review is up = %q", line)
	}
}

// A preparation that died is not "being prepared" for ever: after the card's
// 25 s limit From you says it failed and which key tries again.
func TestP70DeadPreparationIsNotStillPreparing(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	c := &gateContract{ID: "notes", Revision: 1, Digest: "sha256:dead"}
	now := time.Now()
	w.gates.prepare = archPrepare{digest: c.Digest, running: true, at: now.Add(-5 * time.Second)}
	if line := w.pendingReviewWait(c, now); !strings.Contains(line, "is being prepared (5.0s)") {
		t.Fatalf("running try = %q", line)
	}
	w.gates.prepare.at = now.Add(-30 * time.Second)
	if line := w.pendingReviewWait(c, now); !strings.Contains(line, "has not started after 25 seconds") || !strings.Contains(line, "Press a on the Board to try again") {
		t.Fatalf("dead try = %q", line)
	}
}

// C: a second order while one stage runs names the running stage and its
// time; once nothing runs, no "still" answer is given.
func TestP70StageRefusalNamesRunningTime(t *testing.T) {
	w := &Workspace{}
	_, release, refusal := w.beginManualStage(context.Background(), "chat:architecture", nil)
	if refusal != "" {
		t.Fatalf("first stage refused: %q", refusal)
	}
	_, _, second := w.beginManualStage(context.WithValue(context.Background(), commandSourceKey{}, commandSourceChat), "chat:architecture", nil)
	if !strings.Contains(second, "still drafting the architecture (running for ") {
		t.Fatalf("refusal = %q", second)
	}
	release()
	if w.manualStage.Load() != nil {
		t.Fatal("the stage mark outlived release")
	}
	_, release, third := w.beginManualStage(context.Background(), "chat:architecture", nil)
	if third != "" {
		t.Fatalf("a stage that ended still refuses: %q", third)
	}
	release()
}

// D: a chat whose provider exited is one Board line with the command that
// starts it again, not a chat the Board goes on offering.
func TestP70ChatEndedLineOnBoard(t *testing.T) {
	in := flowIn{plannerError: marshalChatEndedLine}
	if line, _ := fromYou(in); line != marshalChatEndedLine {
		t.Fatalf("From you with no run = %q", line)
	}
	in.hasRun = true
	in.run.State = marshal.Dispatching
	if line, _ := fromYou(in); line != marshalChatEndedLine {
		t.Fatalf("From you during a run = %q", line)
	}
}
