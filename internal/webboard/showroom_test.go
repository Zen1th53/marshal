package webboard

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// The frames of the page's showroom (page/showroom/README.md). Every frame is
// one that the real server sent for a made-up project, so the showroom never
// draws what the page would not get. It writes only when it is asked to:
//
//	MARSHAL_SHOWROOM_OUT=page/showroom/states go test -run TestShowroomFrames ./internal/webboard
type showScene struct {
	ID    string    `json:"id"`
	Title string    `json:"title"`
	Group string    `json:"group"`
	Base  time.Time `json:"base"` // the moment of the first step
	// Steps are whole frames; after the first one, only what changed.
	Steps []showStep `json:"steps"`
	// Outputs is what a tool call printed, by the key of its row.
	Outputs map[string]string `json:"outputs,omitempty"`
	Details *DetailsReply     `json:"details,omitempty"`
	Diffs   map[string]string `json:"diffs,omitempty"`
	Workers map[string]string `json:"workers,omitempty"`
	// Earlier is what "Load earlier messages" brings.
	Earlier []json.RawMessage `json:"earlier,omitempty"`
}

type showStep struct {
	At    int64                      `json:"at"` // milliseconds after the first
	Name  string                     `json:"name,omitempty"`
	Frame map[string]json.RawMessage `json:"frame"`
}

type showStage struct {
	t       *testing.T
	server  *Server
	source  *boardSource
	board   vm.Board
	thread  ThreadSource
	began   time.Time
	now     time.Duration
	caps    []SettingCapability
	outputs map[string]string // by the line of the call
	scenes  []*showScene
	scene   *showScene
	last    map[string]json.RawMessage
	turn    string
	calls   int
	replies int
	started time.Duration
}

const showRun = "run-synthetic-0001"
const showResult = "5fbd5420c1a94e7b8d36f2a1907c4be8d1530a77"

func newShowStage(t *testing.T, b vm.Board, mode string) *showStage {
	// The pages are recorded as the product is: with Auto locked.
	t.Cleanup(marshal.SetAutoOpenForTests(false))
	b.Top.WorkMode = mode
	// Every scene agrees with the Limits view: each engine has room.
	for i := range b.Workers {
		b.Workers[i].LeftPct = map[string]int{"claude": 58, "codex": 34, "agy": 64}[b.Workers[i].Provider]
	}
	for i := range b.Limits {
		for j := range b.Limits[i].Rows {
			if row := &b.Limits[i].Rows[j]; row.PercentLeft < 34 {
				row.PercentLeft = 34
			}
		}
	}
	g := &showStage{t: t, board: b, began: time.Now().UTC().Truncate(time.Second), outputs: map[string]string{}}
	g.server, g.source, _ = startActing(t, b)
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := g.server.ConfigureSettings(SettingsConfig{Store: settingsStoreAt(t, filepath.Join(t.TempDir(), "settings.db")), Source: func() SettingsState {
		s := SettingsState{ProjectID: "project", Fence: "session", Capabilities: append([]SettingCapability{}, g.caps...)}
		s.EnableConsole(path, 0)
		return s
	}}); err != nil {
		t.Fatal(err)
	}
	g.server.ConfigureThread(func() (ThreadSource, bool) { return g.thread, g.thread.Session != "" })
	return g
}

func (g *showStage) at() time.Time { return g.began.Add(g.now) }

// begin starts a scene that goes on from what is on the stage now.
func (g *showStage) begin(group, id, title string) {
	g.now += time.Second
	g.scene = &showScene{ID: id, Title: title, Group: group, Base: g.at(), Outputs: map[string]string{}}
	g.scenes = append(g.scenes, g.scene)
	g.started, g.last = g.now, nil
	g.snap("")
}

func (g *showStage) snap(name string) {
	g.t.Helper()
	g.board.Now, g.board.Top.Clock = g.at(), g.at()
	g.source.set(g.board)
	g.thread.Version++
	// A long conversation is masked again only after a pause.
	g.server.thread.mu.Lock()
	g.server.thread.next = time.Time{}
	g.server.thread.mu.Unlock()
	g.server.invalidateFrame()
	r := get(g.t, g.server, "GET", "/api/board", "", g.server.token)
	defer r.Body.Close()
	var frame map[string]json.RawMessage
	if r.StatusCode != http.StatusOK || json.NewDecoder(r.Body).Decode(&frame) != nil {
		g.t.Fatalf("the Board answered %d", r.StatusCode)
	}
	var thread Thread
	_ = json.Unmarshal(frame["thread"], &thread)
	for _, turn := range thread.Turns {
		for _, b := range turn.Blocks {
			if text, ok := g.outputs[b.Detail]; ok && b.HasOutput {
				g.scene.Outputs[b.ID] = text
			}
		}
	}
	changed := map[string]json.RawMessage{}
	for k, v := range frame {
		if g.last == nil || string(g.last[k]) != string(v) {
			changed[k] = v
		}
	}
	for k := range g.last {
		if _, ok := frame[k]; !ok {
			changed[k] = json.RawMessage("null")
		}
	}
	g.last = maps.Clone(frame)
	g.scene.Steps = append(g.scene.Steps, showStep{At: (g.now - g.started).Milliseconds(), Name: name, Frame: changed})
}

// after lets time pass and takes the next frame.
func (g *showStage) after(ms int, do func()) {
	g.t.Helper()
	g.now += time.Duration(ms) * time.Millisecond
	do()
	g.snap("")
}

func (g *showStage) record(r vm.ThreadRecord) {
	r.SessionID, r.Seq = g.thread.Session, uint64(len(g.thread.Records)+1)
	if r.At.IsZero() {
		r.At = g.at()
	}
	g.thread.Records = append(g.thread.Records, r)
}

func (g *showStage) prompt(text string) {
	g.turn = fmt.Sprintf("synthetic-turn-%d", len(g.thread.Records))
	at := g.at()
	g.record(vm.ThreadRecord{Turn: chattransport.Turn{ID: g.turn, Text: text, Owner: true}, State: vm.ThreadRunning,
		RecordDetail: vm.RecordDetail{Engine: "claude", Model: "opus-5.6"}})
	g.thread.Facts.Turn = &control.TurnFacts{ID: control.Ref(g.turn), State: "running", StartedAt: &at}
	g.board.Marshal.Turn = &vm.TurnTime{StartedAt: at}
	g.board.Marshal.Doing = "answering"
}

func (g *showStage) event(e chattransport.Event, d vm.RecordDetail) {
	e.TurnID = g.turn
	g.record(vm.ThreadRecord{Event: e, RecordDetail: d})
}

func (g *showStage) tool(name, line string) string {
	g.calls++
	id := fmt.Sprintf("synthetic-call-%d", g.calls)
	g.event(chattransport.Event{Kind: chattransport.EventToolUse, ToolID: id, ToolName: name}, vm.RecordDetail{Detail: line})
	return id
}

func (g *showStage) toolDone(id, line, output string, failed bool) {
	g.outputs[line] = output
	g.event(chattransport.Event{Kind: chattransport.EventToolResult, ToolID: id, IsError: failed}, vm.RecordDetail{HasOutput: output != ""})
}

// words streams text the way an engine does: in small, uneven groups.
func (g *showStage) words(text string, every int) {
	g.replies++
	id := fmt.Sprintf("synthetic-message-%d", g.replies)
	var parts []string
	from, spaces := 0, 0
	for i, r := range text {
		if r != ' ' && r != '\n' {
			continue
		}
		if spaces++; spaces >= 2+(i%4) {
			parts, from, spaces = append(parts, text[from:i+1]), i+1, 0
		}
	}
	parts = append(parts, text[from:])
	for i, part := range parts {
		g.after(every+(i%3)*30, func() {
			g.event(chattransport.Event{Kind: chattransport.EventTextDelta, MessageID: id, Text: part}, vm.RecordDetail{})
		})
	}
	g.after(60, func() {
		g.event(chattransport.Event{Kind: chattransport.EventText, MessageID: id, Text: text}, vm.RecordDetail{})
	})
}

func (g *showStage) said(text string) {
	g.replies++
	g.event(chattransport.Event{Kind: chattransport.EventText, MessageID: fmt.Sprintf("synthetic-message-%d", g.replies), Text: text}, vm.RecordDetail{})
}

func (g *showStage) done(tokens, context int64) {
	first := int64(1400)
	model := tokens * 1000 / 62
	g.event(chattransport.Event{Kind: chattransport.EventResult}, vm.RecordDetail{FirstWordsMs: &first, Model: "opus-5.6",
		Usage: &chattransport.Usage{OutputTokens: &tokens, ModelMs: &model}})
	ended := *g.thread.Facts.Turn
	ended.State = "completed"
	g.thread.Facts.Turn = &ended
	g.thread.Facts.Context = &control.ContextReading{Used: new(context), Size: new(int64(200_000)), At: g.at()}
	at := g.at()
	g.board.Marshal.Turn = &vm.TurnTime{StartedAt: g.board.Marshal.Turn.StartedAt, EndedAt: at}
	g.board.Marshal.ContextPct, g.board.Marshal.ContextUsed = int(context/2000), int(context)
	g.board.Marshal.Doing = "waiting for your next order"
}

func showFacts() *control.SessionFacts {
	yes, no := new(true), new(false)
	return &control.SessionFacts{Generation: 1, Provider: "claude", CLIVersion: "2.3.1", Plan: "Max", Account: "o***@e***.com", SignedIn: yes,
		Commands: []control.ProviderCommand{
			{Name: "compact", Description: "Shorten the conversation and go on", Kind: control.ProviderCommandBuiltIn},
			{Name: "init", Description: "Write a guide to this project", Kind: control.ProviderCommandBuiltIn},
			{Name: "review", Description: "Look at the changes of this branch", Kind: control.ProviderCommandSkill},
		},
		Model: control.Choices{Current: "opus", ChosenBy: control.ChosenByDefault, Options: []control.Choice{
			{ID: "opus", Name: "Opus 5.6", Meaning: "For complex work and everyday tasks"},
			{ID: "sonnet", Name: "Sonnet 5.6", Meaning: "Quick and careful on well-described tasks"},
			{ID: "haiku", Name: "Haiku 5.5", Meaning: "The fastest, for short answers"},
			{ID: "fable", Name: "Fable 5.2", Meaning: "For the hardest questions; uses the limit faster"},
			{ID: "opus-long", Name: "Opus 5.6, long context", Meaning: "Keeps a very large project in view"},
		}},
		Level: control.Choices{Current: "medium", ChosenBy: control.ChosenByDefault, Options: []control.Choice{
			{ID: "low", Name: "low"}, {ID: "medium", Name: "medium"}, {ID: "high", Name: "high"}, {ID: "xhigh", Name: "xhigh"}, {ID: "max", Name: "max"},
		}},
		Mode: control.Choices{Current: "ask", ChosenBy: control.ChosenByDefault, Options: []control.Choice{
			{ID: "ask", Name: "Ask first", Meaning: "Asks before it changes a file or runs a command"},
			{ID: "edits", Name: "Accept edits", Meaning: "Changes files without asking, asks before commands"},
			{ID: "plan", Name: "Plan only", Meaning: "Reads and plans, changes nothing"},
		}},
		Context: &control.ContextReading{Used: new(int64(24_000)), Size: new(int64(200_000)), At: time.Now()},
		Can:     control.Abilities{Stop: yes, Permission: yes, Question: yes, Resume: yes, Compact: yes, Pictures: yes, Steer: no, Copy: no},
	}
}

func showCap(op, kind, id string) SettingCapability {
	return SettingCapability{Op: op, Target: Target{Kind: kind, ID: id}, Revision: 1}
}

// showManual is a small project in Manual whose Marshal has just been opened.
func showManual(t *testing.T) *showStage {
	b := demoBoard("running", time.Now())
	b.Top.Project, b.Top.Run, b.Top.State, b.Top.StateTone = "tasklist", "", "READY", vm.ToneOK
	b.Top.Workers, b.Screen, b.Requests = 0, vm.ScreenReady, nil
	b.NowLine = vm.NowLine{Marshal: "claude Opus 5.6 · waiting for your next order", Work: "none running", FromYou: "nothing", FromYouOK: true}
	b.Plan, b.Lanes, b.Tasks, b.Inbox = vm.Plan{}, vm.Lanes{}, nil, vm.Inbox{}
	b.Activity, b.Steps, b.MarshalSays = nil, vm.Steps{}, vm.MarshalSays{}
	b.System = vm.System{CPUPct: 22, MemPct: 48, DiskPct: 58, TempC: 51}
	b.Marshal.Model, b.Marshal.Effort, b.Marshal.Doing = "opus-5.6", "medium", "waiting for your next order"
	b.Marshal.ChatBound, b.Marshal.InUse = true, true
	b.Marshal.ContextPct, b.Marshal.ContextUsed, b.Marshal.ContextWindow = 12, 24_000, 200_000
	b.Repo = vm.RepoStatus{Branch: "due-dates", Dirty: new(0), Added: new(0), Removed: new(0)}
	g := newShowStage(t, b, string(marshal.WorkModeManual))
	mode := showCap("settings/set", "setting", "work-mode")
	// What the server offers while Auto is locked.
	mode.Values = []string{"manual"}
	g.caps = []SettingCapability{mode}
	g.board.Settings = settingscatalog.Snapshot{Revision: 1, Rows: settingscatalog.Rows(marshal.Settings{WorkMode: marshal.WorkModeManual}, 1)}
	g.thread = ThreadSource{Session: "synthetic-chat", Conversation: "synthetic-chat", Records: []vm.ThreadRecord{}, Queue: &control.MessageQueue{}, Facts: showFacts()}
	return g
}

const showDiff = `diff --git a/tasks/due.go b/tasks/due.go
new file mode 100644
index 0000000..5fbd542
--- /dev/null
+++ b/tasks/due.go
@@ -0,0 +1,14 @@
+package tasks
+
+import "time"
+
+// Overdue reports whether a task is late at the given moment.
+// A task that is done, or has no due date, is never late.
+func (t Task) Overdue(now time.Time) bool {
+	if t.Done || t.Due.IsZero() {
+		return false
+	}
+	y, m, d := t.Due.Date()
+	end := time.Date(y, m, d+1, 0, 0, 0, 0, t.Due.Location())
+	return !now.Before(end)
+}
diff --git a/tasks/task.go b/tasks/task.go
index 1c40a9e..77be310 100644
--- a/tasks/task.go
+++ b/tasks/task.go
@@ -8,6 +8,7 @@ type Task struct {
 	ID    int
 	Title string
 	Done  bool
+	Due   time.Time
 }
 
@@ -21,7 +22,7 @@ func Add(title string) (Task, error) {
-	return Task{Title: title}, nil
+	return Task{Title: strings.TrimSpace(title)}, nil
 }
`

func showDetails(state string) *DetailsReply {
	d := &DetailsReply{Run: showRun, Scope: "due-dates:1", Transcript: TranscriptPage{}, Tasks: []TaskEvidence{
		{Task: "T01", Title: "Save a due date with a task", State: "merged", Checks: []string{"go test ./tasks: passed"}, Changed: []string{"tasks/task.go"}},
		{Task: "T02", Title: "Show late tasks first", State: state, Result: showResult, DiffID: "synthetic-diff",
			Checks: []string{"go test ./...: passed, 48 tests"}, Changed: []string{"tasks/due.go", "tasks/task.go"},
			DurationMs: new(int64(96_000)), OutputTokens: new(int64(5_400)), Files: new(2), Added: new(16), Removed: new(1)},
	}}
	return d
}

func (g *showStage) tasks(state, note string, done int) {
	g.board.Tasks = []vm.Task{
		{ID: "T01", Title: "Save a due date with a task", Files: "tasks/task.go", Writer: "claude", Model: "sonnet-5.6", State: "merged", Starts: 1},
		{ID: "T02", Title: "Show late tasks first", Files: "tasks/due.go", Writer: "claude", Model: "sonnet-5.6", Effort: "medium", State: state, Note: note, Starts: 1},
		{ID: "T03", Title: "A date field in the add-task form", Files: "web/index.html", Writer: "claude", Model: "sonnet-5.6", State: "waiting", Note: "waits T02"},
	}
	g.board.CurrentRunID, g.board.Top.Run = showRun, "Due dates"
	g.board.Plan = vm.Plan{Title: "3 tasks", Done: done, Total: 3, Waiting: 1, Goal: "Tasks have a due date, and late ones stand out."}
}

func (g *showStage) lane(doing string, done int, now string, elapsed time.Duration) {
	at := g.at()
	g.board.Lanes = vm.Lanes{Max: 4, Items: []vm.Lane{{Name: "claude-1", Provider: "claude", Model: "sonnet-5.6", Effort: "medium", Task: "T02 Show late tasks first",
		Step: "editing", Elapsed: elapsed, LastSignal: time.Second, Process: "live", Turn: "working",
		Signal:       vm.Signal{At: at, State: vm.SignalLive, Label: "working"},
		LaneActivity: vm.LaneActivity{Doing: doing, DoingSince: &at, TodoDone: done, TodoTotal: 4, TodoNow: now}}}}
	g.board.Top.Workers, g.board.Top.State, g.board.Top.StateTone = 1, "RUNNING", vm.ToneInfo
	g.board.Plan.Active, g.board.Screen = 1, vm.ScreenRunning
	g.board.NowLine.Work = "1 building"
}

func (g *showStage) card(d *vm.Decision, words string) {
	g.board.Decision = d
	g.board.Top.State, g.board.Top.StateTone = "YOUR TURN", vm.ToneWarn
	g.board.NowLine.FromYou, g.board.NowLine.FromYouOK = words, false
	g.board.Inbox = vm.Inbox{Count: 1, Lines: []string{words}, Next: words, Fallback: true}
	g.board.Marshal.Doing = "waiting on your choice"
}

func (g *showStage) answered() {
	g.board.Decision, g.board.OwnerTurn, g.board.Home = nil, nil, vm.HomeFacts{}
	g.board.Top.State, g.board.Top.StateTone = "READY", vm.ToneOK
	g.board.NowLine.FromYou, g.board.NowLine.FromYouOK = "nothing", true
	g.board.Inbox = vm.Inbox{}
	g.board.Marshal.Doing = "answering"
}

const showAnswer = "Yes. A task has no date yet, so I would add one field and one rule:\n\n" +
	"- **`Due`** is saved with the task, and an empty date means none.\n" +
	"- **`Overdue`** is true from the first minute of the next day, never for a task that is done.\n\n" +
	"The list then puts late tasks first. It is a small change: `tasks/task.go` and one new file with its test."

const showLong = "Here is the whole picture before anything is built.\n\n" +
	"The project keeps its tasks in one file and reads it on every request. That is fine for a few hundred tasks, and a due date does not change it.\n\n" +
	"| Part | Today | With due dates |\n|---|---|---|\n| `tasks/task.go` | title and state | one more field |\n| `tasks/store.go` | saves as JSON | unchanged |\n| `web/index.html` | title only | a date field |\n\n" +
	"1. Save the date with the task.\n2. Decide when a task is late, in one place.\n3. Put late tasks first and mark them.\n4. Add the date to the form.\n\n" +
	"The rule for being late is the only part with a trap:\n\n" +
	"```\nfunc (t Task) Overdue(now time.Time) bool {\n\tif t.Done || t.Due.IsZero() {\n\t\treturn false\n\t}\n\treturn !now.Before(endOfDay(t.Due))\n}\n```\n\n" +
	"A task due today is not late today. Tests cover the last minute of the day, the first minute of the next one, and a task that is done.\n\n" +
	"Old files stay readable: a task without a date loads as before, and nothing is rewritten until it is saved again."

func showPlays(t *testing.T) []*showScene {
	g := showManual(t)
	const walk = "Walk"
	g.begin(walk, "open", "An empty conversation")

	g.begin(walk, "answer", "A message and its answer")
	g.after(180, func() { g.prompt("Can tasks have a due date? Look at the code first.") })
	g.after(700, func() {})
	read := "tasks/task.go"
	var id string
	g.after(500, func() { id = g.tool("Read", read) })
	g.after(650, func() {
		g.toolDone(id, read, "package tasks\n\ntype Task struct {\n\tID    int\n\tTitle string\n\tDone  bool\n}", false)
	})
	run := "go test ./tasks"
	g.after(250, func() { id = g.tool("Bash", run) })
	g.after(1700, func() { g.toolDone(id, run, "ok  \ttasklist/tasks\t0.312s", false) })
	g.after(500, func() {})
	g.words(showAnswer, 70)
	g.after(260, func() { g.done(212, 31_000) })

	g.begin(walk, "permission", "A permission is asked for")
	g.after(180, func() { g.prompt("Good. Build it, and run the whole test suite.") })
	g.after(900, func() {
		g.said("I start with the field and its rule, then run every test.")
	})
	edit := "tasks/task.go · 1 line added"
	g.after(500, func() { id = g.tool("Edit", edit) })
	g.after(800, func() {
		g.toolDone(id, edit, "", false)
		g.board.Repo.Dirty, g.board.Repo.Added = new(1), new(1)
	})
	g.after(700, func() {
		g.card(&vm.Decision{Kind: "inbox", Title: "Allow command go test ./... -race?", Summary: "It runs every test of the project and can take a few minutes.",
			Revision: "synthetic-permission", Actions: fromKeys("⏎/y", "Allow", "n", "Deny"),
			Choices: []vm.Choice{{ID: "from-you.decide", Value: "allow", Key: "⏎/y", Label: "Allow"}, {ID: "from-you.decide", Value: "deny", Key: "n", Label: "Deny"}}}, "Allow command go test ./... -race?")
	})
	card := g.board
	facts, records := *g.thread.Facts, append([]vm.ThreadRecord{}, g.thread.Records...)

	g.begin(walk, "denied", "The permission is denied")
	g.after(150, g.answered)
	g.after(600, func() {})
	g.words("Understood, I did not run it. The field is in `tasks/task.go`; its tests are still to be run.", 80)
	g.after(260, func() { g.done(38, 34_000) })

	g.board, g.thread.Facts, g.thread.Records = card, &facts, records
	g.begin(walk, "allowed", "Allowed: it runs, then asks a question")
	all := "go test ./... -race"
	g.after(150, g.answered)
	g.after(350, func() { id = g.tool("Bash", all) })
	g.after(2600, func() {
		g.toolDone(id, all, "ok  \ttasklist/history\t0.412s\nok  \ttasklist/sharing\t1.207s\nok  \ttasklist/tasks\t0.388s\nok  \ttasklist/transfer\t0.951s\nok  \ttasklist/web\t2.114s", false)
	})
	g.after(400, func() {})
	g.words("All tests pass. One thing is yours to decide.", 90)
	g.after(500, func() {
		g.card(&vm.Decision{Kind: "ask", Title: "Marshal asks · When is a task late?", Summary: "your answer goes to the Marshal chat as your own message",
			Revision: "synthetic-question", Lines: []vm.CardLine{{Text: "When is a task late?"}},
			Choices: []vm.Choice{
				{ID: "card.choose", Value: "ask:0", Key: "1", Label: "The day after its due date"},
				{ID: "card.choose", Value: "ask:1", Key: "2", Label: "At a set hour on the due date"},
				{ID: "card.choose", Value: "ask:2", Key: "3", Label: "One day before, as a warning"}}}, "Marshal asks · When is a task late?")
	})

	g.begin(walk, "worker", "A worker builds and hands in")
	g.scene.Details = showDetails("building")
	g.scene.Workers = map[string]string{"T02": "I read tasks/task.go and tasks/store.go.\n> go test ./tasks\nok  \ttasklist/tasks\t0.388s\nI write the rule in its own file, with a test for the last minute of the day."}
	g.after(150, g.answered)
	g.after(500, func() { g.said("Then T02 can be built. I gave it to a worker in its own copy of the project.") })
	g.after(300, func() { g.done(96, 38_000) })
	g.after(500, func() {
		g.tasks("building", "", 1)
		g.lane("reading tasks/store.go", 0, "Read how tasks are saved", 2*time.Second)
	})
	g.after(1700, func() { g.lane("editing tasks/due.go", 1, "Write the rule", 21*time.Second) })
	g.after(1900, func() { g.lane("editing tasks/due_test.go", 2, "Test the end of the day", 48*time.Second) })
	g.after(1900, func() { g.lane("running go test ./...", 3, "Run every test", 74*time.Second) })
	g.after(2200, func() {
		g.tasks("review", "", 1)
		g.board.Lanes.Items = nil
		g.board.Top.Workers, g.board.Top.Built, g.board.NowLine.Work = 0, 1, "none running"
		g.handIn()
	})

	g.begin(walk, "merged", "Merged")
	g.scene.Details = showDetails("merged")
	g.after(700, func() {
		g.answered()
		g.caps = g.caps[:1]
		g.tasks("merged", "", 2)
		g.board.Top.Built = 0
		g.board.Repo.Added, g.board.Repo.Removed, g.board.Repo.Dirty = new(0), new(0), new(0)
		g.board.Marshal.Doing = "waiting for your next order"
	})
	return g.scenes
}

func fromKeys(pairs ...string) []vm.Key { return kv(pairs...) }

func (g *showStage) handIn() {
	words := "T02 is built · your check passed: merge it to put it on your branch (a review first is optional) · say “merge T02” in chat"
	g.board.NowLine.FromYou, g.board.NowLine.FromYouOK = words, false
	g.board.Top.State, g.board.Top.StateTone, g.board.Screen = "YOUR TURN", vm.ToneWarn, vm.ScreenReady
	g.board.Inbox = vm.Inbox{Count: 1, Lines: []string{words}, Next: words, Fallback: true}
	g.board.Home.Source = vm.AttentionOwner
	g.board.OwnerTurn = &vm.DecisionIdentity{RunID: showRun, TaskID: "T02", AttemptID: "attempt-1", ResultID: showResult}
	merge := showCap("manual/merge", "run", showRun)
	merge.RunID, merge.TaskID, merge.AttemptID = showRun, "T02", "attempt-1"
	back := showCap("task/return", "task", "T02")
	back.RunID, back.TaskID, back.AttemptID = showRun, "T02", "attempt-1"
	g.caps = append(g.caps[:1:1], merge, back)
	g.scene.Details = showDetails("review")
	g.scene.Diffs = map[string]string{"synthetic-diff": showDiff}
}

func showStates(t *testing.T) []*showScene {
	var all []*showScene
	talk := func(id, title string, do func(g *showStage)) {
		g := showManual(t)
		g.prompt("Can tasks have a due date? Look at the code first.")
		g.now += 1200 * time.Millisecond
		call := g.tool("Read", "tasks/task.go")
		g.now += 400 * time.Millisecond
		g.toolDone(call, "tasks/task.go", "package tasks", false)
		g.now += 3 * time.Second
		g.said(showAnswer)
		g.now += 300 * time.Millisecond
		g.done(212, 31_000)
		g.now += 40 * time.Second
		do(g)
		g.begin("States", id, title)
		all = append(all, g.scenes...)
	}
	talk("long", "A long answer", func(g *showStage) {
		g.prompt("Show me the whole plan first.")
		g.now += 9 * time.Second
		g.said(showLong)
		g.done(640, 46_000)
	})
	talk("failed-tool", "A command that failed", func(g *showStage) {
		g.prompt("Run the linter.")
		g.now += 800 * time.Millisecond
		id := g.tool("Bash", "golangci-lint run ./...")
		g.now += 3 * time.Second
		g.toolDone(id, "golangci-lint run ./...", "tasks/due.go:12:2: ineffectual assignment to end (ineffassign)\nexit status 1", true)
		g.said("It names one line, `tasks/due.go:12`: a value that is never read. I can take it out.")
		g.done(48, 33_000)
	})
	talk("stopped", "An answer you stopped", func(g *showStage) {
		g.prompt("Rewrite the store as a database.")
		g.now += 2 * time.Second
		g.said("I would start with the")
		g.now += 400 * time.Millisecond
		g.record(vm.ThreadRecord{Turn: chattransport.Turn{ID: g.turn, Text: "Rewrite the store as a database.", Owner: true}, State: vm.ThreadInterrupted, CutBy: vm.CutByOwner})
		g.thread.Facts.Turn.State = "interrupted"
		g.board.Marshal.Turn = nil
	})
	talk("waiting", "Messages that wait", func(g *showStage) {
		g.prompt("Run the whole test suite.")
		g.now += 2 * time.Second
		g.tool("Bash", "go test ./...")
		g.now += 4 * time.Second
		g.thread.Queue = &control.MessageQueue{Messages: []control.QueuedMessage{
			{ID: "m1", Text: "Then show me what changed.", State: "intent", Revision: 1},
			{ID: "m2", Text: "And write one line for the changelog.", State: "intent", Revision: 1}}}
	})

	talk("limit", "The limit is used up: messages wait", func(g *showStage) {
		until := g.at().Add(94 * time.Minute)
		g.board.Marshal.Limit5hPct = 0
		g.thread.Queue = &control.MessageQueue{Limit: &control.QueueLimit{Until: &until}, Messages: []control.QueuedMessage{
			{ID: "m1", Text: "Build the due date field now.", State: "intent", Revision: 1}}}
	})
	talk("uncertain", "Did a message arrive?", func(g *showStage) {
		g.thread.Queue = &control.MessageQueue{Messages: []control.QueuedMessage{
			{ID: "m1", Text: "Build the due date field now.", State: "uncertain", Revision: 1},
			{ID: "m2", Text: "Then run every test.", State: "intent", Held: true, Revision: 1}}}
	})
	talk("steps", "A long turn: its steps and helpers", func(g *showStage) {
		g.prompt("Look for every place that sorts tasks, then put the late ones first.")
		g.now += 3 * time.Second
		g.said("Three places sort tasks. Two helpers read them while I change the first.")
		call := g.tool("Bash", "go test ./tasks -run Sort")
		g.now += 6 * time.Second
		g.toolDone(call, "go test ./tasks -run Sort", "ok  \ttasklist/tasks\t0.204s", false)
		g.tool("Edit", "tasks/sort.go")
		g.now += 4 * time.Second
		g.thread.Facts.Todo = []control.PlanStep{{Step: "Find every sort", State: "done"}, {Step: "Change tasks/sort.go", State: "running"},
			{Step: "Change the list page", State: "pending"}, {Step: "Run every test", State: "pending"}}
		g.thread.Facts.Helpers = []control.SessionHelper{{Name: "Read the list page", State: "running", Kind: "agent"}, {Name: "Read the import", State: "running", Kind: "agent"},
			{Name: "go run ./web", State: "running", Kind: "background"}}
	})
	talk("notes", "What the engine reports in between", func(g *showStage) {
		g.prompt("Explain how old files stay readable.")
		g.now += time.Second
		note := func(kind, text string) {
			g.event(chattransport.Event{Kind: chattransport.EventError, Text: text, EventRecord: chattransport.EventRecord{Note: kind}}, vm.RecordDetail{Note: kind, Detail: text})
			g.now += 2 * time.Second
		}
		note(chattransport.NoteRetry, "The connection was lost, trying again")
		note(chattransport.NoteCompacted, "Claude shortened the conversation")
		note(chattransport.NoteModel, "opus-5.6 → sonnet-5.6")
		g.said("A task without a date loads as before. Nothing is rewritten until it is saved again.")
		g.done(36, 12_000)
	})
	talk("failed", "An answer that failed", func(g *showStage) {
		g.prompt("Now write the tests.")
		g.now += 2 * time.Second
		g.said("I start with the last minute of the day.")
		g.now += 3 * time.Second
		g.event(chattransport.Event{Kind: chattransport.EventError, Text: "Claude could not reach its server"}, vm.RecordDetail{})
		g.event(chattransport.Event{Kind: chattransport.EventResult, IsError: true, Text: "Claude could not reach its server"}, vm.RecordDetail{})
		g.thread.Facts.Turn.State = "failed"
		g.board.Marshal.Turn = nil
	})

	talk("another-engine", "Another engine goes on", func(g *showStage) {
		g.record(vm.ThreadRecord{Event: chattransport.Event{Kind: chattransport.EventHandOver, Text: "continued with Codex · 1 earlier turn given to it"}})
		facts := g.thread.Facts
		facts.Provider, facts.CLIVersion, facts.Plan = "codex", "0.151.0", "Pro"
		facts.Model = control.Choices{Current: "gpt-6.3-astra", ChosenBy: control.ChosenByOwner, Options: []control.Choice{{ID: "gpt-6.3-astra", Name: "GPT-6.3 Astra"}, {ID: "gpt-6-sol", Name: "GPT-6 Sol"}}}
		g.board.Marshal.Provider, g.board.Marshal.Model = "codex", "gpt-6.3-astra"
		g.now += 2 * time.Second
		g.prompt("Go on with the list page.")
		g.thread.Records[len(g.thread.Records)-1].Engine, g.thread.Records[len(g.thread.Records)-1].Model = "codex", "gpt-6.3-astra"
		g.now += 3 * time.Second
		g.said("I read the conversation above. The list page sorts in `tasks/sort.go`; I start there.")
		g.done(30, 9_000)
		g.thread.Records[len(g.thread.Records)-1].Model = "gpt-6.3-astra"
	})
	talk("own-note", "A turn that Marshal's own note started", func(g *showStage) {
		g.prompt("")
		note := &g.thread.Records[len(g.thread.Records)-1]
		note.Turn.Owner, note.FromMarshal = false, true
		g.now += 2 * time.Second
		g.said("The worker handed in the due date rule. Its tests pass; the change waits for you in Runs.")
		g.done(28, 33_000)
	})
	talk("refused", "The provider refused a message", func(g *showStage) {
		g.thread.Queue = &control.MessageQueue{Messages: []control.QueuedMessage{
			{ID: "m1", Text: "Build the due date field now.", State: "refused", Revision: 1}}}
	})
	talk("file-note", "A file did not go out with the message", func(g *showStage) {
		g.thread.Facts.Signals.Warnings = []control.HostWarning{{Rule: "message-files", Reason: "The message went out without the text of: web/list.png"}}
	})
	talk("warm", "The host is warm", func(g *showStage) {
		g.board.System.TempC, g.board.System.ThermalGuard, g.board.System.ThermalCap = 94, true, 1
	})
	talk("core-copy", "A file of Marshal's own was changed outside it", func(g *showStage) {
		file := vm.CoreCapabilities
		g.board.Home.ChangedCoreCopy = &file
	})
	talk("gap", "The conversation has a gap", func(g *showStage) {
		g.prompt("Go on with the list page.")
		g.now += 2 * time.Second
		g.thread.Records[len(g.thread.Records)-1].Seq += 3
	})
	talk("no-chat", "No conversation is open", func(g *showStage) {
		g.thread = ThreadSource{}
		g.board.Marshal.ChatBound, g.board.Marshal.InUse, g.board.Marshal.Turn = false, false, nil
	})
	talk("read-only", "A page that may only read", func(g *showStage) { g.server.sink = nil })

	choosing := showManual(t)
	choosing.board.Top.ChooseWorkMode = true
	choosing.begin("States", "choose-mode", "Auto or Manual is not chosen yet")
	all = append(all, choosing.scenes...)

	// The steps of planning in Manual, as the server offers them.
	step := func(op, kind, id string) SettingCapability {
		return SettingCapability{Op: op, Target: Target{Kind: kind, ID: id}, Revision: 1, AttemptID: "synthetic-goal"}
	}
	begin := showManual(t)
	begin.caps = append(begin.caps, step("manual/goal", "project", "project"))
	begin.begin("States", "plan-begin", "Planning: no goal is saved yet")
	all = append(all, begin.scenes...)
	talk("plan-goal", "Planning: the conversation can become the goal", func(g *showStage) {
		g.caps = append(g.caps, step("manual/goal", "project", "project"))
	})
	talk("plan-steps", "Planning: the goal is saved", func(g *showStage) {
		g.caps = append(g.caps, step("manual/plan", "goal", "synthetic-goal"), step("manual/tasks", "goal", "synthetic-goal"))
	})
	talk("plan-ready", "Planning: the tasks are written", func(g *showStage) {
		g.caps = append(g.caps, step("manual/tasks", "goal", "synthetic-goal"), step("manual/tasks.import", "goal", "synthetic-goal"))
	})
	talk("plan-approved", "Planning: the plan is approved", func(g *showStage) {
		g.caps = append(g.caps, step("manual/use-plan", "goal", "synthetic-goal"))
	})
	talk("why-stalled", "The work stands still, and why", func(g *showStage) {
		g.board.Screen, g.board.Top.Run, g.board.Top.State, g.board.Top.StateTone = vm.ScreenRunning, showRun, "BLOCKED", vm.ToneWarn
		g.board.NowLine.StallWaiting = "T02 waits for a free Codex worker. The limit of Codex resets at 18:40."
	})
	talk("why-planning", "Planning cannot go on, and why", func(g *showStage) {
		g.board.Chat = vm.Chat{Stage: "provider error", Error: "Codex did not answer when the plan was written."}
	})
	talk("why-not-delivered", "Closed without delivery, and why", func(g *showStage) {
		g.board.LastRun, g.board.Top.State = true, "CLOSED · NOT DELIVERED"
		g.board.NowLine.NotDeliveredBranch, g.board.NowLine.DeliveryBranch = "marshal/run-synthetic-0001", "due-dates"
		g.board.NowLine.NotDelivered = "The final check failed. The work is kept on the branch marshal/run-synthetic-0001."
	})
	talk("asked", "The Marshal asks in words, without a card", func(g *showStage) {
		g.prompt("Plan the reminders too.")
		g.now += 2 * time.Second
		g.said("Before I plan the reminders I need three things from you: at what hour they go out, to which addresses, and whether a task without a date gets one.")
		g.done(40, 31_000)
		g.board.NowLine.FromYou, g.board.NowLine.FromYouOK, g.board.NowLine.ChatAsked = vm.ChatAskedLine, false, true
	})
	talk("command-failed", "An action that failed is named until it is dismissed", func(g *showStage) {
		g.board.CommandFailure, g.board.CommandFailureSequence = "The task was not stopped: its worker had ended already.", 1
	})
	talk("limits-old", "The reading of the limits is old", func(g *showStage) {
		g.board.Marshal.LimitsStale = true
		for i := range g.board.Limits {
			g.board.Limits[i].Stale = true
		}
	})
	talk("waiting-long", "A long message that waits", func(g *showStage) {
		g.prompt("Run the whole test suite.")
		g.now += 2 * time.Second
		g.tool("Bash", "go test ./...")
		g.now += 4 * time.Second
		g.thread.Queue = &control.MessageQueue{Messages: []control.QueuedMessage{
			{ID: "m1", Text: "Then change the list page so that late tasks stand first, tasks that are due today come second, and everything without a date stays below them in the order it was added. Keep the order stable when two tasks have the same date, show the day in the reader's own form, and do not touch the import: old files must load exactly as they do now.", State: "intent", Revision: 1}}}
	})

	talk("earlier", "Earlier messages", func(g *showStage) {
		g.prompt("Which files would you change?")
		g.now += 2 * time.Second
		g.said("`tasks/task.go` for the field, `tasks/due.go` for the rule, and the list page.")
		g.done(24, 32_000)
	})
	earlier := all[len(all)-1]
	var thread map[string]json.RawMessage
	var turns []json.RawMessage
	if json.Unmarshal(earlier.Steps[0].Frame["thread"], &thread) != nil || json.Unmarshal(thread["turns"], &turns) != nil || len(turns) < 2 {
		t.Fatal("the conversation has no earlier turn")
	}
	earlier.Earlier = turns[:len(turns)-1]
	thread["turns"], _ = json.Marshal(turns[len(turns)-1:])
	thread["truncated"] = json.RawMessage("true")
	earlier.Steps[0].Frame["thread"], _ = json.Marshal(thread)

	// Every part of these pages agrees on what is installed and signed in.
	for _, s := range []struct {
		id, title            string
		claude, codex, other vm.LimitState
	}{
		{"first", "The first start", vm.LimitUsable, vm.LimitUsable, vm.LimitNotInstalled},
		{"first-one", "The first start: one engine is ready", vm.LimitUsable, vm.LimitNotInstalled, vm.LimitNotInstalled},
		{"first-mode", "The first start: an engine is missing and no mode is chosen", vm.LimitUsable, vm.LimitUsable, vm.LimitNotInstalled},
		{"first-signed-out", "The first start: nobody is signed in", vm.LimitNotSignedIn, vm.LimitNotSignedIn, vm.LimitNotSignedIn},
		{"first-none", "The first start: no engine at all", vm.LimitNotInstalled, vm.LimitNotInstalled, vm.LimitNotInstalled},
		{"first-unknown", "The first start: not checked yet", vm.LimitNotChecked, vm.LimitNotChecked, vm.LimitNotInstalled},
	} {
		g := showManual(t)
		g.board.Top.ChooseWorkMode = s.id == "first-mode"
		states := map[string]vm.LimitState{"claude": s.claude, "codex": s.codex, "agy": s.other}
		g.board.Limits = nil
		for _, provider := range []string{"claude", "codex", "agy"} {
			state := states[provider]
			g.board.Limits = append(g.board.Limits, vm.ProviderLimits{Provider: provider, Dispatch: true, State: state, Stale: state == vm.LimitNotInstalled})
		}
		for i := range g.board.Workers {
			w := &g.board.Workers[i]
			state, known := states[w.Provider]
			w.Installed = known && state != vm.LimitNotInstalled
			w.SignedIn = state == vm.LimitUsable
			if !w.SignedIn {
				w.LeftPct, w.Tag, w.Detail = -1, string(state), ""
			}
			if !known {
				w.Tag = string(vm.LimitNotInstalled)
			}
		}
		if s.claude != vm.LimitUsable {
			// Without an engine there is no Marshal, no conversation and no figure.
			g.board.Marshal, g.thread = vm.Marshal{Limit5hPct: -1, WeeklyPct: -1}, ThreadSource{}
			g.board.NowLine.Marshal = ""
		}
		g.begin("States", s.id, s.title)
		all = append(all, g.scenes...)
	}
	return all
}

func TestShowroomFrames(t *testing.T) {
	out := os.Getenv("MARSHAL_SHOWROOM_OUT")
	if out == "" {
		t.Skip("MARSHAL_SHOWROOM_OUT names the folder to write to")
	}
	for _, scene := range append(showPlays(t), showStates(t)...) {
		data, err := json.Marshal(scene)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, "synthetic_"+scene.ID+".json"), append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
