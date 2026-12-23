package webboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The showroom's workers: what a lane says while its worker lives, and how it
// says that the work ended. A word that ends a lane stays some seconds, so a
// scene of an end begins with the live worker.
func showWorkers(t *testing.T) []*showScene {
	var all []*showScene
	stage := func(id, title string, do func(g *showStage)) *showStage {
		g := showManual(t)
		g.prompt("Build T02.")
		g.now += 900 * time.Millisecond
		g.said("T02 is with a worker, in its own copy of the project.")
		g.now += 300 * time.Millisecond
		g.done(41, 33_000)
		g.now += 2 * time.Second
		g.tasks("building", "", 1)
		g.lane("editing tasks/due.go", 1, "Write the rule", 48*time.Second)
		g.now += 20 * time.Second
		if do != nil {
			do(g)
		}
		g.begin("Workers", "work-"+id, title)
		g.scene.Details = showDetails("building")
		// Nothing is handed in yet, so there is nothing to compare.
		g.scene.Details.Tasks[1] = TaskEvidence{Task: "T02", Title: "Show late tasks first", State: "building"}
		g.scene.Workers = map[string]string{
			"T02": "I read tasks/task.go and tasks/store.go.\n> go test ./tasks\nok  \ttasklist/tasks\t0.388s\nI write the rule in its own file, with a test for the last minute of the day.",
			"T03": "I look for the form that adds a task.\n> rg -n \"add-task\" web\nweb/index.html:41:  <form id=\"add-task\">\nThe field goes under the title."}
		return g
	}
	live := func(id, title string, change func(g *showStage, l *vm.Lane)) {
		g := stage(id, title, func(g *showStage) { change(g, &g.board.Lanes.Items[0]) })
		all = append(all, g.scenes...)
	}
	signal := func(g *showStage, l *vm.Lane, state, label string, ago time.Duration) {
		l.Signal, l.LastSignal = vm.Signal{At: g.at().Add(-ago), State: state, Label: label}, ago
	}

	live("live", "One worker builds", func(g *showStage, l *vm.Lane) { signal(g, l, vm.SignalLive, "working", time.Second) })
	live("two", "Two workers and a reviewer", func(g *showStage, l *vm.Lane) {
		g.tasks("building", "", 1)
		g.board.Tasks[2].State, g.board.Tasks[2].Note = "building", ""
		signal(g, l, vm.SignalLive, "working", time.Second)
		two, review, since := *l, *l, g.at().Add(-7*time.Second)
		two.Name, two.Task, two.Elapsed = "codex-1", "T03 A date field in the add-task form", 31*time.Second
		two.Provider, two.Model, two.Effort = "codex", "gpt-6.3-astra", "medium"
		two.LaneActivity = vm.LaneActivity{Doing: "running npm test", DoingSince: &since, Helpers: 2}
		review.Name, review.Task, review.Reviewing, review.Step, review.Elapsed = "agy-1", "review T01 (by claude-1)", true, "reviewing", 12*time.Second
		review.Provider, review.Model, review.Effort = "agy", "gemini-4-neon", ""
		review.LaneActivity = vm.LaneActivity{Doing: "reading the diff of T01", DoingSince: &since}
		g.board.Tasks[0].State = "review"
		g.board.Lanes.Items = append(g.board.Lanes.Items, two, review)
		g.board.Top.Workers = 3
	})
	live("quiet", "A worker says nothing for a while", func(g *showStage, l *vm.Lane) { signal(g, l, vm.SignalQuiet, "quiet", 41*time.Second) })
	live("stale", "No sign of life", func(g *showStage, l *vm.Lane) {
		signal(g, l, vm.SignalStale, "stale", 190*time.Second)
		l.Stale = true
	})
	live("unseen", "Marshal cannot see the worker", func(g *showStage, l *vm.Lane) {
		signal(g, l, vm.SignalUnverifiable, "cannot be verified", 75*time.Second)
		l.Process, l.Turn, l.Note = "unverifiable", "unknown", "Its process cannot be checked from here"
	})
	live("asks", "It may be waiting for input", func(g *showStage, l *vm.Lane) {
		since := g.at().Add(-150 * time.Second)
		l.Doing, l.DoingSince, l.MayWaitForInput = "running npm init", &since, true
		signal(g, l, vm.SignalLive, "working", time.Second)
	})
	live("retry", "The provider is tried again", func(g *showStage, l *vm.Lane) {
		at := g.at().Add(45 * time.Second)
		l.RetryAt, l.Notice = &at, "Claude is overloaded"
		signal(g, l, vm.SignalLive, "working", time.Second)
	})

	g := stage("model", "Its model changes while it works", nil)
	g.after(1800, func() {
		l := &g.board.Lanes.Items[0]
		l.Model, l.Notice = "opus-5.6", "The model was changed for this task"
	})
	all = append(all, g.scenes...)

	// Runs also keeps the runs before this one, and what was said last.
	g = stage("earlier", "Earlier runs and the kept conversation", func(g *showStage) {
		g.board.NowLine.EarlierRuns = "2 earlier runs · 3 tasks merged"
	})
	before := showWorkDetails().Tasks
	for i, was := range [][2]string{{"RUN-6/T01", "Import tasks from a file"}, {"RUN-6/T02", "Say which lines were left out"}, {"RUN-5/T01", "Share a list by a link"}} {
		task := before[i]
		task.Task, task.Title, task.State = was[0], was[1], "merged"
		g.scene.Details.Tasks = append(g.scene.Details.Tasks, task)
	}
	said := func(role, text string, ago time.Duration) Message {
		return Message{Role: role, Text: text, At: g.at().Add(-ago).UTC().Format(time.RFC3339)}
	}
	g.scene.Details.Transcript = TranscriptPage{Session: "synthetic-session", Older: "synthetic-older",
		Note: "Roles are what the saved record says; they are not verified.", Messages: []Message{
			said("codex", "T01 reads the file line by line and names every line it leaves out.", 52*time.Minute),
			said("claude", "The review found one thing: an empty line was counted as left out.", 47*time.Minute),
			said("codex", "Empty lines are skipped now, and a test covers it.", 41*time.Minute)}}
	all = append(all, g.scenes...)

	// words are what the Board then says is the owner's to do, "" for nothing.
	end := func(id, title, state, note, outcome, words string) {
		g := stage(id, title, nil)
		g.after(1800, func() {
			g.board.Lanes.Items = nil
			g.answered()
			g.board.Top.Workers, g.board.NowLine.Work = 0, "none running"
			g.tasks(state, note, 1)
			if words != "" {
				g.board.NowLine.FromYou, g.board.NowLine.FromYouOK = words, false
				g.board.Top.State, g.board.Top.StateTone = "YOUR TURN", vm.ToneWarn
				g.board.Home.Source = vm.AttentionOwner
				g.board.Inbox = vm.Inbox{Fallback: true, Count: 1, Lines: []string{words}, Next: words}
				g.caps = append(g.caps, showOwn("manual/build", "run", "T02"))
			}
			if state == "review" {
				g.scene.Details = showDetails("review")
				g.handIn()
				g.board.Inbox.Fallback = true
			}
			if outcome != "" {
				g.board.Tasks[1].ManualAttempts = []marshal.ManualAttempt{{RequestID: "synthetic-attempt", RunID: showRun, TaskID: "T02",
					Stage: "build", Phase: "finished", Started: g.at().Add(-70 * time.Second), Finished: g.at(), Outcome: outcome}}
			}
		})
		all = append(all, g.scenes...)
	}
	end("built", "It built the task", "review", "", "", "")
	end("failed", "The build failed", "waiting", "go test ./... failed: tasks/due_test.go:31", marshal.ManualFailed, "T02 failed: build it again when you want")
	end("timeout", "The build ran out of time", "waiting", "", marshal.ManualTimedOut, "T02 ran out of time: build it again when you want")
	end("stopped", "You stopped it", "waiting", "", marshal.ManualStopped, "T02 was stopped: build it again when you want")
	end("interrupted", "It was interrupted", "waiting", "", marshal.ManualInterrupted, "T02 was interrupted: build it again when you want")
	end("dropped", "The task was dropped", "cancelled", "", "", "")
	return all
}

func TestShowroomWorkers(t *testing.T) {
	out := os.Getenv("MARSHAL_SHOWROOM_OUT")
	if out == "" {
		t.Skip("MARSHAL_SHOWROOM_OUT names the folder to write to")
	}
	for _, scene := range showWorkers(t) {
		data, err := json.Marshal(scene)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, "synthetic_"+scene.ID+".json"), append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
