//go:build external

package work

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// The design and the requirements reach planner and worker, and a comment changes
// only the open tasks.
func TestGoalAndReplan(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	s := b.scripted(func(folder, text string, _ <-chan struct{}) string {
		switch {
		case strings.HasPrefix(text, "You design"):
			return "Use `one` file."
		case strings.HasPrefix(text, "You look at a plan"):
			return "Finding: high | Beta | too big"
		case strings.Contains(text, "There is a plan already"):
			return "Task: Beta\nHead: beta\nDo: smaller\nTask: Gamma\nHead: gamma\nDo: the rest"
		case strings.HasPrefix(text, "You plan"):
			return "Task: Alpha\nHead: alpha\nDo: a\nTask: Beta\nHead: beta\nDo: b"
		}
		put(t, folder, "a.txt", "a\n")
		return "Done."
	})
	b.needs.Known = func(task string) string { return fmt.Sprint("remembered for Alpha: ", strings.Contains(task, "Alpha")) }
	b.SaveNotes("No new modules", "")
	b.read(b.Design(ctx, PlanOrder{Text: "Make it"}))
	b.read(b.Plan(ctx, PlanOrder{Text: "Make it"}))
	b.read(b.ReviewPlan(ctx, EngineChoice{}, Mode{}))
	g, err := b.Goal()
	if err != nil || g.Design != "Use one file." || len(g.Orders) != 1 || g.Review == nil || g.Review.Findings[0].Place != "Beta" {
		t.Fatalf("%+v %v", g, err)
	}
	tasks, _ := b.Tasks()
	b.read(b.Build(ctx, BuildOrder{Task: tasks[0]}))
	if last := s.told[len(s.told)-1]; !strings.Contains(last, "No new modules") || !strings.Contains(last, "Use one file.") || !strings.Contains(last, "remembered for Alpha: true") {
		t.Errorf("%s", last)
	}
	b.read(b.Replan(ctx, PlanOrder{Text: "Split Beta"}))
	now, _ := b.Tasks()
	if len(now) != 3 || now[0] != tasks[0] || now[1].ID != tasks[1].ID || now[1].Do != "smaller" || now[2].Title != "Gamma" {
		t.Errorf("%+v", now)
	}
	if strings.Contains(s.told[len(s.told)-1], "Task: Alpha") {
		t.Error("a task that was begun was given away to be changed")
	}
}

// A design comes with the end of its stream, and is kept with the words it was ordered in.
func TestDesignIsThere(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.scripted(func(string, string, <-chan struct{}) string { return "Two pages, one list." })
	last := b.read(b.Design(ctx, PlanOrder{Text: "A small shop"}))
	if g, _ := b.Goal(); last.Design != "Two pages, one list." || g.Design != last.Design || g.DesignFor != "A small shop" {
		t.Errorf("%+v %+v", last, g)
	}
	b.SaveNotes("", "")
	if g, _ := b.Goal(); g.DesignFor != "" {
		t.Errorf("%+v", g)
	}
}
