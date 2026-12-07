package webboard

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// The fixtures are the Board v2 golden fixtures (internal/tui/board/v2),
// so the page can be compared with the terminal screens.

func at(h, m int) time.Time { return time.Date(2026, 11, 20, h, m, 0, 0, time.UTC) }

func kv(pairs ...string) []vm.Key {
	var out []vm.Key
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, vm.Key{Key: pairs[i], Label: pairs[i+1]})
	}
	return out
}

func marshalClaude(effort string) vm.Marshal {
	return vm.Marshal{Provider: "claude", Model: "opus-5.5", Effort: effort, InUse: true, Doing: "watching reviews · next: final",
		ContextPct: 41, ContextUsed: 82000, ContextWindow: 200000, Limit5hPct: 58, WeeklyPct: 71, ChatBound: true, InputClear: true, InputKnown: true}
}

func fixtureRunning() vm.Board {
	const sec, mn = time.Second, time.Minute
	lane := func(name, model, task, step string, el, sig time.Duration, rev, stale, sel bool) vm.Lane {
		return vm.Lane{Name: name, Model: model, Task: task, Step: step, Elapsed: el, LastSignal: sig, Reviewing: rev, Stale: stale, Selected: sel}
	}
	return vm.Board{
		Screen:  vm.ScreenRunning,
		Now:     at(19, 31),
		Top:     vm.TopBar{Version: buildversion.Version, Project: demoProject, Run: "Shared lists", State: "RUNNING", StateTone: vm.ToneInfo, Workers: 7, Clock: at(19, 31)},
		NowLine: vm.NowLine{Marshal: "claude Opus · watching reviews", Work: "7 active · 3 waiting", FromYou: vm.ChatAskedLine, ChatAsked: true},
		Marshal: marshalClaude("high"),
		Plan: vm.Plan{Title: "12 tasks · 18 requirements", Accepted: "accepted rev 1 · 18:52",
			Stages: []vm.Stage{{Name: "goal", State: "done"}, {Name: "reqs", State: "done"}, {Name: "design", State: "done"}, {Name: "arch", State: "done"},
				{Name: "tasks", State: "done"}, {Name: "build", State: "current", Note: "2/12"}, {Name: "review", State: "todo"}, {Name: "merge", State: "todo"}},
			Done: 2, Active: 7, Waiting: 3, Total: 12, ETA: 45 * mn, Throughput: []int{0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 1, 0}, MergedPerHr: 2, Tokens: 1_900_000},
		Lanes: vm.Lanes{Limits: "limit claude 4 · agy 4 · total 12", Items: []vm.Lane{
			lane("claude-1", "sonnet-5.5", "T03 link to a shared list", "tests", 14*mn, 8*sec, false, false, true),
			lane("claude-2", "sonnet-5.5", "T05 fix the add-task form on mobile", "editing", 11*mn, 4*sec, false, false, false),
			lane("claude-3", "sonnet-5.5", "T07 restore focus after closing a task", "editing", 6*mn, 12*sec, false, false, false),
			lane("claude-4", "sonnet-5.5", "review T02 (by agy-1)", "reviewing", 2*mn, 3*sec, true, false, false),
			lane("agy-1", "gemini-3.8", "T04 test list import and export", "tests", 9*mn, 6*sec, false, false, false),
			lane("agy-2", "gemini-3.8", "T06 page task history", "editing", 8*mn, 9*sec, false, false, false),
			lane("agy-4", "gemini-3.8", "T09 show completed tasks clearly", "editing", 7*mn, 100*sec, false, true, false),
		}},
		Tasks: []vm.Task{
			{ID: "T01", Title: "reject blank task titles", Files: "tasks/task.go", Writer: "claude", Reviewer: "agy", State: "merged"},
			{ID: "T02", Title: "check permissions on list edits", Files: "sharing/access.go", Writer: "agy", Reviewer: "claude", State: "review"},
			{ID: "T03", Title: "link to a shared list", Files: "web/index.html", Writer: "claude", Reviewer: "agy", State: "building"},
			{ID: "T05", Title: "fix the add-task form on mobile", Files: "web/index.html", Writer: "claude", Reviewer: "agy", State: "building"},
			{ID: "T12", Title: "run shared-list regression tests", Files: "docs/testing.md", Writer: "claude", Reviewer: "agy", State: "waiting", Note: "waits T03"},
			{ID: "T04", Title: "test list import and export", Files: "transfer/csv_test.go", Writer: "agy", Reviewer: "claude", State: "building", Note: "rework 1"},
			{ID: "T06", Title: "page task history", Files: "history/query.go", Writer: "agy", Reviewer: "claude", State: "building"},
			{ID: "T07", Title: "restore focus after closing a task", Files: "web/tasks.js", Writer: "claude", Reviewer: "agy", State: "building"},
			{ID: "T08", Title: "add an empty-list message", Files: "web/index.html", Writer: "claude", Reviewer: "agy", State: "merged"},
			{ID: "T09", Title: "show completed tasks clearly", Files: "web/tasks.css", Writer: "agy", Reviewer: "claude", State: "building"},
			{ID: "T10", Title: "clarify the add-task form labels", Files: "web/index.html", Writer: "", State: "waiting", Note: "waits T05"},
			{ID: "T11", Title: "clarify import errors", Files: "transfer/csv.go", Writer: "", State: "waiting", Note: "queued"},
		},
		Workers: []vm.Worker{
			{Provider: "claude", Glyph: "✳", LeftPct: 58, Tag: "4 lanes", TagTone: vm.ToneOK, Detail: "sonnet", SignedIn: true, Installed: true},
			{Provider: "agy", Glyph: "◆", LeftPct: 71, Tag: "3 lanes", TagTone: vm.ToneOK, Detail: "gemini-3.8", SignedIn: true, Installed: true},
			{Provider: "codex", Glyph: "⬡", LeftPct: 11, Tag: "spare", TagTone: vm.ToneWarn, Detail: "wk 11%", SignedIn: true, Installed: true,
				Reason: "weekly limit low: kept as the fallback only"},
		},
		Limits: []vm.ProviderLimits{
			{Provider: "claude", Model: "sonnet", State: vm.LimitUsable, Rows: []vm.LimitRow{
				{Family: "", Window: "5h", PercentLeft: 58, ResetsAt: at(21, 0), ObservedAt: at(19, 29), Source: "claude /usage", Drives: true},
				{Family: "", Window: "weekly", PercentLeft: 71, ResetsAt: time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC), ObservedAt: at(19, 29), Source: "claude /usage"},
				{Family: "opus", Window: "weekly", PercentLeft: 83, ResetsAt: time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC), ObservedAt: at(19, 29), Source: "claude /usage"},
			}},
			{Provider: "agy", Model: "gemini-3.8", State: vm.LimitUsable, Rows: []vm.LimitRow{
				{Family: "Gemini 3.8", Window: "5h", PercentLeft: 71, ResetsAt: at(22, 10), ObservedAt: at(19, 24), Source: "agy /usage", Drives: true},
				{Family: "Gemini 3.8", Window: "weekly", PercentLeft: -1, ObservedAt: at(19, 24), Source: "not reported by the CLI"},
			}},
			{Provider: "codex", Model: "gpt-5.5", State: vm.LimitUsable, Reason: "weekly limit 11%: used only when claude and agy are out", Rows: []vm.LimitRow{
				{Family: "", Window: "5h", PercentLeft: 90, ResetsAt: at(20, 40), ObservedAt: at(19, 10), Source: "codex session log"},
				{Family: "", Window: "weekly", PercentLeft: 11, ResetsAt: time.Date(2026, 11, 21, 6, 0, 0, 0, time.UTC), ObservedAt: at(19, 10), Source: "codex session log", Drives: true},
			}},
		},
		Inbox: vm.Inbox{Next: "final review before merge.", Refs: []string{"secret-ref"}},
		Activity: []vm.Event{
			{At: at(19, 30), Kind: "merge", Text: "T08 merged after agy review", Tone: vm.ToneOK},
			{At: at(19, 28), Kind: "review", Text: "T02 review on claude-4", Tone: vm.ToneVio},
			{At: at(19, 22), Kind: "signal", Text: "agy-4 slow heartbeat", Tone: vm.ToneWarn, Count: 3, Last: at(19, 29)},
			{At: at(18, 52), Kind: "plan", Text: "12 tasks · 7 workers", Tone: vm.ToneInfo},
			{At: at(18, 44), Kind: "arch", Text: "rev 1 accepted in browser", Tone: vm.ToneOK},
			{At: at(18, 41), Kind: "memory", Text: "old chat memory skipped", Tone: vm.ToneMuted, Count: 6},
			{At: at(18, 40), Kind: "note", Text: "Marshal decision requested: decision-8a8d3f0c91b2e4d7a6c5 project-contract tasklist", Tone: vm.ToneInfo},
			{At: at(18, 39), Kind: "note", Text: "Marshal decision requested: decision-1f2e3d4c5b6a79880011 memory MEM-IMPORT-3111ee9093dfae48", Tone: vm.ToneInfo, Count: 2},
		},
		Steps: vm.Steps{Items: []vm.Step{
			{At: at(19, 29), Kind: "check", Text: "T04 review verdict: changes requested"},
			{At: at(19, 25), Kind: "assign", Text: "T07 to claude-3"},
		}, Quiet: 42 * sec, Model: "claude Opus 5.5"},
		Requests: []vm.Request{
			{Sent: at(18, 44), What: "apply architecture", Answer: "allow", Latency: 3 * sec, Tone: vm.ToneOK},
			{Sent: at(18, 42), What: "parallel limit 8", Answer: "allow", Latency: 5 * sec, Tone: vm.ToneOK},
		},
		Chat: vm.Chat{Bound: true, InputClear: true, InputKnown: true},
		// The probe's readiness stays on the Board during a run.
		Ready: vm.Readiness{Ready: 1, Total: 1, TelemetryOn: true, Checked: at(18, 30),
			Checks:   []vm.Check{{Mark: "ok", Label: "Marshal", Text: "claude · Opus 5.5 · signed in", Tag: "in use"}},
			Defaults: [][2]string{{"workers", "claude 4 · agy 4"}, {"fallback", "codex"}, {"review", "other provider"}, {"approval", "you: architecture · tasks: Marshal, then you"}}},
		System: vm.System{CPUPct: 64, MemPct: 71, DiskPct: 58, TempC: 83, ThermalGuard: true, ThermalCap: 6,
			Notice: "host: thermal guard · asked owner: lane cap 12 → 6 (inbox)", UpdateAvailable: "v0.3.9"},
		MarshalSays: vm.MarshalSays{At: at(19, 27), Text: "T02 came back to the reviewer after the worker checked permissions on shared lists.\n\n" +
			"The worker on T12 stopped before finishing the shared-list tests. Should I retry it from scratch?"},
	}
}

// hostUnknown is a System whose host figures are not known yet, as the
// collector leaves them before the host watcher's first sample.
var hostUnknown = vm.System{CPUPct: -1, MemPct: -1, DiskPct: -1, TempC: -1}

func fixtureReady() vm.Board {
	return vm.Board{
		Screen:  vm.ScreenReady,
		System:  hostUnknown,
		Top:     vm.TopBar{Version: buildversion.Version, Project: "tasklist", State: "READY", StateTone: vm.ToneOK, Clock: at(18, 22)},
		NowLine: vm.NowLine{Marshal: "claude Opus · ready", Work: "no run yet", FromYou: "sign in to agy, then share your goal"},
		Marshal: marshalClaude("high"),
		Ready: vm.Readiness{Ready: 5, Total: 7, Checked: at(18, 22), TelemetryAsk: true, TelemetryOn: true,
			Checks: []vm.Check{
				{Mark: "ok", Label: "Marshal", Text: "claude · Opus 5.5 · signed in", Tag: "in use"},
				{Mark: "ok", Label: "Workers", Text: "claude Sonnet 5.5 · up to 4 at once", Tag: "ready"},
				{Mark: "warn", Label: "Workers", Text: "agy is installed but not signed in", Tag: "action", Hint: "Open agy in a terminal and sign in"},
				{Mark: "warn", Label: "Fallback", Text: "codex signed in · weekly 11% · resets 21 Nov", Tag: "low"},
				{Mark: "ok", Label: "Platform", Text: "Linux amd64 · workers can run here", Tag: "ready"},
				{Mark: "ok", Label: "Repo", Text: "clean · main", Tag: "ready"},
				{Mark: "ok", Label: "Browser", Text: "no display: links are shown on the Board", Tag: "ready"},
			},
			Defaults: [][2]string{{"workers", "claude 4 · agy 4"}, {"fallback", "codex"}, {"review", "other provider"}, {"approval", "you: architecture, merge"}},
			Actions:  kv("g", "sign in to agy", "⏎", "say what to build", "v", "check again"),
		},
		Workers: []vm.Worker{
			{Provider: "claude", Glyph: "✳", LeftPct: 58, Tag: "in use", TagTone: vm.ToneOK, Detail: "sonnet", SignedIn: true, Installed: true},
			{Provider: "agy", Glyph: "◆", LeftPct: -1, Tag: "not signed in", TagTone: vm.ToneWarn, Installed: true, Reason: "not signed in: run agy once"},
			{Provider: "codex", Glyph: "⬡", LeftPct: 11, Tag: "spare", TagTone: vm.ToneWarn, Detail: "wk 11%", SignedIn: true, Installed: true},
		},
	}
}

func fixturePlanning() vm.Board {
	const sec = time.Second
	return vm.Board{
		Screen:  vm.ScreenPlanning,
		System:  hostUnknown,
		Top:     vm.TopBar{Version: buildversion.Version, Project: "tasklist", State: "PLANNING", StateTone: vm.ToneVio, Clock: at(18, 47)},
		NowLine: vm.NowLine{Marshal: "claude Opus · tasks · 6m", Work: "none yet", FromYou: "nothing · plan in ≈ 5m", FromYouOK: true},
		Marshal: marshalClaude("high"),
		Plan: vm.Plan{Stages: []vm.Stage{{Name: "goal", State: "done"}, {Name: "reqs", State: "done"}, {Name: "design", State: "done"},
			{Name: "arch", State: "done", Note: "rev 1"}, {Name: "tasks", State: "current", Note: "6m"}, {Name: "build"}, {Name: "review"}, {Name: "merge"}}},
		Steps: vm.Steps{Items: []vm.Step{
			{At: at(18, 47), Kind: "draft", Text: "12 tasks · shared-list work in 3 groups"},
			{At: at(18, 46), Kind: "assign", Text: "4 claude sonnet · 4 agy gemini-3.8 · review on other"},
			{At: at(18, 45), Kind: "check", Text: "use main as the starting point"},
			{At: at(18, 43), Kind: "read", Text: "requirements.md · design.md · shared-list test plan"},
			{At: at(18, 41), Kind: "read", Text: "architecture rev 1 · 10 parts"},
			{At: at(18, 41), Kind: "start", Text: "planning on claude Opus 5.5 (plan model)"},
		}},
		Requests: []vm.Request{
			{Sent: at(18, 44), What: "apply architecture", Answer: "allow", Latency: 3 * sec, Tone: vm.ToneOK},
			{Sent: at(18, 42), What: "parallel limit 8", Answer: "allow", Latency: 5 * sec, Tone: vm.ToneOK},
			{Sent: at(18, 41), What: "memory import", Answer: "decline", Latency: 4 * sec},
		},
		Chat: vm.Chat{Bound: true, Restarts: 1, ReboundAt: at(18, 41), Resent: 2, InputClear: true, InputKnown: true},
	}
}

func fixtureDecision() vm.Board {
	b := fixturePlanning()
	b.Screen = vm.ScreenDecision
	b.Top.State, b.Top.StateTone, b.Top.Inbox, b.Top.Clock = "YOUR TURN", vm.ToneWarn, 1, at(18, 42)
	b.NowLine = vm.NowLine{Marshal: "waiting on you", Work: "none yet", FromYou: "review architecture revision 1"}
	b.Decision = &vm.Decision{
		Kind:  "architecture",
		Title: "Accept architecture · rev 1", Summary: "10 parts · shared lists and task history", ChangedNote: "3 parts change for shared lists",
		Nodes: []vm.Node{{Name: "Web", Sub: "list and task screens"}, {Name: "API", Sub: "task requests"}, {Name: "Tasks", Sub: "task rules"}, {Name: "Sharing", Sub: "access to shared lists", Changed: true},
			{Name: "Lists", Sub: "list names and members"}, {Name: "Store", Sub: "saved tasks and lists"}, {Name: "History", Sub: "recent changes", Changed: true}, {Name: "Transfer", Sub: "CSV import and export", Changed: true}},
		Links: []vm.Link{{From: 0, To: 1}, {From: 1, To: 2}, {From: 2, To: 3, Changed: true}, {From: 4, To: 5, Both: true}},
		Lines: []vm.CardLine{{Key: "a", Label: "scope", Text: "shared lists and task history", Note: "R1", Ref: "secret-ref"}},
		Link:  "http://127.0.0.1:37667/?token=7964deadbeef462b", NoDisplay: true,
		SelfApproval: "The Marshal tried to accept this for you at 18:40. Refused: only you can accept.",
		Actions:      kv("a", "open in browser", "c", "copy link", "k", "comment"),
		Revision:     "architecture:tasklist:1",
		Choices:      []vm.Choice{{ID: "architecture.open", Key: "a", Label: "open the architecture map"}, {ID: "architecture.comment", Key: "k", Label: "comment", Local: true}},
		Refs:         []string{"secret-ref"},
	}
	return b
}

func fixturePaused() vm.Board {
	return vm.Board{
		Screen:  vm.ScreenPaused,
		System:  hostUnknown,
		Top:     vm.TopBar{Version: buildversion.Version, Project: "tasklist", Run: "Shared lists", State: "2 PAUSED", StateTone: vm.ToneBad, Inbox: 1, Clock: at(20, 5)},
		NowLine: vm.NowLine{Marshal: "waiting on your choice", Work: "6 running · 2 paused", FromYou: "move 2 tasks to claude"},
		Marshal: marshalClaude("high"),
		Plan:    vm.Plan{Done: 7, Active: 1, Total: 12},
		Workers: []vm.Worker{
			{Provider: "claude", Glyph: "✳", LeftPct: 52, Tag: "ready", TagTone: vm.ToneOK, Detail: "52%"},
			{Provider: "agy", Glyph: "◆", LeftPct: 0, Tag: "out", TagTone: vm.ToneBad, Detail: "21:10"},
			{Provider: "codex", Glyph: "⬡", LeftPct: 10, Tag: "low", TagTone: vm.ToneWarn, Detail: "10%"},
		},
		Limits: []vm.ProviderLimits{{Provider: "agy", Model: "gemini-3.8", State: vm.LimitOut, Reason: "Gemini 5-hour limit used up; no new work until 21:10",
			Rows: []vm.LimitRow{{Family: "Gemini 3.8", Window: "5h", PercentLeft: 0, ResetsAt: at(21, 10), ObservedAt: at(20, 4), Source: "agy /usage", Drives: true}}}},
		Paused: &vm.Paused{Kind: "quota", Title: "Paused · agy Gemini 5h limit", Resets: "resets 21:10",
			Cause: "agy-2 and agy-4 hit the agy Gemini 5-hour limit. Their work is kept.",
			Tasks: []vm.PausedTask{{Title: "T06 history paging", Progress: "edits done · tests not run", Kept: "branch + 3 commits"},
				{Title: "T09 dashed-change styles", Progress: "half edited", Kept: "branch + 1 commit"}},
			Will:    "move T06 and T09 to claude sonnet in fresh sessions, keep commits.\nreview for these two moves to codex.",
			Actions: kv("⏎", "move to claude", "w", "wait until 21:10", "d", "raw error", "x", "stop the run"),
			Room:    "claude has room for both (≈ 6% each).", Run: "6 lanes running · no other stops"},
	}
}

// fixtureFinished is the running Board once the run is done: eleven tasks
// merged, one cancelled, no lane left.
func fixtureFinished() vm.Board {
	b := fixtureRunning()
	b.Top.State, b.Top.StateTone, b.Top.Workers = "DONE", vm.ToneOK, 0
	b.NowLine = vm.NowLine{Marshal: "claude Opus · idle", Work: "11 merged · 1 cancelled", FromYou: "nothing", FromYouOK: true}
	b.Plan.Done, b.Plan.Active, b.Plan.Waiting, b.Plan.ETA = 11, 0, 0, 0
	for i := range b.Plan.Stages {
		b.Plan.Stages[i].State, b.Plan.Stages[i].Note = "done", ""
	}
	b.Lanes.Items = nil
	tasks := append([]vm.Task(nil), b.Tasks...)
	for i := range tasks {
		tasks[i].State, tasks[i].Note = "merged", ""
	}
	tasks[len(tasks)-1].State = "cancelled"
	b.Tasks = tasks
	b.MarshalSays = vm.MarshalSays{At: at(21, 2), Text: "All done: 11 tasks merged into the run branch; T11 was cancelled as no longer needed."}
	return b
}

// fixtureBareDecision is a decision card whose frame carries nothing it
// rests on (no summary, lines, parts or note): the page does not offer it.
func fixtureBareDecision() vm.Board {
	b := fixtureRunning()
	b.Screen = vm.ScreenDecision
	b.Top.State, b.Top.StateTone, b.Top.Inbox = "YOUR TURN", vm.ToneWarn, 1
	b.NowLine.FromYou, b.NowLine.FromYouOK = "approve the project contract", false
	b.Decision = &vm.Decision{Kind: "project-contract", Title: "Approve the project contract", Actions: kv("⏎", "allow", "x", "deny")}
	return b
}

func fixture(name string) (vm.Board, bool) {
	switch name {
	case "finished":
		return fixtureFinished(), true
	case "bare":
		return fixtureBareDecision(), true
	case "", "running":
		return fixtureRunning(), true
	case "ready":
		return fixtureReady(), true
	case "planning":
		return fixturePlanning(), true
	case "decision":
		return fixtureDecision(), true
	case "paused":
		return fixturePaused(), true
	}
	return vm.Board{}, false
}

// The demo compiles an in-memory tasklist source tree with the same extractor
// used by the live architecture workspace. The next tree has one new package.
func fixtureArchitecture() (projectcontext.Contract, projectcontext.Contract, architectureworkspace.Snapshot, error) {
	const module = "example.invalid/tasklist"
	parts := []struct {
		id, purpose, code string
	}{
		{"server", "Start the HTTP server and connect its routes.", `import ("%s/api"; "%s/web")
var _ = api.Routes
var _ = web.Pages`},
		{"api", "Read and update tasks over HTTP.", `import ("%s/tasks"; "%s/lists"; "%s/session")
var Routes = []string{tasks.Rules, lists.Members, session.Owner}`},
		{"web", "Render lists and task forms.", `const Pages = "lists and tasks"`},
		{"session", "Identify the owner of a request.", `const Owner = "owner"`},
		{"tasks", "Validate task titles and completion.", `import ("%s/store"; "%s/history")
var Rules = store.Tables + history.Changes`},
		{"lists", "Manage lists and their members.", `import ("%s/store"; "%s/sharing")
var Members = store.Tables + sharing.Access`},
		{"sharing", "Check access to shared lists.", `const Access = "member"`},
		{"history", "Keep a record of changes.", `import "%s/store"
var Changes = store.Tables`},
		{"transfer", "Import and export task lists as CSV.", `import ("%s/tasks"; "%s/lists")
var Columns = tasks.Rules + lists.Members`},
		{"store", "Save tasks, lists and history in SQLite.", `const Tables = "tasks, lists, history"`},
	}
	draft := projectcontext.Contract{
		FormatVersion: 1, ID: "tasklist", Revision: 1,
		Project: projectcontext.ProjectBinding{CanonicalID: "tasklist", StorageID: "tasklist"},
		Purpose: "Keep and share task lists.", Invariants: []string{"Only list members can change a shared list."},
	}
	files := map[string]string{"go.mod": "module " + module + "\n\ngo 1.26\n"}
	for _, part := range parts {
		path := "internal/" + part.id
		draft.Components = append(draft.Components, projectcontext.Component{ID: part.id, Responsibility: part.purpose, Paths: []string{path}})
		files[path+"/"+part.id+".go"] = "package " + part.id + "\n" + strings.ReplaceAll(part.code, "%s/", module+"/internal/") + "\n"
	}
	commit := "5fbd542"
	tree := func(commit string) archconform.Tree {
		return archconform.Tree{Commit: commit, Files: slices.Sorted(maps.Keys(files)), Read: func(paths []string) (map[string]string, error) {
			out := make(map[string]string, len(paths))
			for _, path := range paths {
				out[path] = files[path]
			}
			return out, nil
		}}
	}
	compiled, err := archconform.Compile(draft, tree(commit))
	if err != nil {
		return draft, draft, architectureworkspace.Snapshot{}, err
	}
	accepted := compiled.Contract
	view, err := architectureworkspace.Project(accepted, nil)
	if err != nil {
		return accepted, draft, view, err
	}
	files["internal/reminders/reminders.go"] = "package reminders\nconst DefaultHour = 9\n"
	head := "b4cd06a"
	generated, err := archconform.SyncRevision(accepted, tree(head), archconform.SyncOptions{})
	if err != nil {
		return accepted, draft, view, err
	}
	view.Baseline = &architectureworkspace.Baseline{Commit: commit}
	view.Drift = &architectureworkspace.Drift{
		State: architectureworkspace.DriftDrifted, Commit: head, HeadFindings: len(generated.Proposed),
		Reason:   "One source file sits outside the accepted architecture.",
		Grouping: &architectureworkspace.Grouping{Parts: len(view.Parts), LargestPart: "api", LargestShare: 10, CrossingShare: 100, DirectoryUses: len(view.Connections)},
		Revision: &architectureworkspace.RevisionOffer{Unowned: len(generated.Proposed)},
	}
	return accepted, generated.Contract, view, nil
}

func fixtureMemory(now time.Time) MemorySource {
	records := []MemoryRecord{
		{MemoryEntry: MemoryEntry{ID: "MEM-TASKLIST-4", Title: "Show completed tasks last", Category: "preference"}, Body: "Keep completed tasks below open tasks in shared lists so the next action is easy to find.", Provider: "claude", SourceReference: "Shared-list review"},
		{MemoryEntry: MemoryEntry{ID: "MEM-TASKLIST-3", Title: "Keep titles short", Category: "preference"}, Body: "Use short task titles. Put the extra context in the task notes."},
		{MemoryEntry: MemoryEntry{ID: "MEM-TASKLIST-2", Title: "Keep private lists private", Category: "requirement"}, Body: "Only list members can see or change tasks in a shared list."},
		{MemoryEntry: MemoryEntry{ID: "MEM-TASKLIST-1", Title: "Use SQLite for local storage", Category: "decision"}, Body: "Store tasks and lists in SQLite. Provide CSV export so owners can take a copy."},
	}
	counts := MemoryCounts{
		ProjectID: "tasklist", Version: buildversion.Version, SchemaVersion: 2, Healthy: true, Total: len(records),
		Confirmed: 3, AwaitingConfirmation: 1, ByLifecycle: map[string]int{"durable": len(records)},
		ByAuthority: map[string]int{"operator": 3, "agent": 1}, ByCategory: map[string]int{},
		Mandatory: MemoryMandatory{Records: 3, RecordCap: projectcontext.MaximumRequiredMemoryRefs, ByteCap: projectcontext.MaximumPacketBytes},
	}
	for i := range records {
		r := &records[i]
		r.Revision, r.Scope, r.Lifecycle = 1, "project", string(model.MemoryDurable)
		r.Kind, r.BodyBytes, r.Snippet = r.Category, len(r.Body), r.Body
		r.ContentDigest = fmt.Sprintf("%x", sha256.Sum256([]byte(r.Body)))
		r.UpdatedAt = now.Add(-time.Duration(11+i) * time.Minute)
		r.ObservedAt, r.CreatedAt = r.UpdatedAt, r.UpdatedAt
		r.SourceKind, r.Authority = "live_mcp", string(model.AuthorityAgent)
		if i > 0 {
			r.SourceKind, r.Authority, r.ConfirmedBy = "owner", string(model.AuthorityOperator), "owner"
			r.Mandatory, r.MandatoryClass = true, r.Category
			counts.Mandatory.Bytes += r.BodyBytes
		}
		counts.ByCategory[r.Category]++
	}
	counts.Mandatory.Percent = counts.Mandatory.Records * 100 / counts.Mandatory.RecordCap
	return MemorySource{
		List: func(_ context.Context, q MemoryQuery) (MemoryList, error) {
			out := MemoryList{Counts: counts}
			query := strings.ToLower(q.Query)
			after := q.After
			for _, r := range records {
				if q.View == "candidate" || q.View == "awaiting" && r.ConfirmedBy != "" || q.View == "confirmed" && r.ConfirmedBy == "" ||
					q.Category != "" && r.Category != q.Category || !strings.Contains(strings.ToLower(r.Title+" "+r.Body), query) {
					continue
				}
				if after != "" {
					if r.ID == after {
						after = ""
					}
					continue
				}
				if len(out.Entries) == q.Limit {
					out.Next = out.Entries[len(out.Entries)-1].ID
					break
				}
				out.Entries = append(out.Entries, r.MemoryEntry)
			}
			if after != "" {
				return MemoryList{}, model.ErrInvalid
			}
			return out, nil
		},
		Record: func(_ context.Context, id string) (MemoryRecord, error) {
			for _, r := range records {
				if r.ID == id {
					return r, nil
				}
			}
			return MemoryRecord{}, model.ErrNotFound
		},
	}
}

const fixtureTaskDiff = `diff --git a/tasks/task.go b/tasks/task.go
--- a/tasks/task.go
+++ b/tasks/task.go
@@ -14,2 +14,5 @@ func New(title string) (Task, error) {
+	if strings.TrimSpace(title) == "" {
+		return Task{}, errors.New("enter a task title")
+	}
     return Task{Title: title}, nil
 }
`

func fixtureDetails(b vm.Board) RunDetails {
	if b.Top.Run == "" {
		return RunDetails{}
	}
	details := RunDetails{Run: b.Top.Run, Scope: "shared-lists:1"}
	if b.Paused != nil {
		details.Paused = &PausedDetail{Kind: "quota", Reason: b.Paused.Cause, Resolutions: []string{"Move the two tasks to claude.", "Wait for the limit to reset."}}
	}
	for _, task := range b.Tasks {
		evidence := TaskEvidence{Task: task.ID, Title: task.Title, State: task.State}
		switch task.ID {
		case "T01":
			evidence.Verdict, evidence.Reviewer = string(marshal.VerdictAccept), "agy"
			evidence.Reasons = []string{"Blank titles are rejected before a task can be saved."}
			evidence.Checks = []string{"Task validation tests passed."}
			evidence.Changed = []string{"tasks/task.go", "tasks/task_test.go"}
			evidence.DiffSubject = "T01@5fbd542"
		case "T04":
			evidence.Verdict, evidence.Reviewer = string(marshal.VerdictReturn), "claude"
			evidence.Reasons = []string{"Cover empty lists and task names with commas in the CSV round-trip test.", "Check that exporting and importing preserves completed tasks."}
			evidence.Changed = []string{"transfer/csv_test.go"}
		default:
			continue
		}
		details.Tasks = append(details.Tasks, evidence)
	}
	return details
}
