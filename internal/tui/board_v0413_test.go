package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/permission"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// Regression tests for what the v0.4.12 live trials found on the Board.

var trialNow = time.Date(2026, 12, 6, 9, 1, 52, 0, time.UTC)

// trialFlow is the flow input for run projected with evs at trialNow, the
// last worker seen quiet ago.
func trialFlow(run marshal.Run, evs []events.Event, quiet time.Duration, driving bool) flowIn {
	for i := range evs {
		evs[i].RunID, evs[i].Sequence = "R-1", events.Sequence(i+1)
	}
	b := boardmodel.Project(boardmodel.Snapshot{RunID: "R-1", Run: run, Now: trialNow, Driving: driving, WorkerSeen: trialNow.Add(-quiet)}, evs)
	p := &MarshalPanel{RunID: "R-1", Provider: "claude", State: run.State, Board: b, run: run, Note: "approved · running"}
	return flowIn{now: trialNow, project: "smoke", hasRun: true, panel: p, run: run, v: boardVisual{board: b, now: trialNow, note: p.Note}}
}

// trialHome is the home screen of in at cols x rows, as plain text.
func trialHome(in flowIn, cols, rows int) string {
	var b vm.Board
	b.Now = in.now
	b.Top, b.NowLine, b.Plan = flowTop(in), flowNowLine(in), flowPlan(in)
	b.Tasks, b.Activity = flowTasks(in), flowActivity(in)
	return strings.Join(plainLines(renderHome(in.v, b, homePrimary{}, cols, rows)), "\n")
}

func plainLines(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimRight(StripANSI(l), " ")
	}
	return out
}

// Auto, one task handed in and under review for three minutes with no
// worker: the Board said "NOT RUNNING" while "top-words
// building" and advised "/marshal stop, then /marshal resume". The hand-in
// is in the events; the snapshot still has the task with its worker.
func TestBoardSaysAReviewRunsNotAStall(t *testing.T) {
	run := marshal.Run{State: marshal.Dispatching, PlanID: "PLAN-1", PlanVersion: 2, Settings: marshal.Settings{ReworkLimit: 2}, Tasks: []marshal.Task{
		{PlanTaskID: "top-words", Title: "top words", Worker: "codex", State: marshal.Dispatched},
		{PlanTaskID: "top-words-test", Title: "its test", Worker: "codex", State: marshal.Queued},
	}}
	dispatched := events.Event{Type: events.EventTypeMarshalTaskDispatched, TaskID: "top-words", At: trialNow.Add(-4 * time.Minute)}
	handedIn := events.Event{Type: events.EventTypeMarshalTaskHandedIn, TaskID: "top-words", At: trialNow.Add(-169 * time.Second)}

	// Before the fix's evidence: only the dispatch is known and no worker
	// has been seen for three minutes. That is still called out.
	stalled := trialFlow(run, []events.Event{dispatched}, 3*time.Minute, false)
	if state, _ := flowState(stalled); state != "NOT RUNNING" {
		t.Fatalf("no worker and no hand-in: state %q, want NOT RUNNING", state)
	}

	for _, driving := range []bool{true, false} {
		in := trialFlow(run, []events.Event{dispatched, handedIn}, 3*time.Minute, driving)
		if state, _ := flowState(in); state != "REVIEWING" {
			t.Fatalf("driving=%t: state %q, want REVIEWING", driving, state)
		}
		if _, quiet := in.v.noWorkerFor(); quiet {
			t.Fatalf("driving=%t: a run under review is called quiet", driving)
		}
		if note := in.v.quietNote("approved · running"); strings.Contains(note, "/marshal stop") {
			t.Fatalf("driving=%t: the stall hint shows during a review: %q", driving, note)
		}
		for _, cols := range []int{80, 90} {
			text := trialHome(in, cols, 20)
			header := strings.SplitN(text, "\n", 2)[0]
			if !strings.HasPrefix(header, " MARSHAL · smoke") || !strings.Contains(header, "REVIEWING · 0 building · 1 reviewing · ") {
				t.Errorf("driving=%t, %d columns: the header does not say what runs: %q", driving, cols, header)
			}
			for _, want := range []string{"Now        0 building · 1 reviewing · 1 queued (0/2 done)", "top-words handed in for review", "0 building · 1 reviewing"} {
				if !strings.Contains(text, want) {
					t.Errorf("driving=%t, %d columns: no %q in\n%s", driving, cols, want, text)
				}
			}
			for _, not := range []string{"NOT RUNNING", "/marshal stop", "top-words building", "1 running"} {
				if strings.Contains(text, not) {
					t.Errorf("driving=%t, %d columns: %q in\n%s", driving, cols, not, text)
				}
			}
		}
	}
}

// The worker has finished and the Marshal runs the task's checks before the
// hand-in is recorded: no worker is expected, so nothing is called stalled.
func TestBoardSaysAResultCheckIsNotAStall(t *testing.T) {
	run := marshal.Run{State: marshal.Dispatching, PlanID: "PLAN-1", Settings: marshal.Settings{ReworkLimit: 2}, Tasks: []marshal.Task{
		{PlanTaskID: "top-words", Worker: "codex", State: marshal.Dispatched},
	}}
	in := trialFlow(run, nil, 3*time.Minute, true)
	if state, _ := flowState(in); state != "NOT RUNNING" {
		t.Fatalf("no worker, nothing known of a check: state %q, want NOT RUNNING", state)
	}
	in.v.board.Run.Checking = []string{"top-words"}
	in.panel.Board = in.v.board
	if state, _ := flowState(in); state != "RUNNING" {
		t.Fatalf("the Marshal checks the result: state %q, want RUNNING", state)
	}
	text := trialHome(in, 90, 20)
	if !strings.Contains(text, "top-words  building (worker done, checking the result)") || strings.Contains(text, "/marshal stop") {
		t.Fatalf("the check is not named, or the stall hint shows:\n%s", text)
	}
	if header := strings.SplitN(text, "\n", 2)[0]; !strings.HasPrefix(header, " MARSHAL · smoke") || !strings.Contains(header, "RUNNING · 0 building · 0 reviewing · ") {
		t.Fatalf("the header does not say what runs: %q", header)
	}
	if !boardOwnWork(in.v.board) {
		t.Fatal("a result check is the Marshal's own work: the quiet time must not run")
	}
	// Not driven: nobody checks anything, and the stall is real.
	in.v.board.Run.Driving = false
	if state, _ := flowState(in); state != "NOT RUNNING" {
		t.Fatalf("not driven: state %q, want NOT RUNNING", state)
	}
}

// The Activity line stayed on the 13:50 setup note through a build and a
// merge: the home showed the oldest event of a list that is newest first.
func TestHomeActivityIsTheLatestEvent(t *testing.T) {
	run := marshal.Run{State: marshal.Closed, PlanID: "PLAN-1", Settings: marshal.Settings{ReworkLimit: 2}, Tasks: []marshal.Task{
		{PlanTaskID: "order-1", Worker: "claude", State: marshal.Merged},
	}}
	in := trialFlow(run, []events.Event{
		{Type: events.EventTypeMarshalPlanApproved, At: trialNow.Add(-8 * time.Minute)},
		{Type: events.EventTypeMarshalTaskDispatched, TaskID: "order-1", At: trialNow.Add(-7 * time.Minute)},
		{Type: events.EventTypeMarshalTaskMerged, TaskID: "order-1", At: trialNow.Add(-6 * time.Minute)},
	}, 0, false)
	in.notes = []foldedNote{{Text: "Set up Marshal in this project. Committed CAPABILITIES.yaml.", First: trialNow.Add(-11 * time.Minute), Last: trialNow.Add(-11 * time.Minute), Count: 1}}
	text := trialHome(in, 90, 20)
	if !strings.Contains(text, "merge   order-1 merged") {
		t.Fatalf("Activity is not the merge, the latest event:\n%s", text)
	}
	if strings.Contains(text, "Set up Marshal") {
		t.Fatalf("Activity still shows the setup note:\n%s", text)
	}
	// The Run page lists the latest events too, newest first.
	var b vm.Board
	b.Activity = flowActivity(in)
	side := runSideLines(in.v, b, trialNow)
	if len(side) < 2 || !strings.Contains(side[1].text, "order-1 merged") {
		t.Fatalf("the Run page's first Activity row is %+v, want the merge", side)
	}
}

// visible is frame as one line of plain text with single spaces: what a
// reader sees, wherever the rows broke it.
func visible(frame []string) string {
	return strings.Join(strings.Fields(strings.Join(plainLines(frame), " ")), " ")
}

// boardQuestions is every question and confirmation the Board asks in its
// status row, with the words that name the key answering it.
func boardQuestions() []struct{ name, text, key string } {
	hold := func(h quitHold) quitHold { return h }
	sessions := []string{"claude", "codex", "opencode"}
	q := []struct{ name, text, key string }{
		{"quit, work running", quitAskStatus(quitAskDetach, hold(quitHold{working: true})), "⏎ or d: detach"},
		{"quit, work running: stop", quitAskStatus(quitAskDetach, hold(quitHold{working: true})), "s: stop everything"},
		{"quit, run open", quitAskStatus(quitAskDetach, hold(quitHold{openRun: true})), "⏎ or d: detach"},
		{"quit, chat open", quitAskStatus(quitAskDetach, hold(quitHold{chat: true})), "s: stop everything"},
		{"quit, three sessions and another terminal", quitAskStatus(quitAskDetach, hold(quitHold{sessions: sessions, others: 1})), "⏎ or d: detach"},
		{"quit, three sessions and another terminal: stop", quitAskStatus(quitAskDetach, hold(quitHold{sessions: sessions, others: 1})), "s: stop everything"},
		{"quit outside tmux", quitAskStatus(quitAskStop, hold(quitHold{sessions: sessions})), "s: stop everything"},
		{"quit, nothing open", quitAskStatus(quitAskQuit, quitHold{}), "⏎ quits"},
		{"stop everything", quitAskStatus(quitAskStopSure, hold(quitHold{working: true})), "⏎ stops everything"},
		{"palette /quit", paletteStops["/quit"], "⏎ stops everything"},
		{"palette /stop all", paletteStops["/stop all"], "⏎ stops them"},
		{"Ctrl+X", stopAskNote, "Ctrl+X again stops them"},
		{"stop the run (paused card)", stopRunAsk, "Press Enter a moment later to stop it"},
		{"accept the architecture", acceptArchitectureAsk, "Press Enter again a moment later to accept"},
		{"send a reply", sendReplyAsk("yes, go on with the smaller change"), "Press Enter again a moment later to send"},
		{"Ctrl+C", "Press Ctrl+C again to exit, or /quit. Durable session data is preserved.", "Ctrl+C again"},
	}
	for _, label := range []string{"merge order-1", "tell the Marshal what to change", "check opencode (one model call)", "retry top-words-test", "confirm all", "close the run", "run the final check", "build a-task-with-quite-a-long-name"} {
		q = append(q, struct{ name, text, key string }{"y: " + label, keyStepAsk(label), "⏎ to " + label})
	}
	return q
}

// A v0.4.12 trial pressed q, then s, in a 90-column Board pane and read
// "Stop everything? The Marshal, its chat, every worker and the Web Board
// end. Wait a momen…": the key that confirms was cut off, a second s
// stopped nothing, and only a 300-column terminal showed the whole line.
// Every question shows the key that answers it at 80 columns and wider:
// wrapped where the screen has rows for it, and before the detail where a
// footer is one row.
func TestBoardQuestionsShowTheirKeysAt80And90Columns(t *testing.T) {
	w := NewWorkspace(nil, "project", "session")
	b := vm.Board{Top: vm.TopBar{Project: "smoke", State: "RUNNING", Workers: 1, Clock: trialNow, WorkMode: "manual"}}
	b.NowLine = vm.NowLine{Work: "1 running", FromYou: "nothing", FromYouOK: true}
	b.Paused = &vm.Paused{Title: "Paused · the run waits for you", Will: "tell the Marshal what to change", Actions: []vm.Key{{Key: "⏎", Label: "tell the Marshal what to change"}, {Key: "x", Label: "stop the run"}}}
	for _, q := range boardQuestions() {
		for _, cols := range []int{80, 90, 132} {
			v := boardVisual{status: q.text, now: trialNow}
			whole := strings.Join(strings.Fields(q.text), " ")
			w.boardUI.decisionFocus, w.boardUI.decisionRev = focusPaused, "rev-1"
			for name, frame := range map[string][]string{
				"home":         renderHome(v, b, homePrimary{}, cols, 24),
				"run page":     renderHomePage(v, b, homePageRun, &pageState{}, cols, 24),
				"focused card": w.paintDecisionPane(v, b, cols, 24),
			} {
				for i, row := range plainLines(frame) {
					if VisibleLen(row) > cols {
						t.Fatalf("%s, %s, %d columns: row %d is %d cells wide", q.name, name, cols, i, VisibleLen(row))
					}
				}
				got := visible(frame)
				if !strings.Contains(got, q.key) {
					t.Errorf("%s, %s, %d columns: the key %q is not on screen:\n%s", q.name, name, cols, q.key, strings.Join(plainLines(frame), "\n"))
				}
				if !strings.Contains(got, whole) {
					t.Errorf("%s, %s, %d columns: the question is cut:\n%s", q.name, name, cols, strings.Join(plainLines(frame), "\n"))
				}
			}
			// A footer of one row (the views) cuts the line at the edge:
			// the key is before the cut.
			footer, _ := v.footerSpans(cols)
			if row := strings.TrimRight(StripANSI(Truncate(footer, cols)), " "); !strings.Contains(row, q.key) {
				t.Errorf("%s, %d columns: a one-row footer cuts the key %q off: %q", q.name, cols, q.key, row)
			}
		}
	}
	w.boardUI.decisionFocus = ""
}

// The answers that follow a question name their keys too, whole.
func TestBoardAnswersAfterAQuestionAreReadWholeAt80Columns(t *testing.T) {
	for _, text := range []string{
		boardTypedNote,
		stillHereAfterStop,
		"Still here: that Enter came right after s, so nothing was stopped. To stop everything press q, s, wait a moment, then Enter.",
		tooSoonNote("nothing was stopped", "Choose it in the palette again, then press Enter a moment later."),
		tooSoonNote("Marshal did not quit", "Press q, then Enter a moment later."),
		architectureNotShown,
		architecturePreparing,
	} {
		for _, cols := range []int{80, 90} {
			frame := renderHome(boardVisual{status: text, now: trialNow}, vm.Board{Top: vm.TopBar{Project: "smoke"}}, homePrimary{}, cols, 24)
			if got := visible(frame); !strings.Contains(got, strings.Join(strings.Fields(text), " ")) {
				t.Errorf("%d columns: cut:\n%s", cols, strings.Join(plainLines(frame), "\n"))
			}
		}
	}
	// The trial's second s on the stop question: the reply says what stops.
	if !strings.Contains(stillHereAfterStop, "q, s, wait a moment, then Enter") {
		t.Fatalf("the reply to a wrong key names no keys: %q", stillHereAfterStop)
	}
	// The line being typed stays one row: its cursor is on it.
	typing := boardVisual{status: strings.Repeat("a long line typed to the Marshal ", 6), statusInput: true, now: trialNow}
	if rows := typing.statusRows(80, 24); len(rows) != 1 {
		t.Fatalf("the typed line takes %d rows, want 1", len(rows))
	}
	// A short screen keeps its header, a body row and the key bar.
	short := boardVisual{status: stopEverythingAsk, now: trialNow}
	if rows := short.statusRows(40, 4); len(rows) != 1 {
		t.Fatalf("a 4-row screen gives the status %d rows, want 1", len(rows))
	}
}

// The trials' long lines in a 90-column pane: the Manual merge step, the
// paused run and the Execution line are read whole, and the paused run's
// footer no longer names Enter, which on the home opens the chat.
func TestHomeLinesAreNotCutMidSentenceAt80And90Columns(t *testing.T) {
	turn := &manualTurn{runID: "R-1", task: "order-1", step: "merge", built: true}
	if got := homeAskLine(turn.ask()); got != turn.ask() {
		t.Fatalf("the Manual merge step is cut: %q", got)
	}
	run := marshal.Run{State: marshal.AwaitingUser, PlanID: "PLAN-1", Settings: marshal.Settings{ReworkLimit: 2},
		Pause: &marshal.Pause{Reason: "governed task top-words-test reached its rework limit", Code: marshal.CodeGovernedRework, Action: marshal.PauseUsePlan, TaskID: "top-words-test"},
		Tasks: []marshal.Task{{PlanTaskID: "top-words-test", Worker: "codex", State: marshal.Returned}}}
	paused := trialFlow(run, nil, 0, false)
	for _, cols := range []int{80, 90} {
		var b vm.Board
		b.Top, b.NowLine, b.Tasks = flowTop(paused), flowNowLine(paused), flowTasks(paused)
		b.NowLine.FromYou, b.NowLine.FromYouOK = homeAskLine(turn.ask()), false
		p := homePrimary{label: turn.label(), kind: "manual", task: turn.task, manual: turn}
		got := visible(renderHome(paused.v, b, p, cols, 24))
		for _, want := range []string{
			"order-1 is built: merge it to put it on your branch (a review first is optional) — y merge order-1",
			"▮ waits for you · governed task top-words-test reached its rework limit",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%d columns: no %q in %q", cols, want, got)
			}
		}
		if strings.Contains(got, "Enter: ") || strings.Contains(got, "…") {
			t.Errorf("%d columns: the home names Enter for the paused run, or cuts a line: %q", cols, got)
		}
	}
}

// Manual, default edition: after the order the owner asked for was merged
// and the run closed, the Board kept "the run is done: choose what is next"
// on From you through the next orders, a quit and a reopen. It shows the
// run as done and asks nothing. Auto, and the governed edition's Manual,
// keep their "what next?" card.
func TestManualClosedRunAsksNothing(t *testing.T) {
	closed := func(mode marshal.WorkMode, state marshal.RunState) *MarshalPanel {
		settings := marshal.DefaultSettings()
		settings.WorkMode = mode
		run := marshal.Run{State: state, PlanID: "PLAN-1", Settings: settings, Tasks: []marshal.Task{{PlanTaskID: "order-1", Worker: "codex", State: marshal.Merged}}}
		p := newMarshalPanel("R-1", "codex", run, "")
		p.Board = boardmodel.Project(boardmodel.Snapshot{RunID: "R-1", Run: run, Now: trialNow}, nil)
		return p
	}
	for _, mode := range []marshal.WorkMode{marshal.WorkModeManual, marshal.WorkModeAuto} {
		w := NewWorkspace(nil, "project", "session")
		cur := closed(mode, marshal.Closed)
		w.noteRunClosed(closed(mode, marshal.Merging), cur)
		quiet := mode == marshal.WorkModeManual && marshal.ManualSafeguardsOptional
		if got := w.currentNext() == nil; got != quiet {
			t.Fatalf("%s: no what-next card = %t, want %t", mode, got, quiet)
		}
		in := flowIn{now: trialNow, project: "proj", hasRun: true, panel: cur, run: cur.run, manual: mode == marshal.WorkModeManual,
			v: boardVisual{board: cur.Board, now: trialNow, next: w.currentNext()}}
		from, ok := fromYou(in)
		state, _ := flowState(in)
		if quiet && (from != "nothing" || !ok || state != "DONE" || flowWork(in) != "1 of 1 tasks merged · delivered") {
			t.Fatalf("Manual, closed: From you %q (ok=%t), state %q, work %q; want nothing asked and the run shown done", from, ok, state, flowWork(in))
		}
		if !quiet && !strings.Contains(from, "choose what is next") {
			t.Fatalf("%s: From you %q, want the what-next card", mode, from)
		}
	}
}

// Manual, default edition: a memory the Marshal offers to keep is not a step
// the owner owes; From you marks it optional. Everywhere else it reads as
// before.
func TestManualMemoryKeepIsMarkedOptional(t *testing.T) {
	item := boardmodel.NewInboxItem(permission.Request{Kind: "memory", Object: "MEM-IMPORT-1"})
	if item.Kind != boardmodel.InboxMemory {
		t.Fatalf("fixture: kind %q", item.Kind)
	}
	for _, manual := range []bool{true, false} {
		in := flowIn{now: trialNow, manual: manual, v: boardVisual{board: boardmodel.Board{Inbox: []boardmodel.InboxItem{item}}, now: trialNow}}
		asks := ownerAsks(in)
		if len(asks) != 1 {
			t.Fatalf("manual=%t: asks %+v", manual, asks)
		}
		want := "keep memory MEM-IMPORT-1"
		if manual && marshal.ManualSafeguardsOptional {
			want = "optional: " + want
		}
		if asks[0].line != want {
			t.Fatalf("manual=%t: %q, want %q", manual, asks[0].line, want)
		}
	}
}

// Auto: the owner typed "confirm all" in the Marshal chat, the Marshal moved
// on to the architecture, and the Board still showed the same requirements
// card, whose Enter sent "confirm all" a second time. A confirmation written
// in the chat after the card was shown settles the card.
func TestRequirementsConfirmedInChatCloseTheCard(t *testing.T) {
	shown := trialNow
	card := func(filled int) *reqCard {
		c := &reqCard{At: shown}
		for i := range c.Lines {
			c.Lines[i] = reqLine{Line: string(rune(0x61 + i))}
			if i < filled {
				c.Lines[i].Text, c.Lines[i].Source = "requirement "+string(rune('a'+i)), "code"
			}
		}
		return c
	}
	said := func(at time.Time, role, text string) importer.SessionTranscript {
		return importer.SessionTranscript{SessionID: "S-1", Messages: []importer.Message{{Role: role, Content: text, Timestamp: at, Kind: importer.MessageKindText}}}
	}
	for _, c := range []struct {
		name   string
		filled int
		tr     importer.SessionTranscript
		closes bool
	}{
		{"confirmed in the chat after the card", 8, said(shown.Add(time.Minute), "user", "confirm all"), true},
		{"capitals and a full stop", 8, said(shown.Add(time.Minute), "user", " Confirm all. "), true},
		{"an older confirm all, read again with the whole history", 8, said(shown.Add(-time.Minute), "user", "confirm all"), false},
		{"other words", 8, said(shown.Add(time.Minute), "user", "confirm all but change line c"), false},
		{"the Marshal's own words", 8, said(shown.Add(time.Minute), "assistant", "confirm all"), false},
		{"a card with a blank line", 7, said(shown.Add(time.Minute), "user", "confirm all"), false},
		{"no time on the turn", 8, said(time.Time{}, "user", "confirm all"), false},
	} {
		w := NewWorkspace(nil, "project", "session")
		w.req.card = card(c.filled)
		w.gates.deferredArch = &deferredArchitecture{}
		w.noteRequirementsConfirmedInChat(c.tr)
		if got := w.currentReq() == nil; got != c.closes {
			t.Fatalf("%s: card closed = %t, want %t", c.name, got, c.closes)
		}
		w.req.mu.Lock()
		confirmed := w.req.confirmed != nil && *w.req.confirmed == reqTexts(card(c.filled).Lines)
		w.req.mu.Unlock()
		w.gates.mu.Lock()
		offered := w.gates.deferredArch.offered
		w.gates.mu.Unlock()
		if confirmed != c.closes || offered != c.closes {
			t.Fatalf("%s: confirmed = %t, architecture offered = %t, want both %t", c.name, confirmed, offered, c.closes)
		}
		if c.closes {
			action, ok := boardAction("architecture.browse")
			if !ok || !strings.Contains(w.state.LastOutput, "Press "+action.Keys+" on the Board") {
				t.Fatalf("%s: architecture shortcut missing from activity: %q", c.name, w.state.LastOutput)
			}
			// From you no longer asks for the requirements.
			in := flowIn{now: trialNow, v: boardVisual{now: trialNow, req: w.currentReq()}}
			if from, _ := fromYou(in); strings.Contains(from, "requirements") {
				t.Fatalf("%s: From you still asks: %q", c.name, from)
			}
			// The same words again, with the card gone, do nothing.
			w.noteRequirementsConfirmedInChat(c.tr)
		}
	}
}
