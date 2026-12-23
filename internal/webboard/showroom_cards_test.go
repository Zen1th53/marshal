package webboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// The showroom's cards: everything Manual can ask, each with all its answers.
// The words are the ones the terminal's cards carry; names and numbers in
// them are invented.

// choices are typed answers, four words each: the id, its value, the key and
// the label.
func choices(words ...string) []vm.Choice {
	out := []vm.Choice{}
	for i := 0; i+3 < len(words); i += 4 {
		out = append(out, vm.Choice{ID: words[i], Value: words[i+1], Key: words[i+2], Label: words[i+3]})
	}
	return out
}

func yesNo(yes, no string) []vm.Choice {
	return choices("from-you.decide", "allow", "⏎/y", yes, "from-you.decide", "deny", "n", no)
}

func cardLines(pairs ...string) []vm.CardLine {
	out := []vm.CardLine{}
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, vm.CardLine{Label: pairs[i], Text: pairs[i+1]})
	}
	return out
}

func showOwnTeam(op, engine, label string) SettingCapability {
	c := showOwn(op, "team", "")
	c.Target.ID, c.RunID = engine, ""
	if label != "" {
		c.Values = []string{label}
	}
	return c
}

func showCards(t *testing.T) []*showScene {
	var all []*showScene
	stage := func(id, title string, do func(g *showStage)) {
		g := showManual(t)
		g.prompt("Go on with the due dates.")
		g.now += 1200 * time.Millisecond
		g.said("I go on. When something is yours to decide, it stands here.")
		g.now += 300 * time.Millisecond
		g.done(64, 33_000)
		g.scene = &showScene{} // Evidence that a card brings is kept by its scene.
		g.now += 12 * time.Second
		do(g)
		kept := g.scene
		g.begin("Cards", id, title)
		g.scene.Details, g.scene.Diffs = kept.Details, kept.Diffs
		all = append(all, g.scenes...)
	}
	// The status line says the same about the limit as the card.
	left := map[string]int{"quota": 0, "limit-low": 8, "worker-limit": 0}
	ask := func(id, title string, d vm.Decision) {
		stage("card-"+id, title, func(g *showStage) {
			if n, ok := left[id]; ok {
				g.board.Marshal.Limit5hPct = n
			}
			if d.Revision == "" {
				d.Revision = "synthetic-" + id
			}
			for _, c := range d.Choices {
				d.Actions = append(d.Actions, vm.Key{Key: c.Key, Label: c.Label})
			}
			g.card(&d, d.Title)
		})
	}

	// ---- permissions
	ask("command", "A command", vm.Decision{Kind: "inbox", Title: "Allow command npm install --save-dev vitest?",
		Summary: "It adds a test runner. It downloads packages and changes package.json.", ChangedNote: "Task T02", Choices: yesNo("Allow", "Deny")})
	ask("network", "Network access", vm.Decision{Kind: "inbox", Title: "Allow network registry.npmjs.org?",
		Summary: "To install the packages of T02.", ChangedNote: "Network access for this worker run only. · Task T02", Choices: yesNo("Allow", "Deny")})
	ask("credential", "Use of a sign-in", vm.Decision{Kind: "inbox", Title: "Allow use of your GitHub sign-in?",
		Summary: "This project, until revoked. · To open a pull request for due-dates.", Choices: yesNo("Allow", "Deny")})
	ask("credential-read", "Reading a secret file", vm.Decision{Kind: "inbox", Title: "Allow credential read?",
		Summary: ".env.test", ChangedNote: "Timeout denies this read.", Choices: yesNo("Allow once", "Deny")})
	ask("continue", "Continue the run", vm.Decision{Kind: "inbox", Title: "Continue the run?",
		Summary: "Due dates · T03 is ready and nothing else holds it.", Choices: yesNo("Continue the run", "Not now")})
	ask("gate", "A gate with four answers", vm.Decision{Kind: "inbox", Title: "Allow project contract change tasks/v1?",
		Summary: "A task now carries a due date in the saved file.", ChangedNote: "Task T01",
		Choices: choices("inbox.decide", "allow", "a", "allow", "inbox.decide", "deny", "d", "deny",
			"inbox.inspect", "", "⏎", "inspect the request", "inbox.return", "", "r", "return with a reason")})
	ask("setting", "A setting should be raised", vm.Decision{Kind: "inbox", Title: "Four workers are ready and only two may run.",
		Summary: "Workers at the same time: 2 → 4, for this project.",
		Choices: choices("setting-raise.decide", "allow", "⏎/y", "Allow", "setting-raise.decide", "keep", "n", "Keep")})
	ask("task", "Approve a task", vm.Decision{Kind: "task-approval", Title: "Approve task · T03 A date field in the add-task form",
		Summary: "Write web/index.html", Choices: yesNo("Approve", "Decline")})
	stage("card-worker-asks", "A worker asks for approval", func(g *showStage) {
		g.tasks("building", "", 1)
		g.board.Approvals = []vm.Approval{{ID: "synthetic-approval", TaskID: "T02", Awaiting: "owner", Status: "requested",
			CreatedAt: g.at(), ExpiresAt: g.at().Add(40 * time.Minute), Reason: "The migration has to run once against the test data.", Command: "go run ./cmd/migrate --data testdata/tasks.json"}}
		g.board.Top.State, g.board.Top.StateTone = "YOUR TURN", vm.ToneWarn
		c := showOwn("task/approve-task", "task", "T02")
		c.ApprovalID = "synthetic-approval"
		no := showOwn("task/deny-task", "task", "T02")
		no.ApprovalID = "synthetic-approval"
		g.caps = append(g.caps, c, no)
	})

	// ---- questions
	ask("ask", "A question with four answers", vm.Decision{Kind: "ask", Title: "Marshal asks · Where should the due date be shown?",
		Summary: "your answer goes to the Marshal chat as your own message", Lines: []vm.CardLine{{Text: "Where should the due date be shown?"}},
		Choices: choices("card.choose", "ask:0", "1", "Beside the title, in a quiet colour", "card.choose", "ask:1", "2", "Under the title, with the weekday",
			"card.choose", "ask:2", "3", "Only when the task is late or due today", "card.choose", "ask:3", "4", "Nowhere yet: save it first, and decide when the list has real dates in it")})
	ask("requirements", "Requirements", vm.Decision{Kind: "requirements", Title: "Confirm requirements · 6 of 6", Summary: "the Marshal filled these from the code and memory",
		Lines: []vm.CardLine{
			{Key: "goal", Label: "Goal", Text: "Tasks have a due date, and late ones stand out.", Note: "· your words"},
			{Key: "scope", Label: "Scope", Text: "tasks/, web/index.html", Note: "· the code"},
			{Key: "dont", Label: "Don't touch", Text: "transfer/, the saved files of others", Note: "· memory"},
			{Key: "output", Label: "Output", Text: "A date field, a rule for late tasks, their tests", Note: "· your words"},
			{Key: "checks", Label: "Checks", Text: "go test ./...", Note: "· the code"},
			{Key: "done", Label: "Done when", Text: "A task due yesterday is first in the list.", Note: "· the Marshal"}},
		Choices: choices("requirements.confirm", "", "⏎", "confirm all", "requirements.edit", "", "s", "type a correction")})
	stage("card-plan", "A plan", func(g *showStage) {
		g.card(&vm.Decision{Kind: "plan", Title: "Approve plan", Summary: "3 tasks, one after the other", Revision: "synthetic-plan",
			ChangedNote: "Approving binds this exact plan revision; if the plan changes first, nothing is approved.",
			Actions:     fromKeys("⏎/y", "Approve the plan", "n", "Not now"), Choices: yesNo("Approve the plan", "Not now"),
			Plan: &vm.PlanPreview{ID: "due-dates", Version: 1, Digest: "synthetic-digest", Tasks: []vm.PlanTask{
				{ID: "T01", Title: "Save a due date with a task", Files: []string{"tasks/task.go"}, Criteria: []string{"an old file still loads"}, Checks: []string{"go test ./tasks"}},
				{ID: "T02", Title: "Show late tasks first", DependsOn: []string{"T01"}, Files: []string{"tasks/due.go"}, Criteria: []string{"a task due today is not late"}, Checks: []string{"go test ./..."}},
				{ID: "T03", Title: "A date field in the add-task form", DependsOn: []string{"T02"}, Files: []string{"web/index.html"}, Checks: []string{"npm test"}}}}}, "Approve plan")
		g.board.CurrentRunID = showRun
		g.caps = append(g.caps, showOwn("run/plan.comment", "run", ""))
	})
	ask("architecture", "The architecture", vm.Decision{Kind: "architecture", Title: "Accept architecture · rev 2", Summary: "9 parts · 11 links · covers 34 of 34 files",
		ChangedNote: "2 parts changed by this goal (dashed)", Lines: cardLines("After Accept", "Accept records this map for the project. Nothing is built by it."),
		Choices: choices("architecture.open", "", "o", "open in browser")})

	// ---- the work
	stage("card-handin", "A task is built and reviewed", func(g *showStage) {
		g.tasks("review", "", 1)
		g.handIn()
		g.board.Inbox.Fallback = true
		g.scene.Details.Tasks[1].Verdict = "accept"
		g.scene.Details.Tasks[1].Reasons = []string{"Late tasks come first, and tasks of one day keep the order they had."}
	})
	for _, diff := range [][2]string{{"changed", "The changes were replaced meanwhile"}, {"unread", "The changes cannot be read"}} {
		stage("card-diff-"+diff[0], diff[1], func(g *showStage) {
			g.tasks("review", "", 1)
			g.handIn()
			g.board.Inbox.Fallback = true
		})
	}
	own := func(id, title, words, op string) {
		stage("card-"+id, title, func(g *showStage) {
			g.tasks("waiting", "", 2)
			g.board.NowLine.FromYou, g.board.NowLine.FromYouOK = words, false
			g.board.Top.State, g.board.Top.StateTone = "YOUR TURN", vm.ToneWarn
			g.board.Home.Source = vm.AttentionOwner
			g.board.Inbox = vm.Inbox{Fallback: true, Count: 1, Lines: []string{words}, Next: words}
			g.caps = append(g.caps, showOwn(op, "run", map[string]string{"manual/build": "T02"}[op]))
		})
	}
	own("build", "Build it again", "T02 was stopped: build it again when you want", "manual/build")
	own("check", "The final check", "every task is merged: run the final check · type /marshal check", "manual/check")
	own("close", "Deliver the run", "every task is merged: close the run to deliver it · type /marshal close", "manual/close")
	// The changes of a whole run are read by its own number.
	withResult := func(g *showStage) {
		g.board.CurrentRunID = "RUN-7"
		g.scene.Details, g.scene.Diffs = showWorkDetails(), map[string]string{"synthetic-diff": showDiff}
		g.scene.Details.Run, g.scene.Details.Scope = "RUN-7", "RUN-7"
	}
	deliver := func(id, title, revision string, answers []vm.Choice) {
		stage("card-"+id, title, func(g *showStage) {
			g.tasks("merged", "", 3)
			g.board.Tasks[2].State, g.board.Tasks[2].Note = "merged", ""
			g.card(&vm.Decision{Kind: "delivery", Title: "Deliver to due-dates", Summary: "3 tasks · 5 files changed · every check passed", Revision: revision,
				ChangedNote: "The final check passed on this exact result.  •  Current branch tip 9d05a7f", Choices: answers, Actions: fromKeys(answers[0].Key, answers[0].Label)}, "Deliver to due-dates")
			withResult(g)
			chat := showOwn("run/chat.send", "run", "")
			chat.RunID, chat.Target.ID = "RUN-7", "RUN-7"
			g.caps = append(g.caps, chat)
		})
	}
	deliver("delivery", "Deliver", "synthetic-delivery", choices("from-you.decide", "allow", "⏎/y", "Deliver", "from-you.decide", "defer", "n", "Not now"))
	deliver("delivery-aside", "Delivery set aside", "synthetic-delivery:deferred", choices("delivery.show", "", "⏎/y", "Show delivery actions"))
	ask("next", "What next?", vm.Decision{Kind: "next", Title: "What next?", Corner: "run done", Summary: "3 tasks merged · 2 returns · 41 min",
		Lines:   []vm.CardLine{{Text: "Nothing starts until you give the next goal."}},
		Choices: append(choices("card.choose", "next:n", "⏎", "new goal"), vm.Choice{ID: "next.details", Key: "d", Label: "view work", Local: true})})
	stage("card-finished", "The run is finished", func(g *showStage) {
		g.tasks("merged", "", 3)
		g.board.Tasks[2].State, g.board.Tasks[2].Note = "merged", ""
		g.card(&vm.Decision{Kind: "finished", Title: "Due dates are finished", Summary: "3 tasks merged into due-dates. The final check passed.", Revision: "synthetic-finished", Binding: showRun,
			Actions: fromKeys("2", "mark as seen"), Choices: choices("finished.seen", "", "2", "mark as seen")}, "Due dates are finished")
		withResult(g)
	})

	// ---- the run stands still
	pause := func(id, title string, p vm.Paused) {
		stage("card-"+id, title, func(g *showStage) {
			g.tasks("waiting", "paused", 1)
			if n, ok := left[id]; ok {
				g.board.Marshal.Limit5hPct = n
			}
			p.Binding, p.Revision = showRun+"/synthetic-"+id, "synthetic-"+id
			g.board.Paused = &p
			g.board.Top.State, g.board.Top.StateTone = "PAUSED", vm.ToneWarn
			g.board.NowLine.FromYou, g.board.NowLine.FromYouOK = p.Title, false
			g.board.Inbox = vm.Inbox{Fallback: true, Count: 1, Lines: []string{p.Title}, Next: p.Title}
			g.caps = append(g.caps, showOwn("run/stop", "run", ""))
			if id == "signin" {
				g.caps = append(g.caps, showOwnTeam("team/provider.verify", "codex", ""))
			}
			if id == "final" {
				chat := showOwn("run/chat.send", "run", "")
				chat.RunID, chat.Target.ID = "RUN-7", "RUN-7"
				g.board.CurrentRunID, g.caps = "RUN-7", append(g.caps, chat)
			}
		})
	}
	kept := []vm.PausedTask{{Title: "T02 Show late tasks first", Progress: "2 of 4 to-dos", Kept: "1 commit kept"}}
	pause("quota", "A limit is used up", vm.Paused{Kind: "quota", Title: "Paused · claude 5h limit", Resets: "resets 21:40 (in 3h05m)", Cause: "claude-1 hit the claude 5h limit. Its work is kept.", Tasks: kept,
		Will: "move T02 to codex in a fresh session, keeping its branch and commits.", Room: "codex has 71% of its 5 hours left",
		Actions: fromKeys("y", "move to codex", "w", "wait until 21:40", "d", "raw error", "x", "Stop")})
	pause("signin", "Not signed in", vm.Paused{Kind: "auth", Title: "Paused · codex not signed in", Cause: "codex is not signed in for workers. To sign in, run codex login (or set CODEX_HOME).", Tasks: kept,
		Will: "retry T02 in a fresh session, keeping its branch and commits, and resume the run.", Actions: fromKeys("y", "continue after signing in", "d", "raw error", "x", "Stop")})
	pause("safety", "A safety limit", vm.Paused{Kind: "safety", Title: "Paused · safety limit", Cause: "T02 used its three attempts.", Will: "allow one fresh attempt for T02.", Tasks: kept,
		Actions: fromKeys("y", "continue", "x", "Stop")})
	pause("interrupted", "A worker was interrupted", vm.Paused{Kind: "orphan", Title: "Paused · interrupted lane", Cause: "The worker of T02 ended while nobody watched it.", Tasks: kept,
		Will: "start T02 again in a fresh session, keeping its branch and commits, and resume the run.", Actions: fromKeys("y", "start T02 again", "d", "raw error", "x", "Stop")})
	pause("stalled", "The run stands still", vm.Paused{Kind: "stalled", Title: "Paused · run stalled", Cause: "Nothing moved for 20 minutes, and no worker is running.", Tasks: kept,
		Will: "look at the tasks again and start what is ready.", Actions: fromKeys("y", "continue", "d", "raw error", "x", "Stop")})
	pause("final", "The final check failed", vm.Paused{Kind: "final_check", Title: "Paused · final check needs attention", Cause: "go test ./... failed: tasks/due_test.go:31, a task due today is shown as late.",
		Will: "In chat, say “Fix the final check points” to add a Final check fix task. Press y to check the same result again.", Actions: fromKeys("y", "rerun the final check", "x", "Stop")})
	pause("final-na", "The final check could not judge everything", vm.Paused{Kind: "final_check", Title: "Paused · final check needs attention", Cause: "Two criteria were judged not applicable: printing, old browsers.",
		Will: "check the same result again.", Actions: fromKeys("y", "rerun the final check", "n", "accept the N/A assessments (delivery stays paused)", "x", "Stop")})

	// ---- limits
	ask("limit-low", "The Marshal's own limit is low", vm.Decision{Kind: "limit-low", Title: "Claude is at 92% of 5 hours",
		Summary: "The limit resets at 21:40. You can go on with it until nothing is left. The Marshal can continue on codex with the same conversation.",
		Choices: choices("limit-low.continue", "codex", "1", "continue on codex", "limit-low.wait", "", "2", "stay with Claude")})
	ask("worker-limit", "A worker's limit is used up", vm.Decision{Kind: "worker-limit", Title: "Claude has no limit left for T02",
		Summary: "The build of T02 stopped. Marshal moved nothing.", Lines: cardLines("Reset", "21:40"),
		ChangedNote: "Move: only the build of T02 goes to Codex. Wait: the build of T02 starts again on Claude after the reset. Stop: it does not start again by itself. Work done so far is kept.",
		Choices:     choices("worker-limit.move", "", "y", "Move to Codex", "worker-limit.wait", "", "w", "Wait for the reset at 21:40", "worker-limit.stop", "", "x", "Stop")})
	ask("codex-account", "Another Codex account", vm.Decision{Kind: "codex-account", Title: "Switch the Codex account?",
		Summary: "Codex has no limit left. It resets 21:40 (in 3h05m).", Lines: cardLines("Codex 2", "has room now · 5h 47% used"), Choices: yesNo("Switch to Codex 2", "Wait for reset")})

	// ---- the adapter of an engine
	ask("adapter-download", "Download an adapter?", vm.Decision{Kind: "adapter", Title: "Download the Claude Code adapter?",
		Summary:     "Claude Code is running on Marshal's own connection: the ACP adapter is not downloaded yet.",
		ChangedNote: "Marshal installs @agentclientprotocol/claude-agent-acp 0.119.2 into its own folder with your npm, without sudo. New Claude Code conversations then use it.",
		Choices:     choices("adapter.fetch", "claude", "1", "Download the adapter", "adapter.close", "claude", "2", "not now")})
	ask("adapter-working", "An adapter is being set up", vm.Decision{Kind: "adapter", Title: "Setting up Claude Code…", Summary: "Looking for the newest version."})
	ask("adapter-node", "The adapter needs Node.js", vm.Decision{Kind: "adapter", Title: "The Codex adapter needs Node.js",
		Summary: "Codex is running on Marshal's own connection: the adapter needs Node.js 22 or newer, and this machine has none.",
		Choices: choices("adapter.node", "https://marshal.blackhat.uz/docs/installation/#nodejs-for-the-acp-adapters", "1", "How to get Node.js", "adapter.close", "codex", "2", "close")})

	// ---- the project and this computer
	files := []vm.CardLine{{Text: "tasks/task.go"}, {Text: "web/index.html"}, {Text: "notes.txt"}}
	ask("guard", "Files changed outside", vm.Decision{Kind: "guard", Title: "Guard · project files changed outside a run", Summary: "workers should implement; the Marshal was told not to", Lines: files,
		Choices: choices("card.choose", "guard:u", "u", "undo", "card.choose", "guard:K", "K", "keep")})
	ask("guard-undo", "Undo them?", vm.Decision{Kind: "guard", Title: "Guard · project files changed outside a run", Summary: "workers should implement; the Marshal was told not to", Corner: "esc cancel",
		Lines:   append(append([]vm.CardLine{}, files...), vm.CardLine{Text: "undo: delete 1 new file, restore 2 to HEAD, nothing else?", Tone: vm.ToneWarn}),
		Choices: choices("card.choose", "guard:u", "⏎", "undo", "card.choose", "guard:n", "esc", "cancel")})
	old := func(id, title, revision, list string, lines []vm.CardLine) {
		ask(id, title, vm.Decision{Kind: "old-workers", Title: "Remove old worker records?", Summary: "Records and saved output of 14 workers from finished work take 1.2 GB.", Revision: revision,
			ChangedNote: "Removing cannot be undone. Your code, tasks, results and history stay. Marshal removes nothing unless you choose it.", Lines: lines,
			Choices: choices("old-workers.remove", "", "y", "Remove them", "old-workers.keep", "", "n", "Keep", "old-workers.list", "", "l", list)})
	}
	old("old-workers", "Old worker records", "synthetic-old", "Show the list", nil)
	old("old-workers-list", "Old worker records, listed", "synthetic-old:list", "Hide the list",
		cardLines("2026-12-19 16:20", "6 workers · 640 MB · Sharing by link", "2026-12-14 10:05", "5 workers · 410 MB · Import from a file", "2026-12-02 18:44", "3 workers · 150 MB · The first list"))
	ask("crash", "Crash reports", vm.Decision{Kind: "crash", Title: "Send crash reports?", Summary: "Crash c-20261223-1 was recorded on this machine.",
		ChangedNote: "Nothing is sent until you answer. Your answer is kept; change it in /marshal settings.", Choices: yesNo("Always send", "Never send")})
	ask("homes", "Provider folders changed", vm.Decision{Kind: "provider-homes", Title: "Restart the control centre for the new provider homes?", Summary: "Restarting stops work this control centre is running.",
		Lines: cardLines("CODEX_HOME", "Current ~/.codex → New ~/.codex-2"), Choices: yesNo("Restart control centre", "Keep current homes")})
	ask("memories", "Imported memories", vm.Decision{Kind: "imported-memories", Title: "1 imported memory to review",
		Summary: "It comes from an earlier chat. It becomes project memory only when it is reviewed.", ChangedNote: "Nothing is kept or removed by opening the list.", Choices: yesNo("Review", "Not now")})

	// ---- who the Marshal is, asked by the same card as the terminal's
	engine := func(id, title, words string, offers ...string) {
		stage("card-"+id, title, func(g *showStage) {
			g.board.NowLine.ChatPrompt, g.board.NowLine.ChatAsked = words, true
			g.board.Top.State, g.board.Top.StateTone = "YOUR TURN", vm.ToneWarn
			g.board.Home.Source = vm.AttentionChat
			for i := 0; i+1 < len(offers); i += 2 {
				g.caps = append(g.caps, showOwnTeam("team/provider.choose", offers[i], offers[i+1]))
			}
		})
	}
	engine("engine", "Which engine is the Marshal?", "Choose which engine is your Marshal: `/marshal model claude|codex`.",
		"claude", "Claude Code · ready", "codex", "Codex · ready", "agy", "Antigravity · not signed in")
	engine("engine-none", "No engine can be the Marshal yet", "No engine is your Marshal yet. Marshal takes one when it is the only one ready; `/marshal model <name>` chooses one yourself.")

	// ---- an answer that is on its way holds no card
	stage("card-saved", "Your answer is saved", func(g *showStage) {
		g.answered()
		g.board.Decision = &vm.Decision{Kind: "ask", Title: "Marshal asks · Where should the due date be shown?", AnswerPending: true, Revision: "synthetic-saved"}
	})

	// ---- several at once
	stage("card-many", "Three things wait", func(g *showStage) {
		g.card(&vm.Decision{Kind: "inbox", Title: "Allow command npm test?", Summary: "It runs the project's own tests.", ChangedNote: "Task T03", Revision: "synthetic-many",
			Actions: fromKeys("⏎/y", "Allow", "n", "Deny"), Choices: yesNo("Allow", "Deny")}, "Allow command npm test?")
		g.board.Inbox = vm.Inbox{Count: 3, Next: "Allow command npm test?", Open: []string{"", "synthetic-network", ""},
			Lines: []string{"Allow command npm test?", "Allow network registry.npmjs.org?", "T01 waits for your merge"}}
		g.tasks("building", "", 1)
		g.caps = append(g.caps, showOwn("manual/merge", "run", "T01"))
	})

	// What every answer leads to where no scene of its own follows it.
	stage("card-done", "Nothing waits any more", func(g *showStage) { g.answered() })
	return all
}

func TestShowroomCards(t *testing.T) {
	out := os.Getenv("MARSHAL_SHOWROOM_OUT")
	if out == "" {
		t.Skip("MARSHAL_SHOWROOM_OUT names the folder to write to")
	}
	// What the server answers when the page of a diff is out of date or its
	// source cannot be read.
	reads := map[string]showRead{
		"card-diff-changed": {Code: 409, Body: json.RawMessage(`{"status":"refused","text":"The reviewed result changed since this page was shown; look again."}`)},
		"card-diff-unread":  {Code: 503, Body: json.RawMessage(`{"status":"refused","text":"The diff could not be read."}`)},
	}
	for _, scene := range showCards(t) {
		var kept any = scene
		if read, ok := reads[scene.ID]; ok {
			kept = &showPlaceScene{showScene: scene, Reads: map[string]showRead{"/api/details/page": read}}
		}
		data, err := json.Marshal(kept)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, "synthetic_"+scene.ID+".json"), append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
