package webboard

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The showroom's scenes of Tasks and Reviews.

// showWork is a run in which every state of a task stands beside the others:
// one waits for the owner, two are built, one is reviewed, one waits, two are
// done and one was dropped.
func showWork(t *testing.T) *viewStage {
	talk := showManual(t)
	v := newViewStage(t, talk.board, string(marshal.WorkModeManual))
	v.thread = talk.thread
	built := func(id string, from, to time.Duration) []marshal.ManualAttempt {
		return []marshal.ManualAttempt{{RequestID: "synthetic-" + id, RunID: showRun, TaskID: id, Stage: "build", Phase: "collecting worker result",
			Outcome: "completed", Started: v.began.Add(-from), Finished: v.began.Add(-to)}}
	}
	merge := &vm.Waiting{Code: "owner", Label: "waits for you: merge it · your check passed", Source: "run"}
	v.board.CurrentRunID, v.board.Top.Run = showRun, "Due dates"
	v.board.Top.Workers, v.board.Top.Reviewing, v.board.Top.State, v.board.Top.StateTone = 2, 1, "RUNNING", vm.ToneInfo
	v.board.Plan = vm.Plan{Title: "8 tasks", Done: 2, Total: 8, Waiting: 1, Active: 3, Goal: "Tasks have a due date, and late ones stand out."}
	v.board.Tasks = []vm.Task{
		{ID: "T01", Title: "Save a due date with a task", Files: "tasks/task.go", Writer: "claude", Model: "sonnet-5.6", Effort: "medium", Reviewer: "codex", State: "merged", Starts: 1, ManualAttempts: built("T01", 40*time.Minute, 38*time.Minute)},
		{ID: "T02", Title: "Say when a task is late", Files: "tasks/due.go", Writer: "claude", Model: "sonnet-5.6", Effort: "medium", State: "merged", Starts: 1, ManualAttempts: built("T02", 36*time.Minute, 34*time.Minute)},
		{ID: "T03", Title: "Show late tasks first", Files: "web/list.js", Writer: "codex", Model: "gpt-6.2-sol", Effort: "high", Reviewer: "claude", State: "waiting", Note: "accepted", Waiting: merge, Starts: 2, Returns: 1, ManualAttempts: built("T03", 21*time.Minute, 17*time.Minute)},
		{ID: "T04", Title: "A date field in the add-task form", Files: "web/index.html", Writer: "claude", Model: "sonnet-5.6", Effort: "medium", State: "building", Starts: 1},
		{ID: "T05", Title: "Read due dates from an imported file", Files: "transfer/import.go", Writer: "codex", Model: "gpt-6.2-sol", Effort: "high", State: "building", Starts: 1},
		{ID: "T06", Title: "Remind me one day before", Files: "tasks/remind.go", Writer: "agy", Model: "gemini-4-neon", Effort: "high", Reviewer: "claude", State: "review", Starts: 1, ManualAttempts: built("T06", 9*time.Minute, 3*time.Minute)},
		{ID: "T07", Title: "Write the due date chapter of the guide", Files: "docs/guide.md", Writer: "claude", Model: "haiku-5.5", State: "waiting", Note: "waits T04", Waiting: &vm.Waiting{Code: "dependency", Label: "starts after T04", BlockerID: "T04"}},
		{ID: "T08", Title: "Colour tasks by their age", Files: "web/list.css", Writer: "claude", Model: "sonnet-5.6", State: "dropped", Note: "you dropped it: late tasks already stand out"},
	}
	v.lanes(0)
	v.caps = v.workCaps()
	v.board.Workers = []vm.Worker{
		{Provider: "claude", LeftPct: 58, SignedIn: true, Installed: true, Tag: "2 lanes", TagTone: vm.ToneOK},
		{Provider: "codex", LeftPct: 71, SignedIn: true, Installed: true, Tag: "1 lane", TagTone: vm.ToneOK},
		{Provider: "agy", LeftPct: 64, SignedIn: true, Installed: true, Tag: "ready", TagTone: vm.ToneOK},
	}
	return v
}

// lanes are the workers of showWork; with each step they are further on.
func (v *viewStage) lanes(step int) {
	at := v.at()
	since := func(ago time.Duration) *time.Time { return new(at.Add(-ago)) }
	live := vm.Signal{At: at, State: vm.SignalLive, Label: "working"}
	form := [][2]string{{"editing web/index.html", "Add the field"}, {"editing web/form.js", "Send the date with the task"}, {"running npm test", "Run every test"}}[step%3]
	file := [][2]string{{"reading transfer/import.go", "Find where a row is read"}, {"editing transfer/import.go", "Read the third column"}, {"editing transfer/import_test.go", "Test an empty date"}}[step%3]
	took := func(sec int) time.Duration { return time.Duration(sec+step*4) * time.Second }
	v.board.Lanes = vm.Lanes{Max: 4, Items: []vm.Lane{
		{Name: "claude-1", Provider: "claude", Model: "sonnet-5.6", Effort: "medium", Task: "T04 A date field in the add-task form", Step: "editing",
			Elapsed: took(94), LastSignal: time.Second, Process: "live", Turn: "working", Signal: live,
			LaneActivity: vm.LaneActivity{Doing: form[0], DoingSince: since(6 * time.Second), TodoDone: 1 + step%3, TodoTotal: 4, TodoNow: form[1]}},
		{Name: "codex-1", Provider: "codex", Model: "gpt-6.2-sol", Effort: "high", Task: "T05 Read due dates from an imported file", Step: "editing",
			Elapsed: took(41), LastSignal: time.Second, Process: "live", Turn: "working", Signal: live,
			LaneActivity: vm.LaneActivity{Doing: file[0], DoingSince: since(3 * time.Second), TodoDone: step % 3, TodoTotal: 3, TodoNow: file[1]}},
		{Name: "claude-2", Provider: "claude", Model: "opus-5.6", Effort: "high", Reviewing: true, Task: "review T06 Remind me one day before", Step: "reviewing",
			Elapsed: took(63), LastSignal: time.Second, Process: "live", Turn: "working", Signal: live,
			LaneActivity: vm.LaneActivity{Doing: "reading the diff", DoingSince: since(12 * time.Second)}},
	}}
}

func showOwn(op, kind, task string) SettingCapability {
	id := showRun
	if kind != "run" {
		id = task
	}
	c := showCap(op, kind, id)
	c.RunID, c.TaskID, c.AttemptID = showRun, task, "attempt-1"
	return c
}

func (v *viewStage) workCaps() []SettingCapability {
	review := showCap("settings/set", "setting", "review-provider")
	review.Values = []string{"any", "claude", "codex", "agy"}
	return []SettingCapability{review,
		showOwn("manual/merge", "run", "T03"), showOwn("manual/review", "run", "T03"), showOwn("manual/build", "run", "T03"),
		showOwn("manual/build.from-scratch", "run", "T03"), showOwn("manual/drop", "run", "T03"),
		showOwn("task/return", "task", "T03"), showOwn("task/reassign", "task", "T03"),
		showOwn("task/reassign", "task", "T04"), showOwn("manual/drop", "run", "T04"),
		showOwn("task/reassign", "task", "T05"), showOwn("manual/drop", "run", "T05"),
		showOwn("manual/build", "run", "T07"), showOwn("manual/drop", "run", "T07"), showOwn("manual/review", "run", "T02")}
}

func showWorkDetails() *DetailsReply {
	facts := func(id, title, state string, sec, tokens int64, files, added, removed int, changed ...string) TaskEvidence {
		return TaskEvidence{Task: id, Title: title, State: state, HandInAttempt: 1, StartEffort: "medium", DiffID: "synthetic-diff",
			Checks: []string{"go test ./... — passed", "Marshal: your check passed"}, Changed: changed, Scope: changed,
			Base: "9d05a7f25a557c60d41ba73463b41644386e580a", Result: showResult,
			DurationMs: new(sec * 1000), OutputTokens: new(tokens), ModelMs: new(sec * 700), Files: new(files), Added: new(added), Removed: new(removed)}
	}
	one := facts("T01", "Save a due date with a task", "merged", 96, 5400, 1, 9, 1, "tasks/task.go")
	one.Verdict, one.Reviewer = "accept", "marshal:codex"
	one.Reasons = []string{"The date is saved and read back, and an old file without one still loads.", "Nothing outside the task changed."}
	two := facts("T02", "Say when a task is late", "merged", 74, 3100, 2, 16, 1, "tasks/due.go", "tasks/due_test.go")
	three := facts("T03", "Show late tasks first", "accepted", 231, 9800, 3, 42, 7, "web/list.js", "web/list.css", "web/list_test.js")
	three.HandInAttempt, three.Verdict, three.Reviewer = 2, "accept", "marshal:claude"
	three.Reasons = []string{"Late tasks come first, and tasks of one day keep the order they had.", "The new test fails without the change and passes with it."}
	three.Returned = "A task that is done but late was still shown first."
	three.Earlier = []EarlierReview{{Attempt: 1, Verdict: "return", Reviewer: "marshal:claude", Reasons: []string{"A task that is done but late is still shown first.", "No test covers two tasks of the same day."}}}
	six := facts("T06", "Remind me one day before", "handed_in", 340, 12200, 2, 58, 0, "tasks/remind.go", "tasks/remind_test.go")
	return &DetailsReply{Run: showRun, Scope: showRun, Transcript: TranscriptPage{}, Tasks: []TaskEvidence{one, two, three, six}}
}

// showStopped is the same run after things went wrong.
func showStopped(t *testing.T) *viewStage {
	v := showWork(t)
	v.board.Lanes, v.board.Top.Workers, v.board.Top.Reviewing = vm.Lanes{Max: 4}, 0, 0
	you := func(label string) *vm.Waiting {
		return &vm.Waiting{Code: "owner", Label: "waits for you: " + label, Source: "run"}
	}
	for i := range v.board.Tasks {
		task := &v.board.Tasks[i]
		switch task.ID {
		case "T04":
			task.State, task.Note, task.Waiting = "waiting", "check failed", you("its check failed: npm test, exit 1")
			task.ManualAttempts = []marshal.ManualAttempt{{RunID: showRun, TaskID: "T04", Stage: "build", Phase: "running your check", Outcome: marshal.ManualFailed,
				Started: v.began.Add(-6 * time.Minute), Finished: v.began.Add(-2 * time.Minute)}}
		case "T05":
			task.State, task.Note, task.Waiting = "waiting", "interrupted", you("Marshal was closed while it was built")
		case "T06":
			task.State = "waiting"
			task.ReviewWait = &vm.ReviewWait{Description: "No reviewer has room: Claude has reached its limit until 21:40.", Providers: []string{"codex"}, RunID: showRun, Merge: true}
		}
	}
	v.caps = append(v.caps, showOwn("task/retry", "task", "T04"), showOwn("task/retry", "task", "T05"), showOwn("manual/merge", "run", "T06"))
	return v
}

func showTasks(t *testing.T) []*showView {
	var out []*showView
	add := func(v *viewStage, view, id, title string, steps int) *showView {
		s := v.view(view, id, title)
		s.Details, s.Diffs = showWorkDetails(), map[string]string{"synthetic-diff": showDiff}
		for i := range steps {
			v.after(4000, func() { v.lanes(i + 1) })
		}
		out = append(out, s)
		return s
	}
	add(showWork(t), "tasks", "tasks", "Tasks: every state", 8)
	add(showStopped(t), "tasks", "tasks-stopped", "Tasks: a failed check, an interrupted build, no reviewer", 0)
	add(showWork(t), "reviews", "reviews", "Reviews: one runs, two are done, one has none", 8)
	add(showStopped(t), "reviews", "reviews-waiting", "Reviews: no reviewer has room", 0)
	add(showWork(t), "reviews", "reviews-failed", "Reviews: what was kept cannot be read", 0).Details = nil
	for view, title := range map[string]string{"tasks": "Tasks: none yet", "reviews": "Reviews: none yet"} {
		v := showWork(t)
		v.board.Tasks, v.board.Lanes, v.board.Plan, v.board.Top.Run, v.board.CurrentRunID, v.caps = nil, vm.Lanes{}, vm.Plan{}, "", "", nil
		v.board.Top.Workers, v.board.Top.Reviewing, v.board.Top.State = 0, 0, "READY"
		if view == "tasks" {
			for _, op := range []string{"manual/plan", "manual/tasks"} {
				v.caps = append(v.caps, SettingCapability{Op: op, Target: Target{Kind: "goal", ID: "synthetic-goal"}, Revision: 1, AttemptID: "synthetic-goal"})
			}
		}
		add(v, view, view+"-empty", title, 0)
	}
	return out
}
