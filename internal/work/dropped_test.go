//go:build external

package work

import (
	"context"
	"strings"
	"testing"
)

func (b *bench) lastVersions() string {
	b.t.Helper()
	runs, err := b.Runs()
	if err != nil {
		b.t.Fatal(err)
	}
	var ids []string
	for _, r := range runs {
		if r.Newer == "" {
			ids = append(ids, r.ID)
		}
	}
	return strings.Join(ids, " ")
}

// A line that the user has committed is not lost unseen when a worker repairs a refused
// merge, also when the repair was stopped and another worker went on with it.
func TestRepairKeepsTheUsersLines(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	write, wait := "one\ntask\n", false
	s := b.scripted(func(folder, text string, stop <-chan struct{}) string {
		if strings.HasPrefix(text, "You review") {
			return "No findings."
		}
		if wait {
			<-stop
			return "Not ready."
		}
		put(t, folder, "a.txt", write)
		return "Done."
	})
	_, first := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "Change a"}}))
	put(t, b.repo, "a.txt", "one\nmy own line\n")
	b.git("commit", "-q", "-am", "mine")
	if _, err := b.Accept(ctx, first.ID); err == nil {
		t.Fatal("no conflict")
	}

	wait = true
	events := b.Rework(ctx, ReworkOrder{Run: first.ID, Solve: true})
	until(t, "the repair", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.told) == 2 })
	b.StopAll()
	_, stopped := b.last(events)
	wait = false
	if stopped.State != RunStopped || !strings.Contains(s.text(1), "the user's own word") {
		t.Fatalf("%+v\n%s", stopped, s.text(1))
	}
	if b.run(first.ID).Newer != "" {
		t.Error("a stopped repair stands for the work before it")
	}

	// It goes on without a word of the conflict, and writes over the user's line.
	last, bad := b.last(b.Rework(ctx, ReworkOrder{Run: stopped.ID, Then: Then{Review: true, Merge: true}}))
	if told := s.text(2); !strings.Contains(told, "the user's own word") {
		t.Errorf("told %s", told)
	}
	if len(bad.Dropped) != 1 || bad.Dropped[0].Path != "a.txt" || len(bad.Dropped[0].Lines) != 1 || bad.Dropped[0].Lines[0] != "my own line" ||
		bad.State != RunFinished || !strings.Contains(bad.Why, "“my own line”") || !strings.Contains(last.Text, "a.txt") {
		t.Fatalf("%+v %+v", last, bad)
	}
	until(t, "the refusal", func() bool { return strings.Contains(b.run(bad.ID).Follow, "would remove lines from your branch") })
	if !strings.Contains(s.text(3), "my own line") {
		t.Error("the reviewer does not know")
	}

	// Sent back, it learns what is missing.
	write = "one\nmy own line\ntask\n"
	_, good := b.last(b.Rework(ctx, ReworkOrder{Run: bad.ID}))
	if told := s.text(4); !strings.Contains(told, "my own line") || len(good.Dropped) != 0 || good.Why != "" {
		t.Errorf("%+v\n%s", good, told)
	}
	if _, err := b.Accept(ctx, good.ID); err != nil || b.git("show", "trunk:a.txt") != "one\nmy own line\ntask" {
		t.Error(err)
	}
}
