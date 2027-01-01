package marshal

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

const placeOrder = "screens/gift-wrap: a function that gives 200 cents for each wrapped piece.\nKeep the receipt."

func orderAtQuestion(t *testing.T, w *wood, action string) {
	t.Helper()
	w.p.do("work", "build", map[string]any{"text": placeOrder})
	job, question, text := w.p.card()
	if !strings.HasPrefix(text, "Grow the branch screens/gift-wrap for") {
		t.Fatal(text)
	}
	switch action {
	case "stop":
		w.p.do("work", "stop", map[string]any{"id": job})
	case "later":
		w.p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": "no"})
	default:
		return
	}
	w.p.until("the order ended", rawHas("nothing was started"))
}

func TestPlaceOrderAfterRestart(t *testing.T) {
	for action, reason := range map[string]string{"quit": "Marshal was closed", "stop": "stopped", "later": "for later"} {
		t.Run(action, func(t *testing.T) {
			w := keptAsTree(t)
			orderAtQuestion(t, w, action)
			w.restart()
			api := w.r.needsOfWeb().Work
			tasks, err := api.Tasks()
			runs, bad := api.Runs()
			if err != nil || bad != nil || len(runs) != 0 || len(tasks) != 1 || tasks[0].Do != placeOrder || !strings.Contains(tasks[0].Title, reason) || !strings.Contains(tasks[0].Title, "nothing was started") {
				t.Fatalf("after restart Tasks=%+v Runs=%+v errors=%v %v", tasks, runs, err, bad)
			}
			w.p.shows("the order in Tasks", rawHas(tasks[0].ID))
			w.p.do("work", "build", map[string]any{"id": tasks[0].ID})
			_, _, text := w.p.card()
			if !strings.HasPrefix(text, "Grow the branch screens/gift-wrap for") || strings.Contains(text, reason) {
				t.Fatal(text)
			}
			w.restart()
			if tasks, err := w.r.needsOfWeb().Work.Tasks(); err != nil || len(tasks) != 1 || tasks[0].Do != placeOrder {
				t.Fatalf("after taking it up: %+v %v", tasks, err)
			}
		})
	}
}

func TestPlaceOrderWords(t *testing.T) {
	for _, action := range []string{"stop", "later"} {
		t.Run(action, func(t *testing.T) {
			w := keptAsTree(t)
			api := w.r.needsOfTerminal(nil).Work
			var last terminal.Event
			for e := range api.Build(t.Context(), terminal.Task{Do: placeOrder}, terminal.Choice{}) {
				if e.Kind == terminal.Question && !e.Withdrawn {
					if !strings.HasPrefix(e.Text, "Grow the branch") {
						t.Fatal(e.Text)
					}
					if action == "stop" {
						api.StopJob(e.Job)
					} else if err := api.AnswerJob(e.Job, e.QuestionID, "no"); err != nil {
						t.Fatal(err)
					}
				}
				last = e
			}
			want := "stopped"
			if action == "later" {
				want = "for later"
			}
			if last.Kind != terminal.Finished || !last.Stopped || !strings.Contains(last.Text, want) || !strings.Contains(last.Text, "nothing was started") {
				t.Errorf("terminal end %v stopped=%t %q", last.Kind, last.Stopped, last.Text)
			}
			lines, err := w.r.needsOfWeb().Logs.LastLines(20)
			if err != nil {
				t.Fatal(err)
			}
			var said string
			for _, l := range lines {
				if strings.HasPrefix(l.Text, "Build of") {
					said += l.Text
				}
			}
			if strings.Contains(said, "failed") || !strings.Contains(said, want) {
				t.Errorf("Activity: %q", said)
			}
		})
	}
}

// A retry from the ended job uses that job's key before a restart. Once
// the worker has a run, that run alone speaks for the order.
func TestPlaceOrderTakenUp(t *testing.T) {
	w := keptAsTree(t)
	api := w.r.needsOfWeb().Work
	var stopped string
	for e := range api.Build(t.Context(), web.Task{Do: placeOrder}, web.WorkWith{}) {
		if e.Kind == web.WorkAsked && !e.Question.Withdrawn {
			stopped = e.Job
			api.StopJob(stopped)
		}
	}
	if stopped == "" {
		t.Fatal("no place question")
	}
	for e := range api.Build(t.Context(), web.Task{ID: "place:" + stopped, Do: placeOrder}, web.WorkWith{}) {
		if e.Kind == web.WorkAsked && !e.Question.Withdrawn {
			if !strings.HasPrefix(e.Question.Text, "Grow the branch screens/gift-wrap for") {
				t.Fatal(e.Question.Text)
			}
			if err := api.AnswerJob(e.Job, e.Question.ID, "grow"); err != nil {
				t.Fatal(err)
			}
		}
	}
	w.restart()
	api = w.r.needsOfWeb().Work
	tasks, err := api.Tasks()
	runs, bad := api.Runs()
	if err != nil || bad != nil || len(tasks) != 0 || len(runs) != 1 || runs[0].Task.Do != placeOrder {
		t.Fatalf("after retry: %d tasks, %d runs, errors %v %v", len(tasks), len(runs), err, bad)
	}
}
