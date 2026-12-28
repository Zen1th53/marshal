//go:build unix

package work

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

// The engine asked whether it may edit one more file, did not wait for the answer and ended its
// turn. The question was gone before the user could press, and the connection was refused.
func TestAQuestionStaysWhenTheEngineDidNotWait(t *testing.T) {
	const allow, keep = "Allow site/money.ts", "Keep the two-file limit"
	press := func(t *testing.T, label string) (h *Head, r *history, sent []string, last Event) {
		t.Helper()
		c := saleBadge
		n := shop(t)
		r = newHistory(n.Folder, c.project, c.worker)
		n.CheckTree = func(context.Context, TreeChange) (string, error) { return "", nil }
		n.Engine = Engine{
			OpenFor: func(_ context.Context, o Opening) (Session, error) { return o.Folder, nil },
			Close:   func(Session) {},
			Answer: func(Session, string, string) error {
				t.Error("the engine is asked, and its turn is over")
				return nil
			},
			Send: func(_ context.Context, s Session, m Message) <-chan Event {
				ch := make(chan Event, 4)
				defer close(ch)
				q := Question{ID: "q1", Text: "May I also edit site/money.ts? Your file limit excludes it.", Choices: []Choice{{ID: "0", Label: allow}, {ID: "1", Label: keep}, {ID: "2", Label: "Skip", No: true}}}
				if len(sent) == 0 {
					write(t, s.(string), "site/label.ts", c.turns[0]["site/label.ts"])
					write(t, s.(string), "site/node.json", c.turns[0]["site/node.json"])
					ch <- Event{Kind: Asked, Question: q}
					ch <- Event{Kind: Withdrawn, Question: Question{ID: q.ID}}
				} else if strings.Contains(m.Text, allow) {
					write(t, s.(string), "site/money.ts", "export function cents(n: number): string {\n  return \"$\" + (n / 100).toFixed(2);\n}\n")
				}
				sent = append(sent, m.Text)
				ch <- Event{Kind: Finished}
				return ch
			}}
		h = connected(n)
		t.Cleanup(h.Close)
		h.workers.Git = r.git(t)
		k := kept{Run: Run{ID: "run", Task: Task{Title: c.order}, Branch: "topic", Commit: "worker", Base: "base", Into: "main", State: RunFinished, Join: c.join}, Top: n.Folder, Owner: "run", Scope: TreeHead{Head: c.folder, Folder: c.folder}, Choice: EngineChoice{Engine: "played"}}
		if err := h.save(k); err != nil {
			t.Fatal(err)
		}
		events := h.JoinTreeAt(t.Context(), k.ID, k.decision())
		pressed := make(chan bool)
		go func() { // the user, who sees the list of jobs
			defer close(pressed)
			for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
				for _, j := range h.Jobs() {
					if j.Question == nil || j.Question.ID == "q1" {
						continue
					}
					for _, one := range j.Question.Choices {
						if one.Label == label && h.Answer(j.ID, j.Question.ID, one.ID) == nil {
							pressed <- true
							return
						}
					}
				}
				if len(h.Jobs()) == 0 {
					return
				}
			}
		}()
		for last = range events {
		}
		if !<-pressed {
			t.Fatalf("the question was gone before the user could press: %s %s", last.Kind, last.Text)
		}
		return h, r, sent, last
	}
	t.Run("and the yes counts", func(t *testing.T) {
		h, r, sent, last := press(t, allow)
		if last.Kind != Finished || len(sent) != 2 {
			t.Fatalf("%d turns, %s", len(sent), last.Text)
		}
		later := connected(h.needs) // as after a restart
		t.Cleanup(later.Close)
		later.workers.Git = h.workers.Git
		runs, err := later.SavedRuns()
		if err != nil || !strings.Contains(runs[0].Why, "As you allowed, it also changes site/money.ts") {
			t.Fatal(runs, err)
		}
		if _, _, err := later.Decide(t.Context(), "run", runs[0].Decision, true, "", nil); err != nil {
			t.Fatal(err)
		}
		if got := r.files[r.refs["main"]]["site/money.ts"]; !strings.Contains(got, "$") {
			t.Error(got)
		}
	})
	t.Run("and the other answer is told", func(t *testing.T) {
		h, _, sent, last := press(t, keep)
		if runs, err := h.SavedRuns(); last.Kind != Finished || len(sent) != 2 || !strings.Contains(sent[1], keep) || err != nil || strings.Contains(runs[0].Why, "money") {
			t.Error(last, len(sent), runs, err)
		}
	})
	t.Run("and Skip ends it", func(t *testing.T) {
		if _, _, sent, last := press(t, "Skip"); last.Kind != Finished || len(sent) != 1 {
			t.Error(last, len(sent))
		}
	})
}

// Only a clear yes to an edit lets the engine change a file that nobody requested.
func TestWhatAnAnswerAllows(t *testing.T) {
	const edit, run = "May I also edit web/web.go?", "Run this command? cat web/web.go"
	for _, c := range []struct {
		question, label string
		allowed         bool
	}{
		{edit, "Allow web/web.go", true},
		{edit, "Yes, edit web/web.go", true},
		{edit, "Yes", true},
		{edit, "Allow once", true},
		{edit, "Leave web/web.go unchanged", false},
		{edit, "Don't edit web/web.go", false},
		{edit, "Do not change web/web.go", false},
		{edit, "Keep web/web.go as it is", false},
		{edit, "No, web/web.go stays", false},
		{edit, "Allow, but not web/web.go", false},
		{edit, "Edit everything without web/web.go", false},
		{"May I leave web/web.go as it is and not edit it?", "Yes", false},
		{run, "Allow", false},
		{run, "Yes", false},
	} {
		j := &job{}
		j.allow(Question{Text: c.question, Choices: []Choice{{ID: "0", Label: c.label}}}, "0")
		if got := slices.Contains(j.allowed, "web/web.go"); got != c.allowed {
			t.Errorf("%s %s: %v", c.question, c.label, got)
		}
	}
}
