//go:build !governed

package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/store"
)

// claudeArgsConfined reports Marshal's read-only Claude settings on argv.
func claudeArgsConfined(args []string) bool {
	return slices.Contains(args, "--restricted") || slices.Contains(args, "--tools") || mfPair(args, "--permission-mode", "dontAsk")
}

// In the default edition's Manual mode every provider's Marshal chat starts
// like the provider's own CLI: no read-only sandbox, no shell-less tool
// list, no "never ask" approval, in the project directory. Auto keeps them.
func TestManualChatLaunchHasNoReadOnlySettings(t *testing.T) {
	t.Setenv("MARSHAL_MCP_BINARY", "/bin/marshal")
	// Antigravity's launch needs its MCP host; its free launch is covered
	// through the Workspace in TestManualChatWorkspaceLaunchIsFree.
	for _, provider := range []string{"codex", "claude", "opencode"} {
		for _, free := range []bool{false, true} {
			root := t.TempDir()
			policy := marshalChatPolicy{Rights: marshal.RightsReadOnly, ManualFree: free}
			args, _, dir, err := prepareMarshalLaunchFor(provider, root, nil, "MARSHAL PROTOCOL\nmandatory", false, policy)
			if err != nil {
				t.Fatalf("%s free=%v: %v", provider, free, err)
			}
			dir.remove()
			switch provider {
			case "codex":
				if mfCodexSandbox(args) == free || slices.Contains(args, "--cd") == free {
					t.Fatalf("codex free=%v: planner sandbox on argv: %q", free, args)
				}
				// The free chat is the owner's own Codex configuration:
				// no approval or sandbox setting of Marshal's, while
				// Marshal's MCP tool approval stays.
				if free && (codexConfigOverrides(args, "approval_policy") || codexConfigOverrides(args, "sandbox_mode") || codexConfigOverrides(args, "default_permissions") || codexArgsHave(args, "-a", "--ask-for-approval", "-s", "--sandbox")) {
					t.Fatalf("free codex chat overrides the owner's approval or sandbox: %q", args)
				}
				if !mfPair(args, "-c", codexMarshalToolApproval) {
					t.Fatalf("codex free=%v: Marshal's MCP tool approval missing: %q", free, args)
				}
				if !free && !codexConfigOverrides(args, "approval_policy") {
					t.Fatalf("Auto codex chat lost its approval policy: %q", args)
				}
			case "claude":
				if claudeArgsConfined(args) == free {
					t.Fatalf("claude free=%v: read-only settings on argv: %q", free, args)
				}
				// MARSHAL's private state stays out of reach either way.
				at := slices.Index(args, "--settings")
				if at < 0 || !strings.Contains(args[at+1], "state.db") {
					t.Fatalf("claude free=%v: state files not denied: %q", free, args)
				}
			}
			// Switching back to Auto never adopts a free launch: the
			// reattach check (confineMarshalChat by the rights) refuses
			// it or would change it, so the chat restarts confined.
			if free && (provider == "codex" || provider == "claude") {
				checked, err := confineMarshalChat(provider, root, slices.Clone(args), marshal.RightsReadOnly)
				if err == nil && slices.Equal(checked, args) {
					t.Fatalf("%s: an Auto reattach would keep the free chat: %q", provider, args)
				}
			}
			if marshalChatArgsConfined(provider, args) == free && (provider == "codex" || provider == "claude") {
				t.Fatalf("%s free=%v: confinement detection disagrees: %q", provider, free, args)
			}
			// A rebuilt free launch is left as it is, so a reattach keeps it.
			if free {
				again, err := confineMarshalChatFor(provider, root, slices.Clone(args), policy)
				if err != nil || !slices.Equal(again, args) {
					t.Fatalf("%s: free launch not stable on reattach: %q -> %q, %v", provider, args, again, err)
				}
			}
		}
	}
}

// The Workspace launch, the launch decision, the guard's record of what
// stops the chat and the permission adapter all follow the saved mode:
// Auto stays read-only, Manual is free, with read-only or small-tasks rights.
func TestManualChatWorkspaceLaunchIsFree(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "SESSION-manual-free-launch")
	ctx := t.Context()
	root := t.TempDir()
	commit := permission.Request{Kind: app.MarshalToolPermissionKind, Object: "Bash git commit -am change"}

	args, err := w.confineWorkspaceMarshalChat(ctx, "codex", root, []string{"Hello."})
	if err != nil || !mfCodexSandbox(args) {
		t.Fatalf("Auto codex chat not read-only: %q, %v", args, err)
	}
	if d := w.evaluatePermissionToolBoundary(ctx, commit, "operator inbox; action=a"); d.Allowed {
		t.Fatalf("Auto allowed a chat commit outside a run: %+v", d)
	}

	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	for _, rights := range []marshal.ExecutionRights{marshal.RightsReadOnly} {
		for _, provider := range []string{"codex", "claude", "opencode", "antigravity"} {
			args, err := w.confineWorkspaceMarshalChat(ctx, provider, root, []string{"Hello."})
			if err != nil {
				t.Fatalf("%s %s: Manual chat launch refused: %v", rights, provider, err)
			}
			if mfCodexSandbox(args) || claudeArgsConfined(args) {
				t.Fatalf("%s %s: Manual chat confined: %q", rights, provider, args)
			}
			w.guard.mu.Lock()
			writes, decision := w.guard.marshalWrites, w.guard.confinement
			w.guard.mu.Unlock()
			if writes != marshalWritesAllowed || decision.Mechanism != confinementManualOwn || !decision.AllowProjectExec || !decision.AllowGitWrite {
				t.Fatalf("%s %s: guard told %v, decision %+v", rights, provider, writes, decision)
			}
			if _, err := confineMarshalCommandFor(ctx, provider, root, w.marshalChatPolicy(ctx), []string{provider}); err != nil {
				t.Fatalf("%s %s: Manual chat command refused: %v", rights, provider, err)
			}
		}
		// The owner's own allow of a commit or an edit stands; an answer
		// that is not his keeps the read-only checks.
		for _, object := range []string{"Bash git commit -am change", "Bash git push", "Edit main.go", "Bash go test ./..."} {
			req := permission.Request{Kind: app.MarshalToolPermissionKind, Object: object}
			if d := w.evaluatePermissionToolBoundary(ctx, req, "operator inbox; action=a"); !d.Allowed {
				t.Fatalf("%s: owner-allowed %q refused in Manual: %+v", rights, object, d)
			}
		}
		if d := w.evaluatePermissionToolBoundary(ctx, commit, "marshal"); d.Allowed && rights == marshal.RightsReadOnly {
			t.Fatalf("a commit allowed by no owner answer passed: %+v", d)
		}
	}

	// Back to Auto: the next launch is confined again.
	setWorkModeQuietly(t, w, marshal.WorkModeAuto)
	args, err = w.confineWorkspaceMarshalChat(ctx, "codex", root, []string{"Hello."})
	if err != nil || !mfCodexSandbox(args) {
		t.Fatalf("Auto after Manual: codex chat not read-only again: %q, %v", args, err)
	}
	if d := w.evaluatePermissionToolBoundary(ctx, commit, "operator inbox; action=a"); d.Allowed {
		t.Fatalf("Auto after Manual allowed a chat commit outside a run: %+v", d)
	}
}

// A plan imported in Manual never types the approval JSON into the chat;
// Auto still wakes the Marshal for it.
func TestManualPlanImportSendsNoApprovalNudge(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "SESSION-manual-import")
	var notices []string
	w.draftTell = func(s string) { notices = append(notices, s) }
	w.afterPlanImported("RUN-1", 2)
	if len(notices) != 1 || !strings.Contains(notices[0], `"action":"approve"`) {
		t.Fatalf("Auto import did not wake the Marshal: %q", notices)
	}
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	w.afterPlanImported("RUN-2", 2)
	if len(notices) != 1 {
		t.Fatalf("Manual import typed into the chat: %q", notices)
	}
}

// A run's start and pause are told to the Marshal chat in Auto only. With the
// project in Manual nothing is typed, even for a run that was approved while
// the project was still in Auto.
func TestManualProjectTypesNoRunStartOrPauseNotice(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "SESSION-manual-run-notices")
	told := make(chan string, 4)
	w.draftTell = func(s string) { told <- s }
	pause := &marshal.Pause{Reason: "Marshal could not review the handed-in work.", Code: marshal.CodeReviewFailed, NoticeID: "run:RUN-1:pause:1"}
	w.noteRunMoved(runNoticePanel("RUN-1", marshal.Approved, marshal.WorkModeAuto, nil), runNoticePanel("RUN-1", marshal.Dispatching, marshal.WorkModeAuto, nil))
	if got := nextRunNotice(t, told); !strings.Contains(got, "The run started") {
		t.Fatalf("Auto start notice: %q", got)
	}
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	w.noteRunMoved(runNoticePanel("RUN-2", marshal.Approved, marshal.WorkModeAuto, nil), runNoticePanel("RUN-2", marshal.Dispatching, marshal.WorkModeAuto, nil))
	w.noteRunMoved(runNoticePanel("RUN-2", marshal.Dispatching, marshal.WorkModeAuto, nil), runNoticePanel("RUN-2", marshal.AwaitingUser, marshal.WorkModeAuto, pause))
	noRunNotice(t, told, "the project is in Manual")
}

// The default edition's decision matrix is unchanged for Auto: ManualFree
// is off in every row it records.
func TestManualFreeOnlyInDefaultEdition(t *testing.T) {
	for _, edition := range []string{"default", "governed"} {
		for _, surface := range []marshalBoundarySurface{surfaceWorkspaceNativeLaunch, surfaceWorkspaceNativeReattach, surfaceTmuxExecution, surfacePermissionAdapter} {
			d := evaluateMarshalConfinement(marshalConfinementRequest{Edition: edition, Platform: "darwin", Surface: surface, Provider: "claude", Rights: marshal.RightsReadOnly, ManualFree: true, ExplicitOperatorGrant: true, OwnerAnswer: true, ToolName: "Bash", Command: "git commit -am x"})
			if (d.Mechanism == confinementManualOwn) != (edition == "default") {
				t.Fatalf("%s %s: mechanism %s", edition, surface, d.Mechanism)
			}
		}
	}
	for _, row := range marshalBoundaryMatrix() {
		if row.Mechanism == confinementManualOwn {
			t.Fatalf("the Auto boundary matrix records a Manual row: %+v", row)
		}
	}
}

// In Manual the owner's allow of a chat commit reaches the provider as an
// allow, as in the provider's own CLI.
func TestManualOwnerApprovedCommitReachesProvider(t *testing.T) {
	w, _, root := outsideRunWorkspaceFixture(t, "SESSION-manual-commit")
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	tr := newOutsideRunChatTransport("sess-manual-commit")
	w.attachNativeChat(tr, root, nil, nil, nil, nil, "", false)
	w.routeChatAsk(chattransport.PermissionAsk{ID: "toolu_commit", Provider: "claude", ToolName: "Bash", Summary: "git commit -am 'owner asked'"})
	items := w.boardInbox()
	if len(items) != 1 {
		t.Fatalf("inbox %d items", len(items))
	}
	if err := w.decidePermission(context.Background(), items[0].Request, true, "operator inbox; action=a"); err != nil {
		t.Fatalf("owner-approved commit refused in Manual: %v", err)
	}
	if d, ok := tr.decisionFor("toolu_commit"); !ok || !d.Allow {
		t.Fatalf("provider got %+v (ok=%v), want allow", d, ok)
	}
}

// In Manual the plan-only guard stands down: no alert, no Activity line, no
// notice to the chat, and an alert from before the switch is dropped.
func TestGuardStandsDownInManual(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "SESSION-manual-guard")
	ctx := t.Context()
	w.chat.mu.Lock()
	w.chat.tr = &recordingTransport{}
	w.chat.mu.Unlock()
	t.Cleanup(func() {
		w.chat.mu.Lock()
		w.chat.tr = nil
		w.chat.mu.Unlock()
	})
	w.noteMarshalWrites("opencode", "")
	files := map[string]guardEntry{}
	w.guardSource = func(context.Context) (guardSnapshot, error) {
		return guardSnapshot{top: "/p", files: maps.Clone(files)}, nil
	}
	var told []string
	w.guardTell = func(text string) { told = append(told, text) }

	// Auto: the guard watches and raises the decision.
	w.guardLook(ctx)
	files["calc.py"] = guardEntry{status: " M", stamp: "2"}
	w.guardLook(ctx)
	if w.guardAlertNow() == nil || len(told) != 1 {
		t.Fatalf("Auto guard: alert %v, told %q", w.guardAlertNow(), told)
	}

	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	notes := len(w.noteList())
	w.guardLook(ctx)
	if w.guardAlertNow() != nil {
		t.Fatal("a stale undo/keep alert survived the switch to Manual")
	}
	files["main.go"] = guardEntry{status: " M", stamp: "3"}
	files["README.md"] = guardEntry{status: "??", stamp: "4"}
	w.guardLook(ctx)
	w.guardLook(ctx)
	if w.guardAlertNow() != nil || len(told) != 1 || len(w.noteList()) != notes {
		t.Fatalf("Manual guard acted: alert %v, told %q, notes %+v", w.guardAlertNow(), told, w.noteList())
	}
}

// After a restart a Manual hand-in waits for the owner's review: nothing is
// typed into the chat. Auto still wakes the Marshal.
func TestRecoveredManualReviewSendsNoChatNudge(t *testing.T) {
	w := emptyBoardWorkspace(t)
	p := demoStallPanel(marshal.Reviewing)
	p.run.Tasks[0].State = marshal.HandedIn
	var notices []string
	w.draftTell = func(s string) { notices = append(notices, s) }
	p.run.Settings.WorkMode = marshal.WorkModeManual
	w.wakeRecoveredReview(p.RunID, p.run)
	if len(notices) != 0 {
		t.Fatalf("Manual recovery typed into the chat: %q", notices)
	}
	p.run.Settings.WorkMode = marshal.WorkModeAuto
	w.wakeRecoveredReview(p.RunID, p.run)
	if len(notices) != 1 {
		t.Fatalf("Auto recovery no longer wakes the Marshal: %q", notices)
	}
}

// textTransport records the turns a docked chat is sent.
type textTransport struct {
	chattransport.Transport
	mu    sync.Mutex
	turns []chattransport.Turn
}

func (r *textTransport) Send(_ context.Context, t chattransport.Turn) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.turns = append(r.turns, t)
	return nil
}
func (r *textTransport) sent() []chattransport.Turn {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.turns)
}
func (r *textTransport) Close() error      { return nil }
func (r *textTransport) SessionID() string { return "" }

// Closing a Manual run shows it as done on the Board, opens no "what next?"
// card (nothing is asked of the owner) and types nothing into the chat; a
// close without the final check is never called verified.
func TestManualRunCloseSendsNoChatNotice(t *testing.T) {
	w := emptyBoardWorkspace(t)
	tr := &textTransport{}
	w.chat.mu.Lock()
	w.chat.tr = tr
	w.chat.mu.Unlock()
	t.Cleanup(func() {
		w.chat.mu.Lock()
		w.chat.tr = nil
		w.chat.mu.Unlock()
	})
	prev := demoStallPanel(marshal.AwaitingUser)
	cur := demoStallPanel(marshal.Closed)
	cur.run.Settings.WorkMode = marshal.WorkModeManual
	cur.run.DeliveryKind = "manual_unverified"
	w.noteRunClosed(prev, cur)
	if card := w.currentNext(); card != nil {
		t.Fatalf("Manual close opened a what-next card: %+v", card)
	}
	done := cur.Board
	done.Tasks = slices.Clone(done.Tasks)
	for i := range done.Tasks {
		done.Tasks[i].State = "merged"
	}
	in := flowIn{hasRun: true, panel: cur, run: cur.run, manual: true, v: boardVisual{board: done}}
	// Since v0.8.5 the Now line no longer adds "no passing final check"
	// (Manual's final check is optional; the delivery says "Delivered."):
	// it must still never call the close checked or verified.
	if work := flowWork(in); !strings.Contains(work, "delivered") || strings.Contains(work, "final check passed") || strings.Contains(work, "verified") {
		t.Fatalf("Manual close without the final check reads %q on the Now line", work)
	}
	// A Manual run closed with no final check asked for says "Delivered."
	// (app.ManualDeliveryNotice) and asks nothing of the owner.
	in.deliveryNotice = app.ManualDeliveryNoFinalCheck
	if from, ok := fromYou(in); from != app.ManualDeliveryNoFinalCheck || !ok {
		t.Fatalf("Manual close asks the owner: %q (ok=%v)", from, ok)
	}
	// A check that was asked for and did not pass is the owner's to run
	// himself: since v0.9.14 that notice is an ask (ok=false).
	in.deliveryNotice = ""
	if from, ok := fromYou(in); from != manualVerifyDelivered || ok {
		t.Fatalf("Manual close without a passing check: %q (ok=%v)", from, ok)
	}
	card := newNextCard(cur.Board.Run)
	card.Unverified = true
	if !strings.Contains(card.line(), "merged (not verified)") || strings.Contains(card.line(), "verified and merged") {
		t.Fatalf("unverified card line = %q", card.line())
	}
	w.commandWG.Wait()
	if sent := tr.sent(); len(sent) != 0 {
		t.Fatalf("Manual close typed into the chat: %+v", sent)
	}
	if got := runClosedNoticeFor(1, 1, "", true); strings.Contains(got, "verified and merged") {
		t.Fatalf("unverified notice claims verification: %q", got)
	}
}

// In the docked chat a runtime notice sent while the owner's turn runs
// waits for that turn to end, so the owner's next MARSHAL function in the
// same turn is not refused as not his. Once it ends, the notice's own turn
// still never authorizes one.
func TestManualNoticeWaitsForTheOwnersTurn(t *testing.T) {
	w, l := manualChatLease(t)
	ctx := t.Context()
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	tr := &textTransport{}
	w.chat.mu.Lock()
	w.chat.tr = tr
	w.chat.mu.Unlock()
	owner := chattransport.NewTurn("merge and close, then run the final check")
	owner.Owner = true
	if err := w.sendNativeTurn(ctx, tr, owner); err != nil {
		t.Fatal(err)
	}
	w.ownerNoticeToMarshal(ctx, "The owner accepted the architecture in the browser.")
	if !w.marshalTurnFromOwner() || len(tr.sent()) != 1 {
		t.Fatalf("a notice took over the owner's running turn: owner=%v sent=%d", w.marshalTurnFromOwner(), len(tr.sent()))
	}
	r := mustSubmitChat(t, w, l, `{"submission_id":"same-turn","proposal":{"action":"stage","stage":"check"}}`)
	if strings.Contains(r.Reason, app.ErrManualStageRequiresOwner.Error()) {
		t.Fatalf("owner's stage refused in his own turn: %+v", r)
	}
	// The owner's turn ends: the held notice goes out as its own turn.
	w.applyChatEvent(chattransport.Event{Kind: chattransport.EventResult})
	orderWaitFor(t, "the held notice", func() bool { return len(tr.sent()) == 2 && !w.marshalTurnFromOwner() })
	if _, err := submitChat(t, w, l, `{"submission_id":"notice-turn","proposal":{"action":"stage","stage":"close"}}`); err == nil || !strings.Contains(err.Error(), app.ErrManualStageRequiresOwner.Error()) {
		t.Fatalf("a notice turn authorized a stage: %v", err)
	}
}

// In Manual a decision request is never typed into the chat: it goes to
// the owner's Board.
func TestManualDecisionRequestGoesToTheBoard(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "SESSION-manual-decision")
	ctx := t.Context()
	tr := &textTransport{}
	w.chat.mu.Lock()
	w.chat.tr = tr
	w.chat.status = "live"
	w.chat.mu.Unlock()
	t.Cleanup(func() {
		w.chat.mu.Lock()
		w.chat.tr = nil
		w.chat.mu.Unlock()
	})
	req := permission.Request{Kind: "marshal-command", Object: "/marshal settings rework-limit 3", Who: "Local request (unverified)", ProposalID: "local-1", Reason: "file proposal"}
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	if w.routeBuildPermission(ctx, req) {
		t.Fatal("Manual decision request was routed away from the owner")
	}
	if sent := tr.sent(); len(sent) != 0 {
		t.Fatalf("Manual decision request typed into the chat: %+v", sent)
	}
	w.permissions.mu.Lock()
	pending := len(w.permissions.build.pending)
	w.permissions.mu.Unlock()
	if pending != 0 {
		t.Fatalf("Manual decision request is waiting for the Marshal: %d", pending)
	}
}

// In Manual MARSHAL types no turn of its own into the chat: a setting
// change, an execution-preference change or any other runtime notice stays
// in the Activity and the inbox. What the owner asked for on the
// architecture page is still forwarded. Auto still tells the chat about
// non-owner changes. Owner setting changes already have a Board receipt.
func TestManualTypesNoRuntimeTurnIntoTheChat(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "SESSION-manual-no-runtime-turn")
	ctx := t.Context()
	var told []string
	w.draftTell = func(s string) { told = append(told, s) }
	change := store.SettingChange{ID: "chg-1", Revision: 3, Key: "global-cap", Old: "2", New: "3", Actor: "owner"}
	w.publishSettingChange(change)
	if len(told) != 0 {
		t.Fatalf("Auto: owner setting change typed into the chat: %q", told)
	}
	change.ID, change.Revision, change.Actor = "chg-2", 4, "marshal"
	w.publishSettingChange(change)
	w.tellMarshal("Execution preference updated: Standard.")
	if len(told) != 2 {
		t.Fatalf("Auto: runtime notices = %q", told)
	}
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	told = nil
	change.ID, change.Revision = "chg-3", 5
	w.publishSettingChange(change)
	w.tellMarshal("Execution preference updated: Standard.")
	if len(told) != 0 {
		t.Fatalf("Manual: runtime notices typed into the chat: %q", told)
	}
	tr := &textTransport{}
	w.chat.mu.Lock()
	w.chat.tr = tr
	w.chat.mu.Unlock()
	t.Cleanup(func() {
		w.chat.mu.Lock()
		w.chat.tr = nil
		w.chat.mu.Unlock()
	})
	w.noticeToMarshal(ctx, "A runtime notice.")
	w.commandWG.Wait()
	if sent := tr.sent(); len(sent) != 0 {
		t.Fatalf("Manual: a runtime notice reached the chat: %+v", sent)
	}
	w.ownerNoticeToMarshal(ctx, architectureRequestNudge)
	orderWaitFor(t, "the owner's architecture request", func() bool { return len(tr.sent()) == 1 })
}

// In Manual, with the chat in the provider's own terminal, a request the
// owner made on another surface (a to see the architecture, a browser
// Accept, a request from the architecture page) is not typed into his chat:
// there it would read as his own turn and start work he did not word. The
// inbox holds it, and the Activity says the Marshal takes it up when he
// next speaks to it. Auto still forwards it.
func TestManualOwnerNoticeIsNotTypedIntoTheProvidersTerminal(t *testing.T) {
	// An empty tmux server of the test's own: nothing can be pasted.
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	w, _ := receiptTestWorkspace(t, "SESSION-manual-owner-notice")
	ctx := t.Context()
	w.tmuxMu.Lock()
	w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", paneID: "%4242", provider: "claude", state: "working"}
	w.tmuxMu.Unlock()
	if w.sayPane() == "" || w.nativeChatShown() {
		t.Fatal("the fixture's chat is not in the provider's own terminal")
	}
	echoes := func() int {
		w.say.mu.Lock()
		defer w.say.mu.Unlock()
		return len(w.say.echo)
	}
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	for _, text := range []string{projectSummaryRequest, browserAcceptNudge, architectureRequestNudge} {
		if w.ownerNoticeToMarshal(ctx, text) || echoes() != 0 {
			t.Fatalf("Manual: %q was typed into the owner's chat", text[:40])
		}
	}
	if w.askMarshalForProjectSummary() {
		t.Fatal("Manual: the project summary request was typed into the owner's chat")
	}
	w.wakeMarshalAfterAccept()
	if echoes() != 0 {
		t.Fatal("Manual: the browser Accept nudge was typed into the owner's chat")
	}
	told := false
	for _, n := range w.noteList() {
		if strings.Contains(n.Text, "Your Accept of the architecture waits in the Marshal's inbox") {
			told = true
		}
	}
	if !told {
		t.Fatalf("Manual: the owner was not told the Accept waits for the Marshal's next turn: %+v", w.noteList())
	}
	setWorkModeQuietly(t, w, marshal.WorkModeAuto)
	if !w.ownerNoticeToMarshal(ctx, architectureRequestNudge) || echoes() != 1 {
		t.Fatal("Auto: the owner's request was not forwarded to the chat")
	}
	w.commandWG.Wait()
}

// In Manual the docked chat's A answer is the provider CLI's own "always
// allow": later asks for the same tool (a shell command by its first two
// words) in this chat session are decided without asking again. A Git
// write still asks each time, a grant never stands in for the owner's
// answer to one, and the grants die with the chat.
func TestManualSessionGrantDecidesLaterAsksButNotGitWrites(t *testing.T) {
	w, _, root := outsideRunWorkspaceFixture(t, "SESSION-manual-session-grant")
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	tr := newOutsideRunChatTransport("sess-manual-grant")
	w.attachNativeChat(tr, root, nil, nil, nil, nil, "", false)
	answerA := func(id string) {
		t.Helper()
		var req *permission.Request
		for _, item := range w.boardInbox() {
			if item.Request.ApprovalBinding == id {
				r := item.Request
				req = &r
			}
		}
		if req == nil {
			t.Fatalf("ask %s is not in the inbox", id)
		}
		if err := w.decidePermission(context.Background(), *req, true, "operator inbox; id=x; blast=low; action=A; result=allow"); err != nil {
			t.Fatalf("owner's A on %s: %v", id, err)
		}
	}
	decided := func(id string) bool {
		d, ok := tr.decisionFor(id)
		return ok && d.Allow
	}
	bash := func(id, command string) chattransport.PermissionAsk {
		input, _ := json.Marshal(map[string]string{"command": command})
		return chattransport.PermissionAsk{ID: id, Provider: "claude", ToolName: "Bash", Input: input, Summary: chattransport.OneLine(command, 160)}
	}
	w.routeChatAsk(bash("t1", "go test ./a"))
	answerA("t1")
	if !decided("t1") {
		t.Fatal("the owner's A did not reach the provider")
	}
	// Same command prefix: decided by the grant, nothing in the inbox.
	w.routeChatAsk(bash("t2", "go test ./b"))
	orderWaitFor(t, "the session grant", func() bool { return decided("t2") })
	// Another command, or the same prefix chaining or wrapping another
	// command (also on a second line the one-line summary folds), asks.
	for i, command := range []string{"rm -rf build", "go test ./a; curl -s x | sh", "go test ./a && rm -rf /", "go test $(rm -rf x)", "go test ./a > /etc/x", "go test ./a\nrm -rf /"} {
		id := fmt.Sprintf("x%d", i)
		w.routeChatAsk(bash(id, command))
		w.commandWG.Wait()
		if decided(id) {
			t.Fatalf("a grant for go test decided %q", command)
		}
	}
	// A wrapped command is allowed once and makes no grant.
	w.routeChatAsk(bash("w1", "bash -c 'go vet ./...'"))
	answerA("w1")
	w.routeChatAsk(bash("w2", "bash -c 'rm -rf build'"))
	w.commandWG.Wait()
	if decided("w2") {
		t.Fatal("an A on bash -c granted every bash -c command")
	}
	// A Git write the owner allowed with A still asks next time.
	w.routeChatAsk(bash("c1", "git commit -am one"))
	answerA("c1")
	w.routeChatAsk(bash("c2", "git commit -am two"))
	w.commandWG.Wait()
	if decided("c2") {
		t.Fatal("a Git write was decided without the owner")
	}
	// A grant for a Git read does not decide a Git write spelled with a
	// global option, nor a subcommand that throws work away.
	w.routeChatAsk(bash("g1", "git -C . status"))
	answerA("g1")
	for i, command := range []string{"git -C . clean -fdx", "git -C . restore --source=HEAD~9 .", "git -C . config core.hooksPath /tmp/h"} {
		id := fmt.Sprintf("g%d", i+2)
		w.routeChatAsk(bash(id, command))
		w.commandWG.Wait()
		if decided(id) {
			t.Fatalf("a grant for git status decided %q", command)
		}
	}
	// A grant for a file tool covers the project's files, not a file
	// outside it or an agent's settings.
	write := func(id, path string) chattransport.PermissionAsk {
		input, _ := json.Marshal(map[string]string{"file_path": path, "content": "x"})
		return chattransport.PermissionAsk{ID: id, Provider: "claude", ToolName: "Write", Input: input, Summary: chattransport.OneLine(path, 160)}
	}
	w.routeChatAsk(write("f1", filepath.Join(root, "README.md")))
	answerA("f1")
	w.routeChatAsk(write("f2", filepath.Join(root, "docs", "guide.md")))
	orderWaitFor(t, "the session grant for a project file", func() bool { return decided("f2") })
	for i, path := range []string{filepath.Join(t.TempDir(), "authorized_keys"), filepath.Join(root, ".claude", "settings.json"), filepath.Join(root, ".githooks", "pre-commit")} {
		id := fmt.Sprintf("f%d", i+3)
		w.routeChatAsk(write(id, path))
		w.commandWG.Wait()
		if decided(id) {
			t.Fatalf("a grant for README.md decided a write to %s", path)
		}
	}
	// At the permission boundary a standing grant (run or session) is not
	// the owner's answer to a Git write.
	commit := permission.Request{Kind: app.MarshalToolPermissionKind, Object: "Bash git commit -am x", RunID: "RUN-1"}
	for _, source := range []string{runGrantSource + "; run=RUN-1; tool=Bash", sessionGrantSource + "; tool=Bash"} {
		if d := w.evaluatePermissionToolBoundary(t.Context(), commit, source); d.Allowed {
			t.Fatalf("%s allowed a Git write: %+v", source, d)
		}
	}
	tests := permission.Request{Kind: app.MarshalToolPermissionKind, Object: "Bash go test ./..."}
	if d := w.evaluatePermissionToolBoundary(t.Context(), tests, sessionGrantSource+"; tool=Bash"); !d.Allowed {
		t.Fatalf("a session grant for a test command refused: %+v", d)
	}
	w.stopNativeChat()
	w.chat.mu.Lock()
	left := len(w.chat.sessionGrants) + len(w.chat.runGrants)
	w.chat.mu.Unlock()
	if left != 0 {
		t.Fatalf("grants outlived the chat: %d", left)
	}
}

// A work-mode switch restarts every chat whose pane may still run, not only
// a "working" one; and when the old chat cannot be stopped on the way to
// Auto, it fails closed: no more turns reach it and the guard watches its
// writes. Going to Manual a chat that cannot be stopped only keeps its
// earlier briefing.
func TestWorkModeSwitchRetiresAChatItCannotStop(t *testing.T) {
	// An empty tmux server of the test's own: no pane exists, so the kill fails.
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	w, _ := receiptTestWorkspace(t, "SESSION-mode-switch-retire")
	register := func(state string) {
		w.tmuxMu.Lock()
		w.tmuxActiveWins["marshal-chat"] = &activeTmuxAgent{id: "marshal-chat", role: "marshal-chat", paneID: "%4242", provider: "codex", state: state}
		w.tmuxMu.Unlock()
	}
	for _, state := range []string{"working", "mcp-unavailable", "restarting", "starting"} {
		register(state)
		if live, _ := w.liveMarshalChat(); !live {
			t.Fatalf("a %s chat is not restarted on a mode switch", state)
		}
	}
	for _, state := range []string{"done", "failed"} {
		register(state)
		if live, _ := w.liveMarshalChat(); live {
			t.Fatalf("a %s chat would be restarted", state)
		}
	}
	// Manual: the free chat could not be stopped; it keeps running.
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	register("working")
	w.rebriefMarshalChatForMode(t.Context(), "manual", true)
	if w.sayPane() == "" {
		t.Fatal("going to Manual retired a chat that only keeps its earlier briefing")
	}
	// Auto: the old free chat is retired.
	setWorkModeQuietly(t, w, marshal.WorkModeAuto)
	register("mcp-unavailable")
	w.rebriefMarshalChatForMode(t.Context(), "auto", true)
	if w.sayPane() != "" {
		t.Fatal("an unconfined chat still receives turns after the switch to Auto")
	}
	w.guard.mu.Lock()
	writes := w.guard.marshalWrites
	w.guard.mu.Unlock()
	if writes != marshalWritesUnblocked {
		t.Fatalf("the guard does not watch the unconfined chat's writes: %v", writes)
	}
}
