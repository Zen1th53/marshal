package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/startup"
	"github.com/Zen1th53/marshal/internal/statepath"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// staleDecision reports the first trace of the closed run's decisions in a
// Board frame: its Accept ask, its inbox line, its "what next?".
func staleDecision(b vm.Board) string {
	texts := append([]string{b.NowLine.FromYou}, b.Inbox.Lines...)
	if b.Decision != nil {
		texts = append(texts, b.Decision.Title)
	}
	for _, s := range texts {
		for _, stale := range []string{"Accept the architecture (rev 2)", "Review and Accept revision 2", "the run is done", "What next?"} {
			if strings.Contains(s, stale) {
				return s
			}
		}
	}
	return ""
}

// noProviderStep reports the install step of a machine with no coding CLI,
// in the shell's words or the Board's.
func noProviderStep(line string) bool {
	return line == marshal.NoProviderBlocker || line == startup.NoProviderBlockerFor(marshal.NoProviderBlocker, startup.NoProviderAfterBoard)
}

// The live trial: /marshal close twice on a run that waited only for the
// Accept of architecture revision 2 closed it, but the Board kept "YOUR
// TURN", From you kept "Accept the architecture (rev 2)" and the Inbox kept
// "Review and Accept revision 2" and "the run is done: choose what is next"
// into the next goal, where the stale ask took the requirements card's keys.
// Now the close retires all of it on the Board and on the Web, the next
// goal leads from its requirements on (its stage, not DONE, and its own
// keys), and /marshal close then says nothing has started.
func TestCloseAtAcceptRetiresItsDecisionsAndNextGoalLeads(t *testing.T) {
	ws, ctx := closeTestWorkspace(t)
	const id = "RUN-wait"
	closeTestRun(t, ws, ctx, id, marshal.Verifying)
	if editionExtreme {
		// Since v0.9.1 ("Delivery in Auto is one owner step") the default
		// edition refuses /marshal close on a verifying Auto run (only the
		// Deliver card moves the branch). The close at the Accept is checked
		// on a Manual run, as TestMarshalCloseWhileWaitingForAccept does.
		svc := ws.runtime.Marshal()
		record, err := svc.Store.GetMarshalRun(ctx, svc.ProjectID, id)
		if err != nil {
			t.Fatal(err)
		}
		record.Value.Settings.WorkMode = marshal.WorkModeManual
		if _, err := svc.Store.SetMarshalRun(ctx, svc.ProjectID, id, record.Value, record.Revision); err != nil {
			t.Fatal(err)
		}
	}
	m := ws.marshalSession()
	_, _, provider, _, err := ws.marshalActive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ws.marshalPublish(m, id, newMarshalPanel(id, provider, closeTestState(t, ws, ctx, id), ""))
	runCtx, done := holdExecution(t, m, marshal.OperationHolder{RunID: id, Kind: "verify", Title: "Verifying merged run"})
	prev := runOwnerWait
	runOwnerWait = func(*app.MarshalService, string) app.OwnerWait {
		if runCtx.Err() != nil {
			return app.OwnerWait{}
		}
		return app.OwnerWait{Kind: "architecture", Revision: 2}
	}
	t.Cleanup(func() { runOwnerWait = prev })
	// The store's pending revision, as the close leaves it: withdrawn once
	// the run is closed (app.TestCloseAtAcceptWithdrawsRevisionAndNextGoalDelivers).
	ws.gateContractSource = func(ctx context.Context) (*gateContract, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if closeTestState(t, ws, context.Background(), id).State == marshal.Closed {
			return nil, nil
		}
		return &gateContract{ID: "PROJECT-CONTRACT", Revision: 2, Digest: "d2", Purpose: "power"}, nil
	}
	// Keep the synthetic contract pending. It has no backing draft
	// from which the background review could be prepared.
	ws.gates.mu.Lock()
	ws.gates.prepare = archPrepare{digest: "d2", running: true, at: time.Now()}
	ws.gates.mu.Unlock()
	ws.refreshGates(ctx)
	if editionExtreme {
		// v0.9.8 ("a waiting review says why"): while the review of the
		// revision is prepared, From you names it instead of offering Accept.
		if b := ws.boardV2(); !strings.Contains(b.NowLine.FromYou, "architecture revision 2 is being prepared") {
			t.Fatalf("fixture: the Accept does not wait: %q", b.NowLine.FromYou)
		}
	}
	// The live retest: the Marshal's held "open the architecture" request,
	// offered once the requirements were confirmed, lived on in this
	// running Board after the close ("Bound to architecture:deferred").
	ws.holdArchitectureRequest([]string{"mcp:held-open"}, "Review architecture revision 2: add the command line entry point")
	ws.offerDeferredArchitecture()
	if !ws.hasDeferredArchitecture() {
		t.Fatal("fixture: no held architecture request")
	}

	if reply, err := ws.marshalClose(ctx); err != nil || !strings.Contains(reply, "/marshal close again") {
		t.Fatalf("first close: %q %v", reply, err)
	}
	reply, err := ws.marshalClose(ctx)
	if err != nil || !strings.HasPrefix(reply, "Run closed without delivering. Nothing was merged.") || strings.Contains(reply, "integration") {
		t.Fatalf("confirmed close: %q %v", reply, err)
	}
	<-done
	ws.refreshGates(ctx)
	if ws.currentNext() != nil {
		t.Fatal("a run closed without delivering opened a what-next card")
	}
	if ws.hasDeferredArchitecture() {
		t.Fatal("the close left the held architecture request")
	}
	for _, c := range ws.v2OwnerCards() {
		if c.kind == decisionArchitecture {
			t.Fatalf("o still opens an architecture card: %+v", c)
		}
	}
	raw, _ := json.Marshal(webboard.FromBoard(ws.webBoardFrame()))
	for _, stale := range []string{"architecture:deferred", "ready to open in the browser", "revision 2", "Accept architecture"} {
		if strings.Contains(string(raw), stale) {
			t.Fatalf("the Web payload still holds %q: %s", stale, raw)
		}
	}
	for name, b := range map[string]vm.Board{"Board": ws.boardV2(), "Web": ws.webBoardFrame()} {
		if s := staleDecision(b); s != "" {
			t.Fatalf("%s still shows the closed run's decision: %q", name, s)
		}
		// The install step of a machine with no coding CLI is no trace of the
		// run. Since v0.8.4 the Board words it for itself ("then open
		// Readiness (press c)").
		var left []string
		for _, line := range b.Inbox.Lines {
			if !noProviderStep(line) {
				left = append(left, line)
			}
		}
		if len(left) > 0 || b.Decision != nil {
			t.Fatalf("%s Inbox %+v decision %+v after the close", name, b.Inbox.Lines, b.Decision)
		}
		// On a machine with no coding CLI the install step is what waits; it is
		// no trace of the closed run.
		if b.NowLine.FromYou != "nothing" && !noProviderStep(b.NowLine.FromYou) {
			t.Fatalf("%s From you after the close = %q, want nothing", name, b.NowLine.FromYou)
		}
	}
	if acts := ws.boardV2().Activity; len(acts) > 0 {
		for _, a := range acts {
			if strings.Contains(a.Text, "stuck") || a.Kind == "error" {
				t.Fatalf("the owner's close is recorded as an error: %+v", a)
			}
		}
	}

	// The Marshal asked about the closed run, then the owner gave the next
	// goal: its requirements card is the Board's context from now on.
	ws.ask.mu.Lock()
	ws.ask.card = &askCard{Question: "power() is on the run's integration branch but not on main. What next?", At: time.Now().Add(-time.Second)}
	ws.ask.mu.Unlock()
	card := `[` +
		`{"line":"a","text":"python3 -m calc A OP B prints the result","source":"you"},` +
		`{"line":"b","text":"leave calc/ops.py alone","source":"you"},` +
		`{"line":"c","text":"from main, lands on main","source":"git"},` +
		`{"line":"d","text":"python3 -m calc 2 + 3 prints 5","source":"you"},` +
		`{"line":"e","text":"unittest passes","source":"repo"},` +
		`{"line":"f","text":"usage message on bad input","source":"you"},` +
		`{"line":"g","text":"standard library only","source":"repo"},` +
		`{"line":"h","text":"no limit","source":"you"}` +
		`]`
	data, err := json.Marshal(map[string]string{"action": "requirements", "card": card})
	if err != nil {
		t.Fatal(err)
	}
	p, err := parseMarshalProposal(marshalProposalPrefix + string(data))
	if err != nil {
		t.Fatal(err)
	}
	ws.openRequirements(p)
	if ws.currentAsk() != nil {
		t.Fatal("the closed run's question stayed into the next goal")
	}
	for name, b := range map[string]vm.Board{"Board": ws.boardV2(), "Web": ws.webBoardFrame()} {
		if s := staleDecision(b); s != "" {
			t.Fatalf("%s shows the closed run's decision during the next goal: %q", name, s)
		}
		if b.Top.Run != "" || b.Top.State == "DONE" || b.LastRun {
			t.Fatalf("%s still shows the closed run as the context: run %q state %q last %t", name, b.Top.Run, b.Top.State, b.LastRun)
		}
		if !strings.Contains(b.NowLine.FromYou, "Confirm requirements · 8 of 8") {
			t.Fatalf("%s From you = %q, want the requirements", name, b.NowLine.FromYou)
		}
		if strings.Contains(b.NowLine.Work, "merged") {
			t.Fatalf("%s Now still names the closed run: %q", name, b.NowLine.Work)
		}
	}
	// A restart while the next goal's card waits (the live retest: the
	// card vanished, the chat said "Press Enter on the Board"): the card
	// and the next-goal mark are read back, and the card leads again.
	ws.req.mu.Lock()
	ws.req.card = nil
	ws.req.mu.Unlock()
	ws.req.restored.Store(false)
	ws.nextGoal.Store(nil)
	ws.nextGoalRead.Store(false)
	if ws.currentReq() == nil {
		t.Fatal("the next goal's requirements card was lost across a restart")
	}
	b := ws.boardV2()
	if !strings.Contains(b.NowLine.FromYou, "Confirm requirements · 8 of 8") {
		t.Fatalf("after a restart From you = %q", b.NowLine.FromYou)
	}
	if line, _ := homeFromYou(b, homePrimaryOf(b, ws.homeIn())); !strings.HasPrefix(line, "Confirm requirements · 8 of 8 — ⏎ or y ") {
		t.Fatalf("From you keys: %q", line)
	}
	want := "Nothing to close yet: no work has started for this goal."
	if ownerPlanGate {
		want = "Nothing to close yet: no work has started. When the plan is ready, approve it with y on the Board."
	}
	if reply, err := ws.marshalClose(ctx); err != nil || reply != want {
		t.Fatalf("close during the next goal's requirements:\n got %q %v\nwant %q", reply, err, want)
	}
}

// The hint keys on a From-you line belong to the ask it shows: an
// architecture Accept line never takes the requirements card's y and e.
func TestFromYouKeysBelongToTheAskShown(t *testing.T) {
	in := flowIn{archPending: true, archRev: 2}
	b := vm.Board{Decision: &vm.Decision{Kind: decisionRequirements, Title: "Confirm requirements"}}
	applyFromYou(in, &b)
	if line, _ := homeFromYou(b, homePrimaryOf(b, homeIn{})); line != "Confirm requirements — ⏎ or y confirms all · s types a correction" {
		t.Fatalf("requirements before architecture: %q", line)
	}
	b.Decision = &vm.Decision{Kind: decisionArchitecture}
	applyFromYou(in, &b)
	if line, _ := homeFromYou(b, homePrimaryOf(b, homeIn{})); line != "Accept the architecture (rev 2) — a opens the review in the Web Board" {
		t.Fatalf("architecture after requirements: %q", line)
	}
}

// The owner's close is "closed · not delivered" in Activity, never an
// error; the reasons the app and the Board use are the same words.
func TestOwnerCloseActivityIsNotAnError(t *testing.T) {
	if app.OwnerClosedReason != boardmodel.OwnerClosedReason {
		t.Fatalf("the app records %q, the Board reads %q", app.OwnerClosedReason, boardmodel.OwnerClosedReason)
	}
	line, ok := boardmodel.NewActivityLine(events.Event{Type: events.EventTypeMarshalEscalated, Data: map[string]any{
		"role": "owner", "reason": app.OwnerClosedReason, "summary": "The owner closed the run without delivering. The work stays on marshal/RUN-1796787816728806000/integration.",
		"integration_branch": "marshal/RUN-1796787816728806000/integration",
	}})
	if !ok {
		t.Fatal("the close is not in Activity")
	}
	e, ok := activityEvent(line)
	if !ok || e.Kind == "error" || strings.Contains(e.Text, "stuck") || e.Text != "closed · not delivered · work on marshal/RUN-1796787816728806000/integration" {
		t.Fatalf("Activity row: %+v", e)
	}
}

// A run's owner close says where the work is in a footer short enough to
// keep the whole branch name, and the chat is told the truth.
func TestClosedUndeliveredFooterKeepsTheBranch(t *testing.T) {
	branch := "marshal/RUN-1796780330970000000/integration"
	footer := closedUndeliveredFooter(marshal.UndeliveredWork{Integration: branch})
	if !strings.HasSuffix(footer, branch) || VisibleLen(" › "+footer) > 78 {
		t.Fatalf("footer %q (%d cells)", footer, VisibleLen(" › "+footer))
	}
	full := closedUndeliveredNote(marshal.UndeliveredWork{Integration: branch}, "main", 2)
	for _, want := range []string{branch, "main was not changed", "Architecture revision 2, which waited for your Accept, is withdrawn; the next goal drafts its own revision.", "git merge " + branch} {
		if !strings.Contains(full, want) {
			t.Fatalf("reply %q lacks %q", full, want)
		}
	}
	notice := closedUndeliveredNotice(marshal.UndeliveredWork{Integration: branch}, "main")
	if strings.Contains(notice, "merged to main") || !strings.Contains(notice, "without delivering") || !strings.Contains(notice, branch) {
		t.Fatalf("chat notice: %q", notice)
	}
	// A long note on a narrow Board wraps; the branch is never cut.
	v := boardVisual{note: full}
	lines := v.wrapRows("› "+v.quietNote(full), "dim", 60, 20)
	joined := StripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(joined, branch) {
		t.Fatalf("the branch is cut on a 60-column Board:\n%s", joined)
	}
}

// A run that delivered and closed shows "What next?"; once the owner states
// the next goal (its requirements card), that card, the finished run's
// counts on Now and its DONE header are history: o opens the new goal's
// card, and the header shows the goal's stage.
func TestNextGoalRetiresTheDeliveredRunsWhatNext(t *testing.T) {
	ws, _ := closeTestWorkspace(t)
	done := runPanel("RUN-old", marshal.Closed)
	ws.mu.Lock()
	ws.state.Marshal = done
	ws.mu.Unlock()
	ws.next.card = &nextCard{RunID: "RUN-old", Done: 2, Total: 2, At: time.Now().Add(-time.Minute)}
	// v0.9.14: From you names the waiting card by its title ("What next?").
	if !strings.Contains(ws.boardV2().NowLine.FromYou, "What next?") {
		t.Fatalf("fixture: %q", ws.boardV2().NowLine.FromYou)
	}
	if ws.nextGoalStarted() {
		t.Fatal("no next goal was given yet")
	}
	ws.noteNextGoal(time.Now())
	if ws.currentNext() != nil {
		t.Fatal("the next goal left the finished run's what-next card")
	}
	for _, c := range ws.v2OwnerCards() {
		if c.kind == decisionNext {
			t.Fatal("o still opens the finished run's What next?")
		}
	}
	for name, b := range map[string]vm.Board{"Board": ws.boardV2(), "Web": ws.webBoardFrame()} {
		if b.Top.Run != "" || b.Top.State == "DONE" || b.LastRun || strings.Contains(b.NowLine.FromYou, "What next?") || strings.Contains(b.NowLine.FromYou, "the run is done") {
			t.Fatalf("%s: run %q state %q last %t from %q", name, b.Top.Run, b.Top.State, b.LastRun, b.NowLine.FromYou)
		}
		if b.Top.State != "PLANNING" && b.Top.State != "YOUR TURN" {
			t.Fatalf("%s header %q, want the new goal's stage", name, b.Top.State)
		}
	}
	// A restart while the next goal's requirements are drafted keeps it:
	// the mark is read back from disk and "What next?" does not return.
	ws.nextGoal.Store(nil)
	ws.nextGoalRead.Store(false)
	ws.next.card = &nextCard{RunID: "RUN-old", Done: 2, Total: 2, At: time.Now().Add(-time.Minute)}
	if !ws.nextGoalStarted() || !ws.closedRunRetired(done) {
		t.Fatal("the next goal's mark was lost across a restart")
	}
	if b := ws.boardV2(); b.Top.State == "DONE" || (strings.Contains(b.NowLine.FromYou, "What next?") || strings.Contains(b.NowLine.FromYou, "the run is done")) {
		t.Fatalf("after a restart: state %q from %q", b.Top.State, b.NowLine.FromYou)
	}
	ws.next.card = nil
	// A new run of the next goal is the context again.
	ws.mu.Lock()
	ws.state.Marshal = runPanel("RUN-new", marshal.Dispatching)
	ws.mu.Unlock()
	if ws.closedRunRetired(ws.state.Marshal) || ws.nextGoalStarted() {
		t.Fatal("the new run is hidden")
	}
}

// A goal revision with other words is a new goal; the same goal written
// again is not.
func TestGoalReplaced(t *testing.T) {
	old := model.GoalContract{ID: "GOAL-1", Revision: 5, DesiredOutcome: "calc provides power(a, b)"}
	same := old
	same.Revision = 6
	if goalReplaced(old, same) {
		t.Fatal("the same goal written again counts as a new goal")
	}
	next := old
	next.Revision, next.DesiredOutcome = 7, "python3 -m calc A OP B prints the result"
	if !goalReplaced(old, next) || goalReplaced(model.GoalContract{}, next) {
		t.Fatal("goalReplaced")
	}
}

// A dock probe that failed (a tmux call killed on a slow host) is logged,
// never an Activity line.
func TestDockProbeFailureStaysOutOfActivity(t *testing.T) {
	ws, _ := closeTestWorkspace(t)
	before := len(ws.foldedNotes())
	ws.noteDockError(errors.New("tmux [display-message -p -t %245 #{pane_title}]: signal: killed"))
	for _, n := range ws.foldedNotes()[before:] {
		if strings.Contains(n.Text, "Marshal dock") {
			t.Fatalf("dock probe failure in Activity: %q", n.Text)
		}
	}
	data, err := os.ReadFile(statepath.Path(ws.providerRoot(), tuiErrorLog...))
	if err != nil || !strings.Contains(string(data), "signal: killed") {
		t.Fatalf("the failure is not in the log: %v %q", err, data)
	}
}

// The chat's start at launch that finds the run already being resumed is
// a silent no-op; any other refusal still reaches Activity.
func TestChatStartDuringResumeIsSilent(t *testing.T) {
	m := &marshalSession{}
	m.mu.Lock()
	m.busy = true
	m.holder = &marshal.OperationHolder{ID: "h", RunID: "RUN-1", Kind: "resume", Title: "Resuming Marshal run"}
	err := m.busyErrorLocked("chat")
	m.holder = &marshal.OperationHolder{ID: "h", RunID: "RUN-1", Kind: "dispatch", Title: "Running task t"}
	other := m.busyErrorLocked("chat")
	m.mu.Unlock()
	if !busyResuming(err) {
		t.Fatalf("a resume collision is not recognised: %v", err)
	}
	if busyResuming(other) || busyResuming(errors.New("a Marshal operation is already running")) {
		t.Fatal("another refusal is hidden")
	}
}

// The header ask, the inbox line and the review page name the same
// proposed revision: the pending contract's, not the review page's own
// counter (the trial showed "rev 3" over a diagram of "rev 1 → 2").
func TestArchitectureRevisionIsTheSameEverywhere(t *testing.T) {
	if !editionExtreme {
		t.Skip("the governed edition has no Marshal-submitted architecture")
	}
	ws, ctx := closeTestWorkspace(t)
	ws.gateContractSource = func(context.Context) (*gateContract, error) {
		return &gateContract{ID: "PROJECT-CONTRACT", Revision: 2, Digest: "d2", Purpose: "power"}, nil
	}
	ws.refreshGates(ctx)
	ws.arch.mu.Lock()
	ws.arch.snap.Loaded = true
	ws.arch.snap.Status = app.ArchitectureStatus{Exists: true, Revision: 3, ContractRevision: 2}
	ws.arch.mu.Unlock()
	b := ws.webBoardFrame()
	// v0.9.8: until the review of the revision is up, From you says why
	// ("The review of architecture revision 2 …") instead of the Accept ask.
	if !strings.Contains(b.NowLine.FromYou, "(rev 2)") && !strings.Contains(b.NowLine.FromYou, "architecture revision 2 ") {
		t.Fatalf("header ask: %q", b.NowLine.FromYou)
	}
	if b.Architecture == nil || b.Architecture.Revision != 2 {
		t.Fatalf("Web architecture revision: %+v", b.Architecture)
	}
	inbox := strings.Join(b.Inbox.Lines, "\n")
	if strings.Contains(inbox, "revision 3") || strings.Contains(b.NowLine.FromYou, "rev 3") {
		t.Fatalf("the review counter leaked: %q / %q", b.NowLine.FromYou, inbox)
	}
}

// A run the owner closed without delivering is never summarised as done
// or merged: the header, Now, the work line and the Web frame say
// "closed · not delivered" and name the branch that holds the work.
func TestClosedUndeliveredRunIsNeverDone(t *testing.T) {
	run := marshal.Run{State: marshal.Closed, Settings: marshal.DefaultSettings(), DeliveryKind: app.DeliveryNotDelivered, TargetRef: "refs/heads/main", Tasks: []marshal.Task{{PlanTaskID: "T1", State: marshal.Merged}}}
	in := flowIn{now: time.Now(), hasRun: true, run: run, panel: &MarshalPanel{RunID: "RUN-1"}}
	in.v.board.Tasks = []boardmodel.TaskRow{{State: boardmodel.TaskMerged}}
	branch := app.IntegrationBranch("RUN-1", run)
	if word, _ := flowState(in); word != "CLOSED · NOT DELIVERED" {
		t.Fatalf("header: %q", word)
	}
	work := flowWork(in)
	if !strings.Contains(work, "closed · not delivered") || !strings.Contains(work, branch) || strings.Contains(work, "merged") {
		t.Fatalf("work line: %q", work)
	}
	b := vm.Board{NowLine: vm.NowLine{Work: work, NotDeliveredBranch: branch, NotDelivered: "The merged work stays on the branch " + branch + "."}, Top: vm.TopBar{Run: "RUN-1"}}
	if now := homeNow(b); strings.Contains(now, "merged") || !strings.Contains(now, branch) {
		t.Fatalf("Now: %q", now)
	}
	// On an 80-column Board the Now rows hold the branch whole.
	rows := StripANSI(strings.Join(boardVisual{}.homeLines("Now", homeNow(b), 80, "", 2), " "))
	if !strings.Contains(strings.Join(strings.Fields(rows), " "), branch) || strings.Contains(rows, "…") {
		t.Fatalf("Now rows cut the branch: %q", rows)
	}
	in.lastRun = true
	if last := flowWork(in); !strings.HasPrefix(last, "Last run: closed · not delivered") || strings.Contains(last, "done") {
		t.Fatalf("last run: %q", last)
	}
	// A delivered run still reads as done.
	in.run.DeliveryKind = ""
	if word, _ := flowState(in); word == "CLOSED · NOT DELIVERED" {
		t.Fatal("a delivered run reads as not delivered")
	}
}

// The close answer is read whole: on a 24-row screen it wraps onto as many
// rows as it needs instead of being cut after three.
func TestCloseAnswerWrapsWhole(t *testing.T) {
	note := closedUndeliveredNote(marshal.UndeliveredWork{Integration: "marshal/RUN-1796784229640701000/integration"}, "main", 2)
	v := boardVisual{status: note}
	rows := v.statusRows(80, 24)
	got := strings.Join(strings.Fields(StripANSI(strings.Join(rows, " "))), " ")
	if strings.Contains(got, "…") || got != note {
		t.Fatalf("the close answer was cut: %q", got)
	}
}

// A final check moved off a provider that could not take it is one note in
// Activity ("Moved the final check to …", as a moved review reads), never
// "error stuck" and never a second row.
func TestCheckMovedToAnotherProviderIsANote(t *testing.T) {
	e := events.Event{Type: events.EventTypeMarshalEscalated, Data: map[string]any{
		"reason": "final check provider failed: it produced no structured answer", "counted": false,
		"summary": "Antigravity is not used for this run's checks: it produced no structured answer"}}
	l, ok := boardmodel.NewActivityLine(e)
	if !ok {
		t.Fatal("no Activity line")
	}
	if ev, ok := activityEvent(l); ok {
		t.Fatalf("a moved check has a second Activity row: %+v", ev)
	}
	if got := app.FinalCheckMovedActivity("Antigravity", "Claude", "it produced no structured answer"); !strings.HasPrefix(got, "Moved the final check to Claude: Antigravity could not") {
		t.Fatalf("the one note for the move: %q", got)
	}
	// A real stuck task stays an error.
	e.Data = map[string]any{"reason": "worker failed twice"}
	e.TaskID = "s1"
	l, _ = boardmodel.NewActivityLine(e)
	if ev, _ := activityEvent(l); ev.Kind != "error" {
		t.Fatalf("stuck task: %+v", ev)
	}
}

// The first goal's Accept names its key like every later one.
func TestFirstRevisionAcceptNamesItsKey(t *testing.T) {
	b := vm.Board{NowLine: vm.NowLine{FromYou: "Accept the architecture (rev 1)", ArchitecturePending: true, FromYouArchitecture: true}}
	if line, _ := homeFromYou(b, homePrimary{}); line != "Accept the architecture (rev 1) — ^K architecture opens Architecture in the Web Board" {
		t.Fatalf("rev 1 with no card: %q", line)
	}
	b.Decision = &vm.Decision{Kind: decisionArchitecture, Title: "Review and Accept revision 2"}
	b.NowLine.FromYou = "Accept the architecture (rev 2)"
	if line, _ := homeFromYou(b, homePrimary{}); line != "Accept the architecture (rev 2) — a opens the review in the Web Board" {
		t.Fatalf("rev 2 with its card: %q", line)
	}
}

// The owner's goal, typed in the Marshal chat after a close, turns the
// header to PLANNING as soon as its turn starts; the Marshal's own notes
// and /marshal commands do not.
func TestOwnerGoalSentAfterCloseIsPlanning(t *testing.T) {
	const pane = "%owner-turn-test"
	closed := time.Now().Add(-time.Minute)
	now := time.Now()
	noteOwnerTurn(pane, true, false, "[Marshal] The person closed the run", false, now)
	noteOwnerTurn(pane, true, true, "", true, now.Add(time.Second))
	if ownerTurnRunning(pane, closed) {
		t.Fatal("a Marshal note counted as the owner's goal")
	}
	noteOwnerTurn(pane, true, false, "/marshal status", false, now.Add(2*time.Second))
	noteOwnerTurn(pane, true, true, "", true, now.Add(3*time.Second))
	if ownerTurnRunning(pane, closed) {
		t.Fatal("a /marshal command counted as the owner's goal")
	}
	noteOwnerTurn(pane, true, false, "add a percent key", false, now.Add(4*time.Second))
	noteOwnerTurn(pane, true, true, "", false, now.Add(5*time.Second))
	noteOwnerTurn(pane, true, true, "", true, now.Add(6*time.Second))
	if !ownerTurnRunning(pane, closed) {
		t.Fatal("the owner's goal was not seen going to the planner")
	}
	if ownerTurnRunning(pane, now.Add(10*time.Second)) {
		t.Fatal("a message sent before the close counted")
	}
	noteOwnerTurn(pane, true, true, "", false, now.Add(20*time.Second))
	if ownerTurnRunning(pane, closed) {
		t.Fatal("the turn that ended still reads as planning")
	}
	in := flowIn{now: now, hasRun: true, panel: &MarshalPanel{RunID: "RUN-1"},
		run: marshal.Run{State: marshal.Closed, Settings: marshal.DefaultSettings(), DeliveryKind: app.DeliveryNotDelivered}}
	in.ownerGoalSent = true
	if word, _ := flowState(in); word != "PLANNING" {
		t.Fatalf("header after the owner's goal: %q", word)
	}
}

// The Web payload of a withdrawn revision carries why it cannot be
// accepted (the Architecture page shows it instead of "Review, comment and
// accept here."); the terminal's architecture line says the same.
func TestWithdrawnRevisionInWebPayloadAndTerminal(t *testing.T) {
	ws, _ := closeTestWorkspace(t)
	const note = "Revision 2 was withdrawn when its run was closed. The next goal drafts a new one."
	ws.arch.mu.Lock()
	ws.arch.snap = archSnapshot{Loaded: true, Status: app.ArchitectureStatus{Exists: true, Revision: 2, ContractRevision: 2, Withdrawn: true, WithdrawnNote: note}}
	ws.arch.mu.Unlock()
	frame := webboard.FromBoard(ws.webBoardFrame())
	raw, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"withdrawn":"`+note+`"`) {
		t.Fatalf("payload has no withdrawn note: %s", raw)
	}
	line, _ := boardVisual{}.archStatusLine(ws.archSnapshotNow())
	if plain := StripANSI(line); !strings.Contains(plain, note) || strings.Contains(plain, "waiting for you") {
		t.Fatalf("terminal architecture line: %q", plain)
	}
}

// /marshal architecture after a close says the withdrawn revision waits
// for nothing, in the reply that opens the accepted map.
func TestArchitectureReplySaysRevisionWithdrawn(t *testing.T) {
	st := app.ArchitectureStatus{Exists: true, ContractRevision: 2, Withdrawn: true, WithdrawnNote: "Revision 2 was withdrawn when its run was closed. The next goal drafts a new one."}
	if got := withdrawnReplyNote(st); got != "Revision 2 was withdrawn when its run was closed; nothing is waiting for your Accept." {
		t.Fatalf("reply note: %q", got)
	}
}

// The live refusal: a choice label over 40 bytes was refused as "invalid or
// non-allow-listed Marshal proposal" with no reason, and the owner had to
// answer in the chat. The refusal now names the choice and the limit.
func TestAskRefusalNamesTheFieldAndLimit(t *testing.T) {
	line := marshalProposalPrefix + `{"action":"ask","question":"How should the command handle numbers and bad input?","choices":"[{\"key\":\"enter\",\"label\":\"Ints+decimals; whole prints 5; error=exit 2\"},{\"key\":\"i\",\"label\":\"Integers only; error=exit 2\"}]"}`
	_, err := parseMarshalProposal(line)
	if err == nil {
		t.Fatal("a 43-byte label was accepted")
	}
	for _, want := range []string{"invalid or non-allow-listed Marshal proposal", "choice 1 label", "43 bytes", "limit is 40"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal %q does not say %q", err, want)
		}
	}
}
