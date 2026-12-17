//go:build linux

package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestMarshalArchitectureProposalGrammarIsStrict(t *testing.T) {
	valid := `MARSHAL_PROPOSAL {"action":"architecture","reason":"Owner architecture request"}`
	proposal, err := parseMarshalProposal(valid)
	if err != nil || proposal.command() != "/marshal architecture" {
		t.Fatalf("valid architecture proposal refused: %+v %v", proposal, err)
	}
	for _, invalid := range []string{
		`MARSHAL_PROPOSAL {"action":"architecture"}`,
		`MARSHAL_PROPOSAL {"action":"architecture","reason":""}`,
		`MARSHAL_PROPOSAL {"action":"architecture","reason":true}`,
		`MARSHAL_PROPOSAL {"action":"architecture","reason":"Owner","action":"approve"}`,
		`MARSHAL_PROPOSAL {"action":"architecture","reason":"Owner","path":"/tmp/foreign"}`,
		`MARSHAL_PROPOSAL {"action":"architecture","reason":"Owner"} trailing`,
	} {
		if _, err := parseMarshalProposal(invalid); err == nil {
			t.Fatalf("invalid proposal accepted: %s", invalid)
		}
	}
}

func TestMarshalArchitectureSingletonSurvivesCommandDeadlineAndStopsWithWorkspace(t *testing.T) {
	// The test drives the browser path; MARSHAL_WEB_OPEN=0 in the caller's
	// environment would keep the browser closed and change the reply.
	t.Setenv("MARSHAL_WEB_OPEN", "")
	w, rt := realControlWorkspace(t, "SESSION-architecture-lifecycle", false)
	m := w.marshalSession()
	entered, release, opened := make(chan context.Context, 1), make(chan struct{}), make(chan string, 4)
	// A failure before release is closed must not leave the generation
	// blocked: the workspace's Close waits for it.
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	var starts atomic.Int32
	m.architectureStart = func(ctx context.Context, provider, goal string) (*app.ArchitectureReviewSession, error) {
		starts.Add(1)
		entered <- ctx
		<-release
		return &app.ArchitectureReviewSession{URL: "http://127.0.0.1:12345/?token=fixture-only", Done: make(chan struct{})}, nil
	}
	m.architectureBrowser = func(ctx context.Context, url string) error { opened <- url; return ctx.Err() }
	commandCtx, cancel := context.WithCancel(context.Background())
	message, err := w.cmd.handleMarshal(commandCtx, []string{"architecture"})
	if err != nil || !strings.Contains(message, "view-only") {
		t.Fatalf("architecture command failed: %s %v", message, err)
	}
	workerCtx := <-entered
	cancel()
	if workerCtx.Err() != nil {
		t.Fatal("command cancellation terminated the managed architecture generation")
	}
	if _, deadline := workerCtx.Deadline(); deadline {
		t.Fatal("architecture worker inherited command's short deadline")
	}
	if _, err = w.marshalArchitecture(context.Background(), "", "runtime:second"); err != nil {
		t.Fatal(err)
	}
	releaseOnce.Do(func() { close(release) })
	var first string
	select {
	case first = <-opened:
		assertArchitectureBoardTarget(t, first, "http://127.0.0.1:12345/?token=fixture-only")
	case <-time.After(3 * time.Second):
		t.Fatal("ready architecture was not opened")
	}
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		m.mu.Lock()
		ready := m.architecture != nil
		m.mu.Unlock()
		if ready {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if _, err = w.marshalArchitecture(context.Background(), "", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case again := <-opened:
		assertArchitectureBoardTarget(t, again, "http://127.0.0.1:12345/?token=fixture-only")
		if again == first {
			t.Fatal("reopening reused the Board link")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("existing view was not reused")
	}
	if starts.Load() != 1 {
		t.Fatalf("singleton generated %d model sessions", starts.Load())
	}
	if _, err = w.marshalArchitecture(context.Background(), "Silently replace the graph", ""); err == nil {
		t.Fatal("existing graph replaced without selected browser feedback")
	}
	if !w.permissions.queue.Empty() || mustCount(t, rt.Store(), "tasks") != 0 || len(m.approvals) != 0 {
		t.Fatal("architecture view granted authority or dispatched tasks")
	}
	w.Close()
	if !errors.Is(workerCtx.Err(), context.Canceled) {
		t.Fatal("workspace close did not cancel architecture lifetime")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.architecture != nil {
		t.Fatal("closed workspace retained live architecture session")
	}
}

func TestBoardAOpensProjectArchitectureBetweenGoals(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-architecture-key", false)
	if _, err := w.ExecuteCommand(t.Context(), "/marshal settings work-mode auto"); err != nil {
		t.Fatal(err)
	}
	w.screen = NewScreen(NewTerminal(strings.NewReader(""), &strings.Builder{}))
	w.homeBoard = true
	w.endOpening()
	opened := make(chan string, 1)
	m := w.marshalSession()
	m.architectureStart = func(context.Context, string, string) (*app.ArchitectureReviewSession, error) {
		return &app.ArchitectureReviewSession{URL: "http://127.0.0.1/architecture", Done: make(chan struct{})}, nil
	}
	m.architectureBrowser = func(_ context.Context, url string) error { opened <- url; return nil }
	w.runBoardAction(t.Context(), "architecture.browse")
	select {
	case link := <-opened:
		assertArchitectureBoardTarget(t, link, "")
	case <-time.After(3 * time.Second):
		t.Fatal("Architecture action did not open the architecture")
	}
	w.Close()
}

func TestMarshalArchitectureUnboundSourcesCannotOpenBrowser(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-architecture-unbound", false)
	var calls atomic.Int32
	m := w.marshalSession()
	m.architectureStart = func(context.Context, string, string) (*app.ArchitectureReviewSession, error) {
		calls.Add(1)
		return nil, errors.New("fixture should not execute")
	}
	line := `MARSHAL_PROPOSAL {"action":"architecture","reason":"Owner architecture request"}`
	w.observeMarshalProposals(importer.SessionTranscript{SessionID: "unbound", Messages: []importer.Message{{Role: "assistant", Content: line}}})
	directory := filepath.Join(rt.ProjectRoot(), statepath.DirName, "proposals")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "unbound.json"), []byte(strings.TrimPrefix(line, marshalProposalPrefix)), 0600); err != nil {
		t.Fatal(err)
	}
	w.observeMarshalProposalFiles(rt.ProjectRoot())
	if calls.Load() != 0 || !w.permissions.queue.Empty() {
		t.Fatal("unbound text/file opened architecture or raised an approval popup")
	}
	if pending, err := rt.Store().PendingMarshalProposals(t.Context(), w.projectID); err != nil || len(pending) != 0 {
		t.Fatalf("rejected unbound proposal stayed pending: %+v %v", pending, err)
	}
}

func TestMarshalArchitectureBoundNativeFileWaitsForOwnerAndPersistsResolution(t *testing.T) {
	w, rt := realControlWorkspace(t, "SESSION-architecture-native", false)
	opened := make(chan string, 2)
	var starts atomic.Int32
	m := w.marshalSession()
	m.architectureStart = func(ctx context.Context, provider, goal string) (*app.ArchitectureReviewSession, error) {
		starts.Add(1)
		return &app.ArchitectureReviewSession{URL: "http://127.0.0.1:12345/?token=fixture-only", Done: make(chan struct{})}, nil
	}
	m.architectureBrowser = func(ctx context.Context, url string) error { opened <- url; return nil }
	w.tmuxMu.Lock()
	w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{role: "marshal-chat", state: "working", sessionID: "fixture-bound-session"}
	w.tmuxMu.Unlock()
	directory := filepath.Join(rt.ProjectRoot(), statepath.DirName, "proposals")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "architecture.json"), []byte(`{"action":"architecture","reason":"Owner architecture request"}`), 0600); err != nil {
		t.Fatal(err)
	}
	w.observeMarshalProposalFiles(rt.ProjectRoot())
	m.mu.Lock()
	starting := m.architectureStarting
	m.mu.Unlock()
	if starting || starts.Load() != 0 || !w.hasDeferredArchitecture() {
		t.Fatal("the startup proposal should wait for the owner without starting a draft")
	}
	for _, note := range w.noteList() {
		if strings.Contains(note.Text, "Architecture view failed") {
			t.Fatalf("startup reported an unsolicited failure: %q", note.Text)
		}
	}
	if _, err := w.cmd.handleMarshal(t.Context(), []string{"architecture"}); err != nil {
		t.Fatal(err)
	}
	select {
	case link := <-opened:
		assertArchitectureBoardTarget(t, link, "")
	case <-time.After(3 * time.Second):
		t.Fatal("owner command did not open the architecture")
	}
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		pending, err := rt.Store().PendingMarshalProposals(t.Context(), w.projectID)
		if err != nil {
			t.Fatal(err)
		}
		if len(pending) == 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	w.observeMarshalProposalFiles(rt.ProjectRoot())
	if starts.Load() != 1 {
		t.Fatalf("native proposal replay generated %d views", starts.Load())
	}
	select {
	case url := <-opened:
		t.Fatalf("the Marshal's request opened the owner's browser: %s", url)
	default:
	}
	if pending, err := rt.Store().PendingMarshalProposals(t.Context(), w.projectID); err != nil || len(pending) != 0 {
		t.Fatalf("opened proposal never resolved: %+v %v", pending, err)
	}
	if !w.permissions.queue.Empty() || mustCount(t, rt.Store(), "tasks") != 0 {
		t.Fatal("architecture native proposal conferred task/permission authority")
	}
}

// A proposal arriving before or during requirements intake is offered once the
// owner confirms the requirements. The owner then opens the review.
func TestMarshalArchitectureHeldUntilRequirementsConfirmed(t *testing.T) {
	t.Run("while requirements card is open", func(t *testing.T) {
		w, rt := realControlWorkspace(t, "SESSION-arch-held-card", false)
		w.attachNativeChat(newFakeChatTransport(), rt.ProjectRoot(), nil, nil, nil, nil, "", false)
		opened := make(chan string, 2)
		var starts atomic.Int32
		m := w.marshalSession()
		m.architectureStart = func(ctx context.Context, provider, goal string) (*app.ArchitectureReviewSession, error) {
			starts.Add(1)
			return &app.ArchitectureReviewSession{URL: "http://127.0.0.1:12345/?token=fixture-only", Done: make(chan struct{})}, nil
		}
		m.architectureBrowser = func(ctx context.Context, url string) error { opened <- url; return nil }
		w.tmuxMu.Lock()
		w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{role: "marshal-chat", state: "working", sessionID: "fixture-bound-session"}
		w.tmuxMu.Unlock()
		if _, err := w.webBoardServer(); err != nil {
			t.Fatalf("start the test Web Board: %v", err)
		}

		rp, err := parseMarshalProposal(reqProposalLine(fullReqCard))
		if err != nil {
			t.Fatal(err)
		}
		w.openRequirements(rp)

		dir := filepath.Join(rt.ProjectRoot(), statepath.DirName, "proposals")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "arch-early.json"), []byte(`{"action":"architecture","reason":"Review the architecture"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		w.observeMarshalProposalFiles(rt.ProjectRoot())

		if starts.Load() != 0 {
			t.Fatalf("architecture started before requirements confirmation: starts=%d", starts.Load())
		}
		if gates := w.ownerGates(nil); len(gates) != 0 {
			t.Fatalf("architecture gate shown before requirements confirmation: %+v", gates)
		}

		// Owner confirms the requirements card: the held request is now offered.
		w.confirmRequirements()
		gates := w.ownerGates(nil)
		if len(gates) != 1 || gates[0].kind != "architecture" || gates[0].summary != "Review the architecture" {
			t.Fatalf("held architecture was not offered after confirmation: %+v", gates)
		}

		// The card's a (the Web Board's button) opens the architecture in the browser and resolves it.
		if !w.handleV2CardKey(KeyEvent{Type: KeyRune, Rune: 'a'}) {
			t.Fatal("a did not open the offered architecture")
		}
		target := waitForArchitectureGateBrowser(t, w, opened)
		assertArchitectureBoardTarget(t, target, "")
		// The worker records the open after clearing the gate and resolving
		// the proposal. Read the durable state after that notification.
		waitForArchitectureGateRepaint(t, w, "architecture opened activity", func() bool {
			return slices.ContainsFunc(w.noteList(), func(note boardNote) bool {
				return note.Text == architectureOpenedNote(target)
			})
		})
		pending, err := rt.Store().PendingMarshalProposals(t.Context(), w.projectID)
		if gates := w.ownerGates(nil); err != nil || len(pending) != 0 || len(gates) != 0 {
			t.Fatalf("architecture offer did not clear/resolve after opening: gates=%+v pending=%+v err=%v", gates, pending, err)
		}
	})

	t.Run("before the requirements card opens", func(t *testing.T) {
		w, rt := realControlWorkspace(t, "SESSION-arch-held-goal", false)
		w.attachNativeChat(newFakeChatTransport(), rt.ProjectRoot(), nil, nil, nil, nil, "", false)
		opened := make(chan string, 2)
		var goalReady atomic.Bool
		m := w.marshalSession()
		m.architectureStart = func(ctx context.Context, provider, goal string) (*app.ArchitectureReviewSession, error) {
			if !goalReady.Load() {
				return nil, model.ErrGoalNotFound
			}
			return &app.ArchitectureReviewSession{URL: "http://127.0.0.1:12345/?token=fixture-only", Done: make(chan struct{})}, nil
		}
		m.architectureBrowser = func(ctx context.Context, url string) error { opened <- url; return nil }
		w.tmuxMu.Lock()
		w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{role: "marshal-chat", state: "working", sessionID: "fixture-bound-session"}
		w.tmuxMu.Unlock()
		if _, err := w.webBoardServer(); err != nil {
			t.Fatalf("start the test Web Board: %v", err)
		}

		dir := filepath.Join(rt.ProjectRoot(), statepath.DirName, "proposals")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "arch-early.json"), []byte(`{"action":"architecture","reason":"Inspect layered layout"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		w.observeMarshalProposalFiles(rt.ProjectRoot())

		if !w.hasDeferredArchitecture() {
			t.Fatal("the architecture proposal was not held")
		}
		if gates := w.ownerGates(nil); len(gates) != 0 {
			t.Fatalf("architecture offered before requirements confirmation: %+v", gates)
		}

		// Requirements card opens and is confirmed -> Board offers the held request.
		rp, err := parseMarshalProposal(reqProposalLine(fullReqCard))
		if err != nil {
			t.Fatal(err)
		}
		w.openRequirements(rp)
		goalReady.Store(true)
		w.confirmRequirements()

		gates := w.ownerGates(nil)
		if len(gates) != 1 || gates[0].kind != "architecture" {
			t.Fatalf("held architecture was not offered after confirmation: %+v", gates)
		}
		if !w.handleV2CardKey(KeyEvent{Type: KeyRune, Rune: 'a'}) {
			t.Fatal("a did not open the offered architecture")
		}
		assertArchitectureBoardTarget(t, waitForArchitectureGateBrowser(t, w, opened), "")
	})
}

// These tests synchronize with the opener and repaint notifications. The
// deadline only bounds a failure when the expected event never arrives.
const architectureGateTestTimeout = 30 * time.Second

func waitForArchitectureGateBrowser(t *testing.T, w *Workspace, opened <-chan string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), architectureGateTestTimeout)
	defer cancel()
	select {
	case target := <-opened:
		return target
	case <-ctx.Done():
		t.Fatalf("architecture browser opener was not called: %s", lastOutput(w))
		return ""
	}
}

func waitForArchitectureGateRepaint(t *testing.T, w *Workspace, event string, ready func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), architectureGateTestTimeout)
	defer cancel()
	for !ready() {
		select {
		case <-w.repaint:
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %s", event, lastOutput(w))
		}
	}
}
