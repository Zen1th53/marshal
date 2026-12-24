//go:build linux

package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// waitingConsole is a real project with a Marshal chat and the Console on
// screen, in KEYS. A structured chat is painted as the Console's transcript.
func waitingConsole(t *testing.T, structured bool) (*Workspace, *fakeChatTransport) {
	t.Helper()
	// The chat saves into this test's folder until the workspace has closed:
	// made before the workspace, the folder is deleted after it.
	t.TempDir()
	w, runtime := realControlWorkspace(t, "SESSION-waiting")
	w.v2m.mu.Lock()
	w.v2m.running = true // no engine check: its result is one more waiting line
	w.v2m.mu.Unlock()
	w.homeBoard = true
	w.theme = NewTheme(ThemeNoColor, true, false)
	fake := newFakeChatTransport()
	if structured {
		consoleThreadAttach(t, w, fake)
	} else {
		w.attachNativeChat(fake, runtime.ProjectRoot(), nil, nil, nil, nil, "", false)
	}
	t.Cleanup(w.stopNativeChat)
	openWaitingConsole(t, w)
	return w, fake
}

func openWaitingConsole(t *testing.T, w *Workspace) {
	t.Helper()
	w.terminal = NewTerminal(strings.NewReader(""), &strings.Builder{})
	w.screen = NewScreen(w.terminal)
	w.homeBoard = true
	w.endOpening()
	w.focusNativeChat(false)
	typeConsoleView(t, w, t.Context(), "/view console")
	statusPress(t, w, "\t")
}

func waitingFrame(w *Workspace, cols, rows int) string {
	lines, _, _ := w.frameLines(cols, rows)
	return StripANSI(strings.Join(lines, "\n"))
}

// waitingPress types keys as a person does, two seconds apart, and lets the
// loop run what they started.
func waitingPress(w *Workspace, keys string) {
	saved := keySettleAfter
	defer func() { keySettleAfter = saved }()
	c := &typingClock{now: time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)}
	if last := w.typing.lastAt; last.After(c.now) {
		c.now = last // a person's second round of keys comes later
	}
	keySettleAfter = func(d time.Duration, f func()) {
		c.timers = append(c.timers, typingTimer{due: c.now.Add(d), f: f})
	}
	for _, r := range keys {
		typeOnBoard(w, c, string(r), 2*time.Second)
		for idle := 0; idle < 5; {
			select {
			case fn := <-w.uiEvents:
				fn()
				idle = 0
			case <-time.After(5 * time.Millisecond):
				idle++
			}
		}
		waitingFrame(w, 120, 40)
	}
}

// clickAnswer clicks the answer of the card on screen that has this key.
func clickAnswer(t *testing.T, w *Workspace, key rune) {
	t.Helper()
	w.frameLines(120, 40)
	for _, h := range w.boardHits.hits {
		if h.kind == hitConsoleAnswer && h.action == key {
			w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyMouse, MouseRow: h.row + 1, MouseColumn: h.x0 + 1})
			return
		}
	}
	t.Fatalf("nothing to click for %q:\n%s", key, waitingFrame(w, 120, 40))
}

func waitingManual(w *Workspace, states ...marshal.TaskState) *MarshalPanel {
	run := marshal.Run{State: marshal.Reviewing, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.DefaultSettings()}
	run.Settings.WorkMode = marshal.WorkModeManual
	for i, state := range states {
		task := marshal.Task{PlanTaskID: fmt.Sprintf("order-%d", i+1), Title: "Add a function", Worker: "codex", State: state, Files: []string{"calc.py"}}
		if state == marshal.HandedIn || state == marshal.Accepted {
			task.Checks = []marshal.Check{{Command: "python3 -m unittest"}}
			task.ResultCommit, task.OwnerCheckCommit = "c0ffee", "c0ffee"
			task.OwnerCheckCommand, task.OwnerCheckState = "python3 -m unittest", marshal.OwnerCheckPassed
		}
		run.Tasks = append(run.Tasks, task)
	}
	p := newMarshalPanel("RUN-waiting", "codex", run, "")
	w.boardSettings.workMode, w.boardSettings.chooseWorkMode = "manual", false
	w.setMarshalPanel(p)
	return p
}

func waitingRequirements(t *testing.T, w *Workspace, card string) {
	t.Helper()
	p, err := parseMarshalProposal(reqProposalLine(card))
	if err != nil {
		t.Fatal(err)
	}
	w.openRequirements(p)
}

// What waits for the owner is on screen in both chat views, at every size.
func TestConsoleWaitingCardInBothChats(t *testing.T) {
	next := "merge order-1"
	if !marshal.ManualSafeguardsOptional {
		next = "review order-1"
	}
	for name, tc := range map[string]struct {
		set  func(*testing.T, *Workspace)
		want string
	}{
		"permission":   {func(_ *testing.T, w *Workspace) { dvInbox(w, "one.example") }, "one.example"},
		"requirements": {func(t *testing.T, w *Workspace) { waitingRequirements(t, w, fullReqCard) }, "confirm all"},
		"manual":       {func(_ *testing.T, w *Workspace) { waitingManual(w, marshal.HandedIn) }, next},
	} {
		for _, structured := range []bool{false, true} {
			w, _ := waitingConsole(t, structured)
			tc.set(t, w)
			for _, size := range [][2]int{{120, 40}, {80, 24}, {60, 30}} {
				text := waitingFrame(w, size[0], size[1])
				if !structured {
					lines, _, _ := w.frameLinesFull(size[0], size[1])
					text = StripANSI(strings.Join(lines, "\n"))
				}
				if !strings.Contains(text, "waits on you") || !strings.Contains(text, tc.want) || strings.Contains(text, "Transcript unavailable") {
					t.Errorf("%s structured=%t %v hides what waits:\n%s", name, structured, size, text)
				}
			}
		}
	}
}

// A chat nobody has written in is not an unavailable one.
func TestConsoleOpenChatWithoutMessages(t *testing.T) {
	w, _ := waitingConsole(t, true)
	if text := waitingFrame(w, 100, 30); !strings.Contains(text, "KEYS") || strings.Contains(text, "Transcript unavailable") {
		t.Fatalf("empty chat:\n%s", text)
	}
}

// An empty project keeps the engine card with the structured chat open, typed in or not.
func TestConsoleOpenChatFirstUse(t *testing.T) {
	w, _ := firstUseShell(t)
	w.theme = NewTheme(ThemeDefault, true, false)
	consoleViewCommand(t, w, t.Context(), "/view console")
	firstUseFrame(w)
	w.workers.wg.Wait()
	showThread(t, w, newConsoleThreadLog())
	for _, focused := range []bool{true, false} {
		w.focusNativeChat(focused)
		// The chat's reader never ends, so watch the frame for the check.
		text := waitingFrame(w, 100, 40)
		for end := time.Now().Add(5 * time.Second); !strings.Contains(text, "Engines on this machine") && time.Now().Before(end); {
			time.Sleep(10 * time.Millisecond)
			text = waitingFrame(w, 100, 40)
		}
		for _, want := range []string{"Engines on this machine", "waits on you"} {
			if !strings.Contains(text, want) {
				t.Errorf("focused=%t lacks %q:\n%s", focused, want, text)
			}
		}
	}
}

// Every card the Console can show takes the key it prints.
func TestConsoleCardKindsAnswerKeys(t *testing.T) {
	last := func(w *Workspace) string { return w.GetUIState().LastOutput }
	next := func(w *Workspace) {
		w.openNext(boardmodel.RunHead{ID: "run", State: marshal.Closed, Done: 1, Total: 1})
	}
	ready := func(w *Workspace) {
		delivery := permission.Request{Kind: permission.OwnerDeliveryKind, Object: "main", OwnerConfirmation: true, RunID: "RUN-deliver", Scope: "1 file changed", Reason: "Reviewed", Detail: "c0ffee"}
		run := marshal.Run{State: marshal.Verifying, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{{PlanTaskID: "a", State: marshal.Merged}}}
		run.Settings.WorkMode = marshal.WorkModeAuto
		w.boardSettings.workMode, w.boardSettings.chooseWorkMode = "auto", false
		w.permissions.inbox = []permission.Request{delivery}
		w.deliveryStatus = func(string) (permission.Request, bool) { return delivery, false }
		w.setMarshalPanel(newMarshalPanel(delivery.RunID, "codex", run, ""))
	}
	for _, tc := range []struct {
		name string
		set  func(*testing.T, *Workspace)
		show []string
		keys string
		done func(*Workspace, *fakeChatTransport) bool
	}{
		{"requirements", func(t *testing.T, w *Workspace) { waitingRequirements(t, w, fullReqCard) },
			[]string{"y enter confirm all", "type a correction"}, "y\n",
			func(w *Workspace, tr *fakeChatTransport) bool {
				return w.currentReq() == nil && slices.Contains(tr.sentTurns(), "confirm all")
			}},
		{"requirements with blanks", func(t *testing.T, w *Workspace) { waitingRequirements(t, w, exampleReqCard) },
			[]string{"y enter confirm all"}, "y\n",
			func(w *Workspace, tr *fakeChatTransport) bool {
				return w.currentReq() != nil && len(tr.sentTurns()) == 0 && strings.Contains(waitingFrame(w, 120, 40), "Answer the blank lines first")
			}},
		{"change", func(_ *testing.T, w *Workspace) {
			w.change.card = &changeCard{runID: "run", notStarted: 1, at: time.Now()}
		}, []string{"y enter apply this change", "n enter keep the current goal"}, "y\n",
			func(w *Workspace, _ *fakeChatTransport) bool { return w.changeApplying() }},
		{"changed files", func(t *testing.T, w *Workspace) {
			w.guard.alert = &guardAlert{at: time.Now(), paths: []string{"x.py"}, wasDirty: map[string]bool{}}
			w.guard.last = guardSnapshot{top: t.TempDir(), files: guardFiles("x.py", "??", "1")}
		}, []string{"u enter undo", "K enter keep"}, "K\n",
			func(w *Workspace, _ *fakeChatTransport) bool { a, _, _, _ := w.guardPaint(); return a == nil }},
		{"what next", func(_ *testing.T, w *Workspace) { next(w) },
			[]string{"y enter new goal"}, "y\n",
			func(w *Workspace, _ *fakeChatTransport) bool { return w.currentNext() == nil }},
		{"architecture", func(_ *testing.T, w *Workspace) {
			w.gates.contract = &gateContract{ID: "arch", Revision: 3, Digest: "revision-3"}
		}, []string{"o open"}, "o",
			func(w *Workspace, _ *fakeChatTransport) bool {
				return strings.Contains(strings.ToLower(last(w)), "architecture")
			}},
		{"delivery set aside", func(_ *testing.T, w *Workspace) { ready(w) },
			[]string{"y enter Deliver", "n enter "}, "n\n",
			func(w *Workspace, _ *fakeChatTransport) bool {
				return len(w.boardInbox()) == 1 && strings.Contains(waitingFrame(w, 120, 40), "y enter Show delivery actions")
			}},
		{"delivery shown again", func(_ *testing.T, w *Workspace) { ready(w) },
			[]string{"y enter Deliver"}, "n\ny\n",
			func(w *Workspace, _ *fakeChatTransport) bool {
				return len(w.boardInbox()) == 1 && strings.Contains(waitingFrame(w, 120, 40), "y enter Deliver")
			}},
		// The fixture has no final check to deliver, so the owner's
		// authority answers y; it must be asked, and nothing else.
		{"delivery confirmed", func(_ *testing.T, w *Workspace) { ready(w) },
			[]string{"y enter Deliver"}, "y\n",
			func(w *Workspace, _ *fakeChatTransport) bool {
				return len(w.boardInbox()) == 1 && strings.Contains(waitingFrame(w, 120, 40), "not found")
			}},
		{"permission", func(_ *testing.T, w *Workspace) { dvInbox(w, "one.example") },
			[]string{"y enter Allow", "n enter "}, "n\n",
			func(w *Workspace, _ *fakeChatTransport) bool { return len(w.boardInbox()) == 0 }},
		{"pause", func(_ *testing.T, w *Workspace) {
			p := waitingManual(w, marshal.Queued)
			p.run.State = marshal.AwaitingUser
			p.run.Pause = &marshal.Pause{Reason: "every lane is held", Code: marshal.CodeLaneAdmission, Action: marshal.PauseResume, NoticeID: "n1"}
			w.setMarshalPanel(newMarshalPanel(p.RunID, "codex", p.run, ""))
		}, []string{"every lane is held", "y enter "}, "y\n",
			func(w *Workspace, _ *fakeChatTransport) bool {
				return !strings.Contains(last(w), "The Board changed") && w.GetUIState().LastCommand != "/view console"
			}},
	} {
		for _, structured := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s structured=%t clicked=true", tc.name, structured), func(t *testing.T) {
				w, tr := waitingConsole(t, structured)
				tc.set(t, w)
				for _, key := range strings.ReplaceAll(tc.keys, "\n", "") {
					clickAnswer(t, w, key)
				}
				pumpUntil(t, w, "the click on "+tc.keys, func() bool {
					return strings.Contains(last(w), "The Board changed") || tc.done(w, tr)
				})
				if strings.Contains(last(w), "The Board changed") {
					t.Fatal(last(w))
				}
			})
			t.Run(fmt.Sprintf("%s structured=%t", tc.name, structured), func(t *testing.T) {
				w, tr := waitingConsole(t, structured)
				tc.set(t, w)
				lines, _, _ := w.frameLinesFull(120, 40)
				text := StripANSI(strings.Join(lines, "\n"))
				for _, want := range tc.show {
					if !strings.Contains(text, want) {
						t.Errorf("the card does not show %q:\n%s", want, text)
					}
				}
				waitingPress(w, tc.keys)
				// Some answers finish in the background and post back.
				pumpUntil(t, w, "the answer of "+tc.keys, func() bool {
					return strings.Contains(last(w), "The Board changed") || tc.done(w, tr)
				})
				if strings.Contains(last(w), "The Board changed") || !tc.done(w, tr) {
					t.Fatalf("%q did not answer the card: output %q sent %q\n%s", tc.keys, last(w), tr.sentTurns(), waitingFrame(w, 120, 40))
				}
			})
		}
	}
}

// The runtime's checked delivery is not in the inbox; it still waits only once.
func TestConsoleDeliveryWaitsOnce(t *testing.T) {
	w, _ := waitingConsole(t, true)
	delivery := permission.Request{Kind: permission.OwnerDeliveryKind, Object: "main", OwnerConfirmation: true, RunID: "RUN-deliver", Scope: "1 file changed", Reason: "Reviewed", Detail: "c0ffee"}
	run := marshal.Run{State: marshal.Verifying, PlanID: "PLAN-1", PlanVersion: 1, Settings: marshal.DefaultSettings(), Tasks: []marshal.Task{{PlanTaskID: "a", State: marshal.Merged}}}
	run.Settings.WorkMode = marshal.WorkModeAuto
	w.boardSettings.workMode, w.boardSettings.chooseWorkMode = "auto", false
	w.deliveryStatus = func(string) (permission.Request, bool) { return delivery, false }
	w.setMarshalPanel(newMarshalPanel(delivery.RunID, "codex", run, ""))
	if text := waitingFrame(w, 120, 40); !strings.Contains(text, "Deliver to main") || strings.Contains(text, "1 of 2") {
		t.Fatal(text)
	}
}

// The Manual step y runs on the classic Board is on the Console's card.
func TestConsoleManualCardRunsTheNextStep(t *testing.T) {
	built := "review"
	if marshal.ManualSafeguardsOptional {
		built = "merge"
	}
	for state, step := range map[marshal.TaskState]string{marshal.HandedIn: built, marshal.Accepted: "merge", marshal.Queued: "build"} {
		w, _ := waitingConsole(t, true)
		waitingManual(w, state)
		if text := waitingFrame(w, 120, 40); !strings.Contains(text, "y enter "+step+" order-1") {
			t.Errorf("%s: no key for %s:\n%s", state, step, text)
		}
		waitingPress(w, "y")
		if got := w.GetUIState().LastCommand; got != "/view console" {
			t.Errorf("%s: y alone ran %q", state, got)
		}
		waitingPress(w, "y\n")
		want := "/marshal " + step + " order-1"
		pumpUntil(t, w, want, func() bool { return w.GetUIState().LastCommand == want })
		w, _ = waitingConsole(t, true)
		waitingManual(w, state)
		clickAnswer(t, w, 'y')
		pumpUntil(t, w, "a click on "+want, func() bool { return w.GetUIState().LastCommand == want })
	}
}

// Another key than the one that asked cancels the question of a card.
func TestConsoleManualCardOtherKeyCancels(t *testing.T) {
	w, _ := waitingConsole(t, true)
	waitingManual(w, marshal.Queued)
	waitingFrame(w, 120, 40)
	waitingPress(w, "yn\n")
	if got := w.GetUIState(); got.LastCommand != "/view console" || strings.Contains(got.LastOutput, "behind the open panel") {
		t.Fatalf("y, n, Enter ran %q: %q", got.LastCommand, got.LastOutput)
	}
}

// A hand-in that cannot be merged says where its answer is.
func TestConsoleManualCardAnsweredElsewhere(t *testing.T) {
	w, _ := waitingConsole(t, true)
	p := waitingManual(w, marshal.HandedIn)
	p.run.Tasks[0].OwnerCheckState = marshal.OwnerCheckFailed
	w.setMarshalPanel(newMarshalPanel(p.RunID, "codex", p.run, ""))
	if text := waitingFrame(w, 120, 40); !strings.Contains(text, "waits on you") || !strings.Contains(text, "Ctrl+K") || strings.Contains(text, "y enter") {
		t.Fatalf("a failed check:\n%s", text)
	}
}

// The number on the card is the number of cards the arrows reach.
func TestConsoleWaitingNavigation(t *testing.T) {
	w, _ := waitingConsole(t, true)
	waitingManual(w, marshal.HandedIn, marshal.Merged)
	dvInbox(w, "one.example")
	first := waitingFrame(w, 120, 40)
	if !strings.Contains(first, "1 of 2") {
		t.Fatalf("no position:\n%s", first)
	}
	waitingPress(w, "9") // a stray key leaves the card
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyRight})
	second := waitingFrame(w, 120, 40)
	if !strings.Contains(second, "2 of 2") || strings.Contains(first, "one.example") == strings.Contains(second, "one.example") {
		t.Fatalf("Right did not show the other request:\n%s", second)
	}
	w.handleTerminalKey(t.Context(), KeyEvent{Type: KeyLeft})
	if text := waitingFrame(w, 120, 40); !strings.Contains(text, "1 of 2") {
		t.Fatalf("Left did not go back:\n%s", text)
	}
}

// The status line's count and the card's count come from the same Board.
func TestConsoleWaitingCount(t *testing.T) {
	for name, set := range map[string]func(*testing.T, *Workspace){
		"nothing":      func(*testing.T, *Workspace) {},
		"permissions":  func(_ *testing.T, w *Workspace) { dvInbox(w, "one.example", "two.example") },
		"requirements": func(t *testing.T, w *Workspace) { waitingRequirements(t, w, fullReqCard); dvInbox(w, "one.example") },
		"built":        func(_ *testing.T, w *Workspace) { waitingManual(w, marshal.HandedIn) },
		"built twice": func(_ *testing.T, w *Workspace) {
			waitingManual(w, marshal.HandedIn, marshal.HandedIn)
			dvInbox(w, "one.example")
		},
		"queued":  func(_ *testing.T, w *Workspace) { waitingManual(w, marshal.Queued); dvInbox(w, "one.example") },
		"dropped": func(_ *testing.T, w *Workspace) { waitingManual(w, marshal.Merged) },
		"failed check": func(_ *testing.T, w *Workspace) {
			p := waitingManual(w, marshal.HandedIn, marshal.HandedIn)
			p.run.Tasks[0].OwnerCheckState = marshal.OwnerCheckFailed
			w.setMarshalPanel(newMarshalPanel(p.RunID, "codex", p.run, ""))
		},
	} {
		w, _ := waitingConsole(t, true)
		set(t, w)
		waitingFrame(w, 120, 40)
		want := 0
		if a := vm.ProjectConsole(w.boardV2()).Attention; a != nil {
			if a.Remaining == nil {
				continue
			}
			want = *a.Remaining + 1
		}
		if got := len(w.attentionQueue().items); got != want {
			t.Errorf("%s: %d cards for %d waiting: %q", name, got, want, w.boardV2().Inbox.Lines)
		}
	}
}

// Stop and quit ask inside the Console, and leaving the question gives back
// the same card, focus and draft.
func TestConsoleAsksStopAndQuitInside(t *testing.T) {
	for _, structured := range []bool{false, true} {
		for name, tc := range map[string]struct{ keys, want string }{
			"Ctrl+X":  {"\x18", "Press Ctrl+X again"},
			"Shift+X": {"X", "Press Shift+X again"},
			"q":       {"q", "Leave this terminal?"},
			"Ctrl+C":  {"\x03", "Press Ctrl+C again"},
		} {
			w, _ := waitingConsole(t, structured)
			dvInbox(w, "one.example")
			w.palette.consoleStatus.focus.text = "saved draft"
			full := func() string {
				lines, _, _ := w.frameLinesFull(120, 40)
				return StripANSI(strings.Join(lines, "\n"))
			}
			full()
			statusPress(t, w, "n", tc.keys)
			text := full()
			rows := strings.Split(text, "\n")
			if !strings.Contains(text, tc.want) || !strings.HasPrefix(rows[len(rows)-1], " KEYS ") || strings.Contains(text, "From you  ") ||
				!strings.Contains(text, "one.example") || !strings.Contains(text, "saved draft") || strings.Contains(text, "enter Deny") {
				t.Errorf("structured=%t %s left the Console:\n%s", structured, name, text)
			}
			if structured && strings.Contains(waitingFrame(w, 120, 40), "MARSHAL CHAT") {
				t.Errorf("%s brought the chat pane back", name)
			}
			statusPress(t, w, "\x1b")
			text = full()
			if strings.Contains(text, tc.want) || !strings.Contains(text, "n enter Deny") || !strings.Contains(text, "saved draft") || len(w.boardInbox()) != 1 {
				t.Errorf("structured=%t %s: Esc did not give the card back:\n%s", structured, name, text)
			}
		}
	}
}

// Ctrl+K finds the Manual steps of a task by their own words.
func TestPaletteOffersManualSteps(t *testing.T) {
	for _, console := range []bool{false, true} {
		w, _ := waitingConsole(t, true)
		if !console {
			typeClassic(t, w)
		}
		waitingManual(w, marshal.Queued, marshal.HandedIn, marshal.Accepted, marshal.Merged)
		for step, tasks := range map[string][]string{"Build": {"order-1"}, "Review": {"order-2"}, "Merge": {"order-3"}} {
			if marshal.ManualSafeguardsOptional && step != "Review" {
				tasks = append(tasks, "order-2")
			}
			statusPress(t, w, "\x0b")
			for _, r := range strings.ToLower(step) {
				statusPress(t, w, string(r))
			}
			var got []string
			for _, a := range w.palette.filtered {
				if task, ok := strings.CutPrefix(a.Title, step+" "); ok && !a.Disabled && strings.HasPrefix(a.ID, "manual.") {
					got = append(got, task)
				}
			}
			slices.Sort(got)
			slices.Sort(tasks)
			if !slices.Equal(got, tasks) {
				t.Errorf("console=%t %s offers %q, want %q", console, step, got, tasks)
			}
			statusPress(t, w, "\x1b")
		}
	}
}

func typeClassic(t *testing.T, w *Workspace) {
	t.Helper()
	consoleViewCommand(t, w, t.Context(), "/view board")
	waitingFrame(w, 120, 40)
}

// A palette row runs the command its owner could have typed, and offers no
// step that command refuses.
func TestPaletteManualStepRuns(t *testing.T) {
	w, _ := waitingConsole(t, true)
	p := waitingManual(w, marshal.Queued)
	statusPress(t, w, "\x0b", "b", "u", "i", "l", "d", "\r")
	if got := w.GetUIState(); got.LastCommand == "/marshal build order-1" || !strings.Contains(got.LastOutput, "to build order-1") {
		t.Fatalf("the row did not ask first: ran %q, says %q", got.LastCommand, got.LastOutput)
	}
	statusPress(t, w, "\r")
	pumpUntil(t, w, "build", func() bool { return w.GetUIState().LastCommand == "/marshal build order-1" })

	rows := func(change func(*marshal.Run)) (out []string) {
		run := p.run
		run.Tasks = slices.Clone(p.run.Tasks)
		change(&run)
		for _, a := range w.manualStepRows(newMarshalPanel(p.RunID, "codex", run, ""), "") {
			out = append(out, a.Command)
		}
		return out
	}
	for name, change := range map[string]func(*marshal.Run){
		"Auto":   func(r *marshal.Run) { r.Settings.WorkMode = marshal.WorkModeAuto },
		"closed": func(r *marshal.Run) { r.State = marshal.Closed },
		"busy":   func(r *marshal.Run) { r.Operation = &marshal.LifecycleOperation{} },
		"merged": func(r *marshal.Run) { r.Tasks[0].State = marshal.Merged },
	} {
		if got := rows(change); len(got) != 0 {
			t.Errorf("%s offers %q", name, got)
		}
	}
	failed := rows(func(r *marshal.Run) {
		r.Tasks[0] = waitingManual(w, marshal.HandedIn).run.Tasks[0]
		r.Tasks[0].OwnerCheckState = marshal.OwnerCheckFailed
	})
	if slices.Contains(failed, "/marshal merge order-1") || !slices.Contains(failed, "/marshal review order-1") {
		t.Errorf("a failed check offers %q", failed)
	}
}

// A sentence typed with a Space first opens the palette and can name a
// Manual step. It runs nothing, in either view.
func TestPaletteManualStepsIgnoreTypedSentences(t *testing.T) {
	for _, console := range []bool{false, true} {
		for _, text := range []string{" build\n", " review\n", " merge\n", " merge\n\n", " build it\n"} {
			w, _ := waitingConsole(t, true)
			if !console {
				typeClassic(t, w)
			}
			waitingManual(w, marshal.Queued, marshal.HandedIn, marshal.Accepted)
			waitingFrame(w, 120, 40)
			before := w.GetUIState().LastCommand
			log := recordActions(t)
			c := newTypingClock(t)
			c.advance(c.now.Add(5 * time.Second))
			if typeTimed(w, c, text, 700*time.Millisecond, 90*time.Millisecond) {
				t.Fatalf("console=%t: typing %q quit Marshal", console, text)
			}
			if got := w.GetUIState().LastCommand; got != before || log.String() != "" {
				t.Errorf("console=%t: typing %q ran %q %s", console, text, got, log.String())
			}
		}
	}
}
