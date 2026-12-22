package tui

import (
	"context"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/tui/board/layout"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// boardKey is one key of the Board as the help overlay and the command
// palette show it. boardKeymap is the one table both read, so they cannot
// list different keys; TestBoardKeymapBound presses each against the real
// handlers.
type boardKey struct {
	// Group is the heading the key is listed under.
	Group string
	// Keys is how the key is written, alternatives separated by two
	// spaces: "8  b".
	Keys string
	// What is what the key does.
	What string
	// View names the view the key opens; the palette offers "Open <View>
	// view" for it.
	View string
	// Command is the command the palette runs for the key; Press the key
	// the palette sends instead. A key with neither is listed only.
	Command string
	Press   *KeyEvent
	// Class is what the entry's keys may do (keymap.go); Except gives a
	// key of the entry that differs its own class.
	Class  KeyClass
	Except map[string]KeyClass
	// Listed marks an entry whose Keys describes rather than names a key:
	// it is typed into a confirmation another key opened.
	Listed bool
	// HelpOnly keeps an entry in the help and out of the palette: its Keys
	// is a key chord the palette cannot send or a typed /command, which a
	// palette row never shows.
	HelpOnly bool
	// Direct says why a confirm key acts at once instead of opening a
	// confirmation: a key the Board's spec keeps unchanged, or a view key
	// whose confirmation is still owed. TestBoardKeymapClasses pins the
	// list, so a new one cannot slip in.
	Direct string
	// ID is the action's stable name, unique across the table and written
	// lower-case dotted ("view.host", "marshal.say"). The help, the
	// palette, the hint bar and every mouse button name one action by it,
	// so the one registry drives them all and they cannot drift.
	ID string
	// Hint is the one-to-three word label the hint bar shows for the key
	// ("say", "help"); empty keeps the key out of the hint bar.
	Hint string
	// When reports whether the action can run right now; nil means it
	// always can. It reads only in-memory state (atomics, boardUI, the
	// inbox), never disk, tmux or the store, because it runs on the paint
	// path when the palette or the hint bar asks.
	When func(*Workspace) bool
	// Why is one plain sentence for why the action cannot run now, shown on
	// the palette's disabled rows and when a click lands on an off hint. It
	// is required whenever When is set.
	Why func(*Workspace) string
	// Run, when set, is what runBoardAction does for the action instead of
	// the palette's path: the hint bar's rows route a click to the same
	// handler the key reaches (board_hints.go). It adds no behaviour of its
	// own.
	Run func(*Workspace, context.Context)
	// Core marks one of the owner's primary actions shown first when the
	// palette opens with an empty query. CoreOrder (1..N) fixes their
	// display order; CoreKey and CoreLabel are the single key and short
	// label shown in the core grid. Search also matches CoreLabel, so a
	// row that left the core grid keeps it as the words it is found by.
	Core      bool
	CoreOrder int
	CoreKey   string
	CoreLabel string
}

// runViewOff is the Why of a view that needs a run: runViewWhy while there is
// none, else the fixed sentence for a session that cannot read the view.
func runViewOff(name, noSource string) func(*Workspace) string {
	return func(w *Workspace) string {
		if !w.hasRun() {
			return runViewWhy(name)
		}
		return noSource
	}
}

func pressRune(r rune) *KeyEvent { return &KeyEvent{Type: KeyRune, Rune: r} }

// reason wraps a fixed sentence as a Why, the common case where the one
// reason an action is off does not depend on more of the workspace.
func reason(s string) func(*Workspace) string { return func(*Workspace) string { return s } }

// boardKeymap is every key the Board binds, in the order help lists them.
var boardKeymap = []boardKey{
	{Group: "VIEWS", Keys: "1", What: "back to the Board", View: "Board", Press: pressRune('1'), Class: KeyOpen, ID: "view.board", Hint: "board", When: func(w *Workspace) bool { return w.boardVisible() && !w.onBoardHome() }, Why: reason("No view is open to leave.")},
	{Group: "VIEWS", What: "host: temperature, disk, guards", View: "Host", Press: pressRune('2'), Class: KeyOpen, ID: "view.host", Hint: "host", When: func(w *Workspace) bool { return w.hostWatch.Load() != nil }, Why: reason("Host vitals are not available in this session.")},
	{Group: "VIEWS", What: "memory: review queue", View: "Memory", Press: pressRune('3'), Class: KeyOpen, ID: "view.memory", Hint: "memory", When: func(w *Workspace) bool { return w.memorySrc() != nil }, Why: reason("The memory review queue has nothing to show in this session.")},
	{Group: "VIEWS", What: "providers: harness health", View: "Providers", Press: pressRune('4'), Class: KeyOpen, ID: "view.providers", Hint: "providers", When: func(w *Workspace) bool { return w.providerSrc() != nil }, Why: reason("Provider health has nothing to show in this session.")},
	{Group: "VIEWS", What: "plan: task graph and plan versions", View: "Plan", Press: pressRune('7'), Class: KeyOpen, ID: "view.plan", Hint: "plan", When: func(w *Workspace) bool { return w.planSrc() != nil && w.planRunID() != "" }, Why: runViewOff("Plan", "There is no plan to show in this session.")},
	{Group: "VIEWS", What: "architecture and business process", View: "Architecture", Press: pressRune('8'), Class: KeyOpen, ID: "view.architecture", Hint: "architecture", When: func(w *Workspace) bool { return w.archSrc() != nil }, Why: reason("There is no architecture to show in this session.")},

	{Group: "VIEWS", What: "Verification results", View: "Verify", Class: KeyOpen, ID: "view.verify", When: func(w *Workspace) bool { return w.boardVisible() && w.hasRun() && w.verifySrc() != nil }, Why: runViewOff("Verify", "Verification results are unavailable.")},
	{Group: "VIEWS", What: "Security and permission details", View: "Security", Class: KeyOpen, ID: "view.security", When: func(w *Workspace) bool { return w.boardVisible() && w.hasRun() && w.securitySrc() != nil }, Why: runViewOff("Security", "Security details are unavailable.")},
	{Group: "VIEWS", What: "Open the classic transcript", Command: "/view classic", Class: KeyOpen, ID: "view.classic"},
	{Group: "VIEWS", What: "Return from the classic transcript to the Board", Command: "/view board", Class: KeyOpen, ID: "view.from-classic", When: func(w *Workspace) bool { return !w.boardVisible() }, Why: reason("The Board is already open.")},
	{Group: "VIEWS", What: "Show the active worker pane", Command: "/view worker", Class: KeyOpen, ID: "view.worker"},
	{Group: "VIEWS", What: "Show the Board and worker side by side", Command: "/view side-by-side", Class: KeyOpen, ID: "view.split"},
	{Group: "VIEWS", What: "Focus the Board pane", Command: "/view focus", Class: KeyOpen, ID: "view.focus"},
	{Group: "VIEWS", What: "Use Marshal's native chat view", Command: "/view chat native", Class: KeyOpen, ID: "view.chat-native"},
	{Group: "VIEWS", What: "Use the provider chat view in tmux", Command: "/view chat tmux", Class: KeyOpen, ID: "view.chat-tmux"},

	// Home has five keys, the Core rows of the palette: Enter, w, s, Ctrl+X, q.
	{Group: "HOME", Keys: "Enter", What: "open the Marshal chat; with a From-you card, answer yes", Press: &KeyEvent{Type: KeyEnter}, Class: KeyOpen, ID: "home.chat", Hint: "chat", Core: true, CoreOrder: 1, CoreKey: "Enter", CoreLabel: "open the Marshal chat", When: func(w *Workspace) bool { return w.boardVisible() && !w.anyBodyView() && w.boardUI.homePage == "" }, Why: reason("Go home first: Esc. On a page, Enter shows the selected row.")},
	{Group: "HOME", Keys: "w", What: "open the Web Board: every card", Press: pressRune('w'), Class: KeyOpen, ID: "home.web", Hint: "web", Core: true, CoreOrder: 2, CoreKey: "w", CoreLabel: "open the Web Board", When: (*Workspace).boardVisible, Why: reason("The Board is not shown.")},
	{Group: "HOME", Keys: "s", What: "say it to the Marshal, Enter", Press: pressRune('s'), Class: KeyOpen, ID: "marshal.say", Hint: "say", Core: true, CoreOrder: 3, CoreKey: "s", CoreLabel: "say to the Marshal", When: func(w *Workspace) bool { return w.boardVisible() }, Why: reason("Open the Board first.")},
	{Group: "HOME", Keys: "Ctrl+X", What: "Stop (Ctrl+X or Shift+X twice)", Press: &KeyEvent{Type: KeyCtrlX}, Hint: "Stop", Class: KeyConfirm, Direct: "spec: Ctrl+X on the Board confirms Stop on the second press", ID: "workers.stop", Core: true, CoreOrder: 4, CoreKey: "Ctrl+X", CoreLabel: "Stop"},
	{Group: "HOME", Keys: "q", What: "leave: q asks, then ⏎ leaves this terminal", Press: pressRune('q'), Class: KeyConfirm, ID: "home.quit", Hint: "quit", Core: true, CoreOrder: 5, CoreKey: "q", CoreLabel: "quit"},
	{Group: "HOME", Keys: "y", What: "do the safe step named under From you", Press: pressRune('y'), Class: KeyConfirm, ID: "task.retry", Hint: "yes", CoreLabel: "retry the stuck step", When: (*Workspace).homeYesReady, Why: reason("Nothing safe to continue now: decide a waiting card here (Ctrl+K, decide) or on the Web Board (w).")},
	{Group: "HOME", What: "decide the waiting card", Press: pressRune('o'), Class: KeyOpen, ID: "home.decide", When: func(w *Workspace) bool {
		if !w.boardVisible() {
			return false
		}
		// A selected Inbox row names its card even while another (the
		// chat's question) comes first; homeDecideKey opens that one.
		if w.boardUI.homePage == homePageInbox && w.selectedInboxDecision() != "" {
			return true
		}
		_, _, ok := w.decisionFocusTarget("")
		return ok
	}, Why: reason("No card waits for you.")},
	{Group: "HOME", What: "run: stages, lanes, tasks, Activity", Press: pressRune('r'), Class: KeyOpen, ID: "home.run", Hint: "run", When: homeShown, Why: reason("Leave the view first: Esc.")},
	{Group: "HOME", What: "inbox: everything waiting for you", Press: pressRune('i'), Class: KeyOpen, ID: "home.inbox", Hint: "inbox", When: homeShown, Why: reason("Leave the view first: Esc.")},
	{Group: "HOME", What: "readiness: checks, providers, limits", Press: pressRune('c'), Class: KeyOpen, ID: "home.ready", Hint: "readiness", When: homeShown, Why: reason("Leave the view first: Esc.")},
	{Group: "HOME", Keys: "Esc", What: "close a view, help", Class: KeyOpen, ID: "board.close", Hint: "esc", When: func(w *Workspace) bool { return w.anyBodyView() || w.boardHelp.Load() }, Why: reason("Nothing is open to close.")},
	{Group: "HOME", Keys: "a/A  m/M", What: "when asked: Auto / Manual", HelpOnly: true, Class: KeyConfirm, ID: "home.workmode"},
	{Group: "HOME", Keys: "r", What: "on a pause or error card: report this (Report a problem form)", HelpOnly: true, Class: KeyOpen, ID: "home.report"},
	{Group: "MANUAL", Keys: "/marshal <step>", What: "Manual: build review return merge close", Listed: true, HelpOnly: true, Command: "/marshal", Class: KeyOpen, ID: "manual.stages"},
	{Group: "MANUAL", Keys: "/marshal build <task>", What: "Rebuild carries the last hand-in. Hand-in stages resolved conflicts.", Listed: true, HelpOnly: true},
	{Group: "MANUAL", Keys: "--from-scratch", What: "Add to build to start fresh", Listed: true, HelpOnly: true},
	{Group: "BOARD", What: "Open the working-tree diff", Command: "/diff", Class: KeyOpen, ID: "task.diff", Hint: "diff"},
	{Group: "BOARD", What: "open the architecture summary or browser review", Command: "/marshal architecture", Class: KeyOpen, ID: "architecture.browse", When: (*Workspace).boardWorkModeChosen, Why: reason("Choose a work mode first: a/A for Auto or m/M for Manual.")},

	{Group: "IN A VIEW", Keys: "a  r  i", What: "memory: a keep/confirm, r reject candidates only, i evidence", Class: KeyConfirm, Except: map[string]KeyClass{"i": KeyOpen}, ID: "memory.decide", When: func(w *Workspace) bool { return w.memView.Load() }, Why: reason("Open the Memory view first.")},
	{Group: "IN A VIEW", Keys: "PgUp PgDn", What: "memory: scroll", Class: KeyMove, ID: "memory.scroll", When: func(w *Workspace) bool { return w.memView.Load() }, Why: reason("Open the Memory view first.")},
	{Group: "IN A VIEW", Keys: "v", What: "providers: verify harness, Enter", Press: pressRune('v'), Class: KeyConfirm, ID: "providers.verify", Hint: "verify", When: func(w *Workspace) bool { return w.provView.Load() }, Why: reason("Open the Providers view first.")},
	{Group: "IN A VIEW", Keys: "r", What: "providers: route around, then Enter", Class: KeyConfirm, ID: "providers.route", When: func(w *Workspace) bool { return w.provView.Load() }, Why: reason("Open the Providers view first.")},
	{Group: "IN A VIEW", Keys: "o", What: "architecture: open in the browser", Press: pressRune('o'), Class: KeyOpen, ID: "arch.open", Hint: "open in browser", When: func(w *Workspace) bool { return w.archView.Load() }, Why: reason("Open the Architecture view first.")},

	{Group: "MARSHAL", What: "change the Marshal", Hint: "Marshal", Press: pressRune('m'), Class: KeyOpen, ID: "marshal.pick", When: (*Workspace).boardWorkModeChosen, Why: reason("Choose a work mode first: a/A for Auto or m/M for Manual.")},
	{Group: "MARSHAL", Keys: "F11", What: f11Help, Hint: "chat", Press: &KeyEvent{Type: KeyF11}, Class: KeyOpen, ID: "marshal.chat"},
	{Group: "MARSHAL", Keys: "/", What: "Open command completion", Class: KeyOpen, ID: "command.line", Hint: "command"},
	{ID: "palette", Group: "MARSHAL", Keys: "space  Ctrl+K", What: "all actions; type to filter", Hint: "actions", Class: KeyOpen},
	{Group: "MARSHAL", What: "Open the keys help overlay", Press: pressRune('?'), Class: KeyOpen, ID: "help", Hint: "help", When: (*Workspace).boardVisible, Why: reason("Open the Board first.")},
	{Group: "MARSHAL", Keys: "Ctrl+C", What: "interrupt; twice to exit", Class: KeyConfirm, Direct: "spec: ^C unchanged, it interrupts; a second press exits", ID: "interrupt"},

	{Group: "MORE ACTIONS", What: "List palette actions and commands", Command: "/help", Class: KeyOpen, ID: "fkey.help"},
	{Group: "MORE ACTIONS", What: "Review work", Command: "/review", Class: KeyOpen, ID: "fkey.review"},
	{Group: "MORE ACTIONS", What: "Show run status", Command: "/status", Class: KeyOpen, ID: "fkey.status"},
	{Group: "MORE ACTIONS", What: "List models", Command: "/models", Class: KeyOpen, ID: "fkey.models"},
	{Group: "MORE ACTIONS", What: "Inspect MCP failure", Class: KeyOpen, ID: "fkey.mcp", When: (*Workspace).mcpFailed, Why: reason(mcpNoFailure)},
	{Group: "MORE ACTIONS", What: "Open native Codex", Command: "/codex", Class: KeyOpen, ID: "fkey.codex"},
	{Group: "MORE ACTIONS", What: "Open native Claude", Command: "/claude", Class: KeyOpen, ID: "fkey.claude"},
	{Group: "MORE ACTIONS", What: "Open native OpenCode", Command: "/opencode", Class: KeyOpen, ID: "fkey.opencode"},
	{Group: "MORE ACTIONS", What: "Check for updates", Command: "/update", Class: KeyOpen, ID: "fkey.update"},
	{Group: "MORE ACTIONS", What: "Open native Antigravity", Command: "/agy", Class: KeyOpen, ID: "fkey.agy"},
}

// homeShown reports whether the home, or one of its pages, is on screen.
func homeShown(w *Workspace) bool { return w.boardVisible() && !w.anyBodyView() }

func (w *Workspace) onBoardHome() bool { return homeShown(w) && w.boardUI.homePage == "" }

// boardStopWaiting reports whether a stopped run is waiting with an empty
// inbox, the only time run.stopped's Enter arms what the stop suggests and a
// second Enter does it.
func (w *Workspace) boardStopWaiting() bool {
	if len(w.boardInbox()) > 0 {
		return false
	}
	w.mu.RLock()
	p := w.state.Marshal
	w.mu.RUnlock()
	if p == nil {
		return false
	}
	// The same notice the inbox's Enter reads (handleBoardKey), so the row
	// is on exactly when that Enter would arm the stop.
	_, ok := w.stopVisual(p).stopNotice()
	return ok
}

// action is the entry as a palette action: the view entry for a view's key,
// the key entry otherwise. runBoardAction and boardPaletteActions both build
// it, so a click, the palette and the hint bar run the one same thing.
func (k boardKey) action() PaletteAction {
	a := PaletteAction{
		ID: k.ID, Category: "KEY", Title: k.What, Description: k.Group, Shortcut: k.Keys,
		Command: k.Command, Key: k.Press, Run: k.Run, Pane: k.pane(),
		Core: k.Core, CoreOrder: k.CoreOrder, CoreKey: k.CoreKey, CoreLabel: k.CoreLabel,
	}
	if k.View != "" {
		a.Category, a.Title, a.View = "VIEW", "Open "+k.View+" view", true
		if k.View == "Board" {
			a.Title = "Open the Board"
		}
	}
	return a
}

// available reports whether the action can run now and, when not, why.
func (k boardKey) available(w *Workspace) (bool, string) {
	if k.When == nil || k.When(w) {
		return true, ""
	}
	if k.Why != nil {
		return false, k.Why(w)
	}
	return false, ""
}

// boardAction is the registry entry with id, a key's or a hint bar row's
// (boardHintKeymap); ok is false for an unknown id.
func boardAction(id string) (boardKey, bool) {
	for _, table := range [][]boardKey{boardKeymap, boardHintKeymap} {
		for _, k := range table {
			if k.ID == id {
				return k, true
			}
		}
	}
	return boardKey{}, false
}

// boardPaletteActions is the keymap as palette entries: one "Open <View>
// view" per view first, then every other key. With a workspace it marks the
// entries that cannot run now disabled and why; a nil workspace (the static
// constructor) leaves every entry available.
func boardPaletteActions(w *Workspace) []PaletteAction {
	var views, keys []PaletteAction
	for _, k := range boardKeymap {
		if k.HelpOnly {
			continue
		}
		a := k.action()
		if w != nil {
			if ok, why := k.available(w); !ok {
				a.Disabled, a.Reason = true, why
			}
		}
		if k.View != "" {
			views = append(views, a)
			continue
		}
		if k.Command == "" && k.Press == nil && k.Run == nil {
			a.Disabled, a.Reason = true, "press "+k.Keys
		}
		keys = append(keys, a)
	}
	if w != nil && w.boardVisible() {
		p := w.marshalPanel()
		addReturn := func(panel *MarshalPanel, prefix string) {
			if panel == nil || panel.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual || panel.State == marshal.Closed {
				return
			}
			for _, task := range panel.run.Tasks {
				if task.State == marshal.HandedIn || task.State == marshal.Accepted {
					target := prefix + task.PlanTaskID
					keys = append(keys, PaletteAction{ID: "manual.return/" + target, Category: "MANUAL", Title: "Return " + target + " for rework", Command: "/marshal return " + target + " "})
				}
			}
		}
		keys = append(keys, w.manualStepRows(p, "")...)
		addReturn(p, "")
		if p != nil {
			for _, task := range p.Board.Tasks {
				id, runID := task.ID, p.RunID
				keys = append(keys, PaletteAction{
					ID: "task.details/" + id, Category: "TASKS", Title: "Inspect task " + id, Description: task.Title,
					Run: func(w *Workspace, _ context.Context) {
						if w.paletteRunCurrent(runID) {
							w.enterPageRow(homePageRun, "task:"+id)
						}
					},
				}, PaletteAction{
					ID: "task.model/" + id, Category: "TASKS", Title: "Change task model for " + id, Description: task.Title,
					Run: func(w *Workspace, ctx context.Context) {
						command := "/task-model " + id
						w.runCommandFunc(ctx, command, func(ctx context.Context) (string, error) {
							if p := w.marshalPanel(); p == nil || p.RunID != runID {
								return paletteRunChanged, nil
							}
							return w.handleCommand(ctx, command)
						})
					},
				})
			}
			for _, lane := range p.Board.Lanes {
				worker, runID := lane.Worker, p.RunID
				if lane.Pane == "" {
					continue
				}
				keys = append(keys, PaletteAction{
					ID: "worker.pane/" + worker, Category: "WORKERS", Title: "Open worker pane " + worker, Description: lane.TaskID,
					Run: func(w *Workspace, _ context.Context) {
						if w.paletteRunCurrent(runID) {
							w.openWorkerPaneFromPalette(worker)
						}
					},
				})
			}
		}
		if history := w.manualRunHistory.Load(); history != nil {
			for _, saved := range *history {
				if p == nil || saved.panel.RunID != p.RunID {
					keys = append(keys, w.manualStepRows(saved.panel, saved.panel.RunID+"/")...)
					addReturn(saved.panel, saved.panel.RunID+"/")
				}
			}
		}
	}
	return append(views, keys...)
}

// manualStepRows are the palette's Build, Review and Merge for the tasks of a
// Manual run whose typed command MARSHAL would take now. They read memory
// only; the command checks again when it runs.
func (w *Workspace) manualStepRows(p *MarshalPanel, prefix string) []PaletteAction {
	if p == nil || p.run.Settings.EffectiveWorkMode() != marshal.WorkModeManual || p.run.Operation != nil || w.manualBuildRunning(p.RunID) {
		return nil
	}
	run := p.run
	var rows []PaletteAction
	add := func(step string, task marshal.Task) {
		target := prefix + task.PlanTaskID
		rows = append(rows, PaletteAction{ID: "manual." + step + "/" + target, Category: "MANUAL",
			Title: strings.ToUpper(step[:1]) + step[1:] + " " + target, Description: task.Title, Command: "/marshal " + step + " " + target})
	}
	for _, task := range run.Tasks {
		_, checked := p.manualMerges[task.PlanTaskID]
		checked = checked && p.manualMerges[task.PlanTaskID].Attempt != 0
		switch run.State {
		case marshal.Drafting:
			if marshal.ManualSafeguardsOptional && !run.Process05Bound && task.State == marshal.Queued && len(task.DependsOn) == 0 {
				add("build", task)
			}
		case marshal.Approved, marshal.Dispatching, marshal.Reviewing, marshal.Merging:
			switch task.State {
			case marshal.Queued, marshal.Returned, marshal.Reassigned:
				add("build", task)
			case marshal.HandedIn:
				if marshal.ManualSafeguardsOptional {
					add("build", task)
				}
				add("review", task)
			}
			legacy := (task.State == marshal.Accepted || marshal.ManualSafeguardsOptional && task.State == marshal.HandedIn) &&
				manualCheckAdvice(task) == "" && task.DoesNotCompile() == ""
			if checked || legacy {
				add("merge", task)
			}
		case marshal.AwaitingUser:
			if checked && run.Pause != nil && run.Pause.ResolvesWithOwnerMerge(task.PlanTaskID) {
				add("merge", task)
			}
		}
	}
	return rows
}

const paletteRunChanged = "The run changed. Open Ctrl+K again to see its tasks and workers."

// paletteRunCurrent checks that a run-scoped action still names the run
// that was shown when the operator opened the palette.
func (w *Workspace) paletteRunCurrent(runID string) bool {
	if p := w.marshalPanel(); p != nil && p.RunID == runID {
		return true
	}
	w.setOutput(paletteRunChanged, true)
	return false
}

// paletteCommand is a palette row that runs a command no Board key runs.
// When and Why work as a boardKey's do: When reads only in-memory state,
// and Why says in one sentence why the row is off.
type paletteCommand struct {
	PaletteAction
	When func(*Workspace) bool
	Why  func(*Workspace) string
}

// shippedPaletteCommands is what the shipped palette lists after the
// Board's keys: the user's commands no Board key runs. The capability
// registry's menus (claims, evidence, goal, team, policy…) are
// machinery the Marshal runs, so the shipped palette does not list them;
// their commands still type and complete. Stopping every worker is the
// Board's Ctrl+X row (workers.stop).
var shippedPaletteCommands = []paletteCommand{
	{PaletteAction: PaletteAction{ID: "run.resume", Category: "MARSHAL", Title: "Continue", Description: "Continue work stopped here", Command: "/continue"}},
	{PaletteAction: PaletteAction{ID: "run.close", Category: "MARSHAL", Title: "close the paused run without delivering", Description: "End the paused run; the finished work stays on the integration branch and nothing is delivered", Command: "/marshal close"}, When: func(w *Workspace) bool {
		p := w.marshalPanel()
		return p != nil && p.State == marshal.AwaitingUser && p.run.Pause != nil && p.run.FinalCheckOverride() == nil
	}, Why: func(w *Workspace) string {
		if p := w.marshalPanel(); p != nil && p.run.FinalCheckOverride() != nil {
			return "This run can be delivered as it is: /marshal close puts its work on your branch."
		}
		return "No run is paused."
	}},
	{PaletteAction: PaletteAction{ID: "web.open", Category: "MARSHAL", Title: "Open the Board in the browser", Description: "This Board on this computer only: see it and answer its card from the browser; /marshal web copy copies a private link", Command: "/marshal web"}},
	{PaletteAction: PaletteAction{ID: "app.doctor", Category: "MARSHAL", Title: "check the setup again", Description: "Run the health check the opening runs", Command: "/doctor"}},
	{PaletteAction: PaletteAction{ID: "report.problem", Category: "MARSHAL", Title: "Report a problem", Description: "Write what happened, paste a log, preview exactly what is sent, then Submit: opens the Web Board form", Command: "/report"}},
}

// row is the command as a palette row; with a workspace it is marked off,
// with why, when it cannot run now. A nil workspace (the static
// constructor) leaves it available, as boardPaletteActions does.
func (c paletteCommand) row(w *Workspace) PaletteAction {
	a := c.PaletteAction
	if w != nil && c.When != nil && !c.When(w) {
		a.Disabled, a.Reason = true, c.Why(w)
	}
	if w != nil && a.ID == "run.resume" {
		// The palette keeps these rows until it closes. Capture the rendered
		// revision now, before a new Board frame can replace it.
		target, command := w.boardUI.shownContinue, a.Command
		a.Run = func(w *Workspace, ctx context.Context) {
			w.runCommand(context.WithValue(ctx, boardContinueKey{}, target), command)
		}
	}
	return a
}

// paletteRegistryActions is paletteRegistryRows for the static palette.
func paletteRegistryActions() []PaletteAction { return paletteRegistryRows(nil) }

// paletteRegistryRows is what the palette lists after the Board's keys.
// The shipped edition lists shippedPaletteCommands only. The governed
// edition adds registry actions whose key or ID is absent from the Board
// keymap, plus rows for opening the Web Board and quitting.
func paletteRegistryRows(w *Workspace) []PaletteAction {
	if editionExtreme {
		out := make([]PaletteAction, 0, len(shippedPaletteCommands))
		for _, c := range shippedPaletteCommands {
			out = append(out, c.row(w))
		}
		return out
	}
	all := GlobalRegistry.ToPaletteActions()
	out := make([]PaletteAction, 0, len(all)+1)
	for _, a := range all {
		// update.check is the Board's fkey.update row; listing both shows /update twice.
		if oneOf(a.ID, "goal.pause", "goal.resume", "goal.cancel", "team.pause_resume", "update.check") {
			continue
		}
		if _, board := boardAction(a.ID); board || a.Shortcut != "" && boardBindsKey(a.Shortcut) {
			continue
		}
		out = append(out, a)
	}
	for _, c := range shippedPaletteCommands {
		if c.ID == "web.open" || c.ID == "run.resume" {
			out = append(out, c.row(w))
		}
	}
	return out
}

// boardBindsKey reports whether a boardKeymap entry lists key.
func boardBindsKey(key string) bool {
	for _, k := range boardKeymap {
		if slices.Contains(k.keys(), key) {
			return true
		}
	}
	return false
}

// runBoardAction runs one registry action the way its key would: the one
// path the palette, the hint bar and every mouse button take. An unknown id
// does nothing; an action that cannot run now says why instead.
func (w *Workspace) runBoardAction(ctx context.Context, id string) {
	k, ok := boardAction(id)
	if !ok {
		return
	}
	if run, why := k.available(w); !run {
		w.setOutput(why, true)
		return
	}
	w.runPaletteAction(ctx, k.action())
}

// pane is the Board pane or view the entry's keys act in: the inbox for
// the inbox's keys, the view a view's key names before its colon, none
// for a key that acts anywhere.
func (k boardKey) pane() string {
	switch k.Group {
	case "INBOX":
		return string(layout.Inbox)
	case "IN A VIEW":
		name, _, _ := strings.Cut(k.What, ":")
		return strings.ToUpper(name[:1]) + name[1:]
	}
	return ""
}

// inboxPaletteKeys are the inbox's keys the palette offers for each
// pending request, in the order it lists them.
var inboxPaletteKeys = []struct {
	key  rune
	verb string
}{
	{'a', "Allow once"},
	{'A', "Allow for the run"},
	{'d', "Deny"},
	{'i', "Inspect the request"},
	{'r', "Return with a reason"},
}

// paletteContext is what the palette ranks by as it opens on the Board:
// the open view or the focused pane, and the inbox's actions. The
// selection's request is the selected inbox item's when the inbox has the
// focus and the selected task's when the tasks have it (a parked task
// waits on it); the other pending requests follow it.
func (w *Workspace) paletteContext() PaletteContext {
	if !w.boardVisible() {
		return PaletteContext{}
	}
	var c PaletteContext
	for _, v := range []struct {
		open func() bool
		name string
	}{{w.hostView.Load, "Host"}, {w.memView.Load, "Memory"}, {w.provView.Load, "Providers"}, {w.verView.Load, "Verify"}, {w.secView.Load, "Security"}, {w.planView.Load, "Plan"}, {w.archView.Load, "Architecture"}} {
		if v.open() {
			c.Pane = v.name
		}
	}
	// The home screen has no panes; the inbox's decisions are the Web
	// Board's, so the palette offers none.
	if c.Pane == "" {
		c.Pane = "Home"
	}
	return c
}

// beginInboxFromPalette selects the entry's request in the inbox and
// opens the inbox's confirmation for its key over the Board, as the key
// pressed in the inbox would.
func (w *Workspace) beginInboxFromPalette(a PaletteAction) {
	items := w.boardInbox()
	want := slices.IndexFunc(items, func(it boardmodel.InboxItem) bool { return it.Request.Key() == a.Inbox })
	if !w.boardVisible() || want < 0 || a.Key == nil {
		w.setOutput("That request is no longer waiting in the inbox.", true)
		return
	}
	w.closeBodyViews()
	w.boardHelp.Store(false)
	w.boardUI.focus = layout.Inbox
	w.inboxView.Update(items)
	cur := slices.IndexFunc(items, func(it boardmodel.InboxItem) bool { return it.Request.Key() == w.inboxView.Selected() })
	w.inboxView.Move(want - cur)
	w.inboxView.Begin(a.Key.Rune)
}

// runPaletteAction does what a palette entry chose: opens the inbox's
// confirmation, opens its view, sends its key, or runs its command.
func (w *Workspace) runPaletteAction(ctx context.Context, a PaletteAction) {
	switch {
	case a.Inbox != "":
		w.beginInboxFromPalette(a)
	case a.Run != nil:
		a.Run(w, ctx)
	case a.View:
		w.openViewFromPalette(a)
	case a.Key != nil:
		w.pressBoardKey(ctx, *a.Key)
	case strings.HasPrefix(a.ID, "manual.return/"):
		w.openSay()
		w.composer.SetText(a.Command)
		w.setOutput("Enter the change you want, then press Enter.", false)
	case a.Command != "":
		w.runCommand(ctx, a.Command)
	}
}

// openViewFromPalette opens the entry's view in the Board's body, or the
// Board itself, whatever is open now.
func (w *Workspace) openViewFromPalette(a PaletteAction) {
	name := strings.TrimSuffix(strings.TrimPrefix(a.Title, "Open "), " view")
	if !w.boardVisible() {
		w.setOutput("The "+name+" view opens on the Board; there is no run on screen.", true)
		return
	}
	w.closeBodyViews()
	if a.Key.Rune == '1' {
		w.boardUI.homePage = ""
		return
	}
	if !w.switchBodyView(*a.Key) {
		w.setOutput("The "+name+" view has nothing to read in this session.", true)
	}
}

// pressBoardKey sends a key from the palette through the Board's own
// handlers, in the order the input loop tries them.
func (w *Workspace) pressBoardKey(ctx context.Context, event KeyEvent) {
	if event.Type == KeyCtrlX {
		w.handleTerminalKey(ctx, event)
		return
	}
	w.dropDecisionFocus()
	w.boardUI.paletteKey = true
	defer func() { w.boardUI.paletteKey = false }()
	if w.handleBoardKey(event) || w.handleBoardInboxKey(ctx, event) {
		return
	}
	w.handleShortcut(ctx, event)
}

// paletteHelp lists the same action names operators can search for.
func paletteHelp() string {
	var out strings.Builder
	out.WriteString("Ctrl+K (or Space) opens the action palette. Type to find an action.\n")
	group := ""
	for _, key := range boardKeymap {
		if key.HelpOnly || key.Command == "" && key.Press == nil && key.Run == nil {
			continue
		}
		if key.Group != group {
			group = key.Group
			out.WriteString("\n" + group + "\n")
		}
		action := key.action()
		out.WriteString("  " + action.Title)
		if action.Command != "" {
			out.WriteString(" · " + action.Command)
		}
		out.WriteByte('\n')
	}
	out.WriteString("\nTASKS AND WORKERS\n")
	out.WriteString("  Inspect task <id> · task details, instructions and review evidence\n")
	out.WriteString("  Change task model for <id> · /task-model <id>\n")
	out.WriteString("  Open worker pane <name> · available for live tmux panes\n")
	out.WriteString("\n  Continue · /continue\n  Type / to open command completion. Commands can open a scrollable answer.\n")
	return out.String()
}

// boardMouseHelp is what a left click does on the Board, as help lists
// it after the keys. Each line names a region handleBoardMouse acts on
// (board_mouse.go); TestBoardHelpListsMouse keeps the two together.
var boardMouseHelp = []struct{ Where, What string }{
	{"header chip", "in a view: open that view"},
	{"footer key", "press it; any click closes help"},
}

// helpLine is one line of the help overlay: its text and, for a key that a
// click can run, the registry ID runBoardAction runs for it. A listed-only
// key, a group heading and the mouse group carry no ID, so a click on them
// only closes help.
type helpLine struct {
	text string
	id   string
}

// helpHides omits keys unavailable on the current Board.
func (v boardVisual) helpHides(k boardKey) bool {
	switch k.ID {
	case "view.plan":
		return v.viewNoRun
	case "fkey.mcp":
		return !v.mcpFailed
	case "architecture.browse", "marshal.pick":
		return v.chooseWorkMode
	}
	return false
}

// boardHelpRows is the keymap as help lines, group by group, in columns
// of w cells, and the mouse's click targets after it.
func (v boardVisual) boardHelpRows(w int) [][]helpLine {
	var groups [][]helpLine
	group := ""
	for _, k := range boardKeymap {
		if v.helpHides(k) {
			continue
		}
		if k.Group != group {
			group = k.Group
			groups = append(groups, []helpLine{{text: v.strong(k.Group)}})
		}
		g := &groups[len(groups)-1]
		// A key that opens a view, sends a key or runs a command is clickable
		// (runBoardAction runs it, as its key does); a listed-only key does
		// nothing, so its line stays plain text. A KeyConfirm key still only
		// opens its confirmation, so the mouse never decides.
		id := ""
		if k.Press != nil || k.Command != "" || k.Run != nil {
			id = k.ID
		}
		// PadRight pads the common keys to a column but never clips a wider
		// entry ("space  Ctrl+K"), so every key still shows in full.
		// A description too long for the column wraps under itself (three rows
		// at most) instead of being cut.
		keys := PadRight(k.Keys, 11)
		label := k.What
		if k.Keys == "" {
			keys = PadRight("Ctrl+K", 11)
			label = k.action().Title
		}
		rows := boundedWrap(label, max(1, w-1-VisibleLen(keys)-1), 3)
		*g = append(*g, helpLine{text: PadCell(" "+v.strong(keys)+" "+rows[0], w), id: id})
		for _, r := range rows[1:] {
			*g = append(*g, helpLine{text: PadCell(strings.Repeat(" ", 2+VisibleLen(keys))+r, w)})
		}
	}
	mouse := []helpLine{{text: v.strong("MOUSE") + v.fg("dim", " left click; never decides")}}
	for _, m := range boardMouseHelp {
		mouse = append(mouse, helpLine{text: PadCell(" "+v.strong(PadCell(m.Where, 14))+" "+m.What, w)})
	}
	return append(groups, mouse)
}

// helpOverlay is the Board's help (?): every key of boardKeymap in a box
// w by h cells, in two columns when it is wide enough, scrolled down by
// scroll lines. It returns the lines, the furthest useful scroll, and the
// click regions of the clickable key lines, placed box-relative (row 0 is
// the box's top border, column 0 its left border) for the paint to offset.
func (v boardVisual) helpOverlay(w, h, scroll int, items ...console.PanelItem) ([]string, int, []boardHit) {
	inner := max(1, w-4-boxInset(w))
	cols := 1
	if inner >= 86 {
		cols = 2
	}
	colW := (inner - 3*(cols-1)) / cols
	groups := v.boardHelpRows(colW)
	if len(items) > 0 {
		group := []helpLine{{text: v.strong("CONSOLE")}}
		for _, item := range items {
			group = append(group, helpLine{text: consolePanelLine(item, v.theme, colW, false)})
		}
		groups = slices.Insert(groups, 0, group)
	}
	var col [2][]helpLine
	total := 0
	for _, g := range groups {
		total += len(g) + 1
	}
	c := 0
	for i, g := range groups {
		if cols == 2 && c == 0 && len(col[0]) > 0 && len(col[0])+len(g) > (total+1)/2 {
			c = 1
		}
		if cols == 2 && i == len(groups)-1 && len(col[0]) < len(col[1]) {
			// The mouse's group closes the shorter column, so help
			// scrolls no sooner than the keys alone make it.
			c = 0
		}
		if len(col[c]) > 0 {
			col[c] = append(col[c], helpLine{})
		}
		col[c] = append(col[c], g...)
	}
	var body []string
	var bodyIDs [][2]string
	for i := range max(len(col[0]), len(col[1])) {
		line := ""
		var ids [2]string
		for k := range cols {
			s := ""
			if i < len(col[k]) {
				s = col[k][i].text
				ids[k] = col[k][i].id
			}
			if k > 0 {
				line += "   "
			}
			line += PadCell(s, colW)
		}
		body = append(body, line)
		bodyIDs = append(bodyIDs, ids)
	}
	rows := max(1, h-3)
	if v.telemetry != "" {
		// The footer line holds still while the keys scroll.
		rows = max(1, rows-1)
	}
	maxScroll := max(0, len(body)-rows)
	scroll = min(max(0, scroll), maxScroll)
	lo, hi := scroll, min(len(body), scroll+rows)
	body = body[lo:hi]
	bodyIDs = bodyIDs[lo:hi]
	// A clickable line gets a region over its column's cells. The box wraps
	// each body line as BoxVert+" "+content, so a column's cells start two
	// in from the box edge, each column colW wide after a three-cell gap.
	var hits []boardHit
	for j, ids := range bodyIDs {
		for k := range cols {
			if ids[k] == "" {
				continue
			}
			x0 := 2 + boxInset(w) + k*(colW+3)
			hits = append(hits, boardHit{row: 1 + j, x0: x0, x1: x0 + colW, kind: hitAction, id: ids[k]})
		}
	}
	hint := "Esc or ? closes"
	if maxScroll > 0 {
		hint += " · j/k scroll · " + count(maxScroll-scroll, "more line", "more lines")
	}
	var foot []string
	if v.telemetry != "" {
		foot = []string{v.fg("dim", v.telemetry)}
	}
	out := v.box(" KEYS ", body, foot, hint, w, h)
	return out, maxScroll, hits
}

// handleBoardHelpKey is the help overlay's keys while it is open: j, k,
// the arrows and the page keys scroll it, and any other key closes it
// without doing anything else.
func (w *Workspace) handleBoardHelpKey(event KeyEvent) bool {
	if !w.boardHelp.Load() {
		return false
	}
	if !w.boardVisible() {
		w.boardHelp.Store(false)
		return false
	}
	ui := &w.boardUI
	switch {
	case event.Type == KeyDown || event.Type == KeyRune && event.Rune == 'j':
		ui.helpScroll = min(ui.helpMax, ui.helpScroll+1)
	case event.Type == KeyUp || event.Type == KeyRune && event.Rune == 'k':
		ui.helpScroll = max(0, ui.helpScroll-1)
	case event.Type == KeyPgDn:
		ui.helpScroll = min(ui.helpMax, ui.helpScroll+10)
	case event.Type == KeyPgUp:
		ui.helpScroll = max(0, ui.helpScroll-10)
	default:
		w.boardHelp.Store(false)
	}
	return true
}

// openBoardHelp opens the help overlay over the Board, at its top.
func (w *Workspace) openBoardHelp() {
	w.boardUI.helpScroll = 0
	w.boardHelp.Store(true)
}

// handleBlockedBoardKey is the Board's key path while the launch check left the
// project blocked: r (and a click on [r] Retry) re-runs the check, q quits, and
// every other key except help is inert, so no view opens behind the Blocked
// screen. It reports whether it consumed the key and whether the key asked the
// workspace to exit.
func (w *Workspace) handleBlockedBoardKey(event KeyEvent) (handled, exit bool) {
	if !w.launchBlocked() || !w.boardVisible() || w.palette.IsOpen() || w.diffViewer.IsOpen() || w.completionOpen {
		return false, false
	}
	switch {
	case event.Type == KeyRune && event.Rune == 'r':
		w.retryLaunchCheck()
		return true, false
	case event.Type == KeyRune && event.Rune == 'q':
		// A q read from the terminal asks first: a typed word never quits.
		w.requestQuitKey(context.Background(), event)
		return true, w.commandExitRequested()
	case event.Type == KeyRune && event.Rune == '?':
		w.openBoardHelp()
		return true, false
	}
	return true, false
}

// consoleStatusKey runs only at Home after the existing modal handlers.
// The terminal retains modified arrows as raw CSI sequences.
func consoleStatusKey(event KeyEvent) string {
	switch event.Type {
	case KeyRune:
		return string(event.Rune)
	case KeyEsc:
		return "esc"
	case KeyUp:
		return "up"
	case KeyDown:
		return "down"
	case KeyUnknown:
		switch string(event.Raw) {
		case "\x1b[1;2A":
			return "shift+up"
		case "\x1b[1;2B":
			return "shift+down"
		}
	}
	return ""
}

// Check both at paint and at dispatch. A modal can open between frames.
func (w *Workspace) consoleAttentionFree() bool {
	return !w.composing() && w.consoleInputFree()
}

func (w *Workspace) consoleInputFree() bool {
	return !w.palette.IsOpen() && !w.boardHelp.Load() && w.consoleBehindMenu()
}

func (w *Workspace) consoleBehindMenu() bool {
	return !w.nativeChatFocused() && w.consoleShownFree()
}

// consoleShownFree is consoleBehindMenu whichever editor has the keys: what
// the Console shows does not depend on where the owner types.
func (w *Workspace) consoleShownFree() bool {
	return w.onBoardHome() && !w.boardUI.paletteKey && !w.completionOpen &&
		!w.diffViewer.IsOpen() &&
		!w.pickerOpen() && !w.marshalPickerOpen() &&
		!w.launchBlocked() && !w.openingAnimating() && w.boardAnswerText() == "" &&
		!w.boardUI.stopArmed && !w.boardConfirmArmed() && !w.inboxView.Inspecting() && w.firstUseArmed() == ""
}

// Offer only the last painted card a key. A question can arrive or first
// use can end between paint and dispatch, including during the typing delay.
func (w *Workspace) consoleFirstUseInput(event KeyEvent) bool {
	if event.Type != KeyRune || event.Rune != 'c' && (event.Rune < '1' || event.Rune > '9') || event.Burst || event.Paste != "" {
		return false
	}
	c := w.consoleMount
	if c == nil || c != w.homeConsoleStatus() || !c.firstView.Focused || !c.keys || !c.focus.keys ||
		c.editor.Open || c.panels != nil && c.panels.Open() || !w.consoleAttentionFree() {
		return false
	}
	targets, show := w.firstUseSlot(w.boardV2())
	if !show {
		c.closeFirstUse()
		return false
	}
	// A host check can publish a new command before the next paint.
	if event.Rune != '1' && !slices.Equal(targets, c.firstTargets) {
		return false
	}
	return c.firstUse.Key(c.firstView, event)
}

func (w *Workspace) focusedConsoleAttention(event KeyEvent) *consoleAttention {
	c := w.consoleMount
	if c == nil || !c.focused || !c.keys || c.editor.Open || event.settled || w.typing.settle != nil ||
		c != w.homeConsoleStatus() || !w.consoleAttentionFree() {
		return nil
	}
	return &c.attention
}

func (a *consoleAttention) handleFocused(event KeyEvent) bool {
	target := a.dock.Target()
	// Stop, status editing, Tab, chords and function keys stay with
	// the shell. A reserved key cancels any pending card answer.
	reserved := event.Type == KeyCtrlX || event.Type == KeyTab || isRune(event, 'X') || isRune(event, 'S') ||
		event.Type != KeyRune && attentionKeys[event.Type] == ""
	if !a.arm.armed && (reserved || event.Type == KeyRune && !strings.ContainsRune("yn123456789d[]jk", event.Rune) && !a.dock.Offers(string(event.Rune))) {
		return false
	}
	took := a.handle(event, true, reserved)
	if !took || event.Type == KeyEsc || target != a.dock.Target() {
		a.arm = keyArm{}
	}
	return took
}

// Supply Console rows to the existing help layout and retain the Board's
// clickable key lines. Console instructions themselves carry no action ID.
func (w *Workspace) consoleHelp(th *Theme, cols, rows int, outside bool, c *consoleStatus) ([]string, []boardHit) {
	l := layout.Compute(cols, rows, w.boardLayoutMode())
	if outside {
		l = layout.Compute(cols, rows+1, w.boardLayoutMode()).WithoutVitals()
	}
	r := l.Overlay(0)
	v := boardVisual{theme: th, telemetry: w.telemetryLine(), viewNoRun: w.currentRunID() == "",
		mcpFailed: w.mcpFailure() != "", chooseWorkMode: !w.boardWorkModeChosen()}
	lines, most, hits := v.helpOverlay(r.W, r.H, w.boardUI.helpScroll, c.panelItems(false, "")...)
	w.boardUI.helpMax, w.boardUI.helpScroll = most, min(most, w.boardUI.helpScroll)
	for i := range hits {
		hits[i].row += r.Y
		hits[i].x0 += r.X
		hits[i].x1 += r.X
	}
	return lines, hits
}
