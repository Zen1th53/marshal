//go:build external

package work

import (
	"strings"
	"testing"
	"time"
)

// A paused worker keeps its session, takes no place, and goes on in it.
func TestPause(t *testing.T) {
	b := newBench(t)
	begun := make(chan string, 9)
	s := b.scripted(func(_, text string, stop <-chan struct{}) string {
		begun <- text
		if strings.HasPrefix(text, "You do") && strings.Contains(text, "The task: Long") {
			<-stop
		}
		return "Done."
	})
	b.needs.Rules = func() Rules { return Rules{AtOnce: 1, Silent: 1} }
	id := b.start(BuildOrder{Task: Task{Title: "Long"}})
	<-begun
	if err := b.Pause(id); err != nil || b.Pause(id) != nil {
		t.Fatal(err)
	}
	if r := b.run(id); !r.Paused || r.State != Running || r.Waits == "" {
		t.Errorf("%+v", r)
	}
	other := b.start(BuildOrder{Task: Task{Title: "Other"}})
	until(t, "the other one", func() bool { return b.run(other).State == RunFinished })
	if len(s.told) != 2 || b.run(id).State != Running {
		t.Errorf("it did not rest: %q", s.told)
	}
	if n := b.ResumeAll(); n != 1 {
		t.Errorf("%d", n)
	}
	until(t, "the end", func() bool { return b.run(id).State == RunFinished })
	if len(s.opened) != 2 || !strings.Contains(s.told[2], "had paused you") {
		t.Errorf("%q", s.told)
	}
	if b.Pause(id) == nil {
		t.Error("an ended worker was paused")
	}

	// Before its start, with words, and stopped while it rests.
	b.needs.Rules = func() Rules { return Rules{} }
	soon := time.Now().Add(300 * time.Millisecond)
	late := b.start(BuildOrder{Task: Task{Title: "Late"}, NotBefore: soon})
	b.PauseAll()
	time.Sleep(time.Until(soon) + 100*time.Millisecond)
	if r := b.run(late); r.Branch != "" || !r.Paused {
		t.Errorf("%+v", r)
	}
	b.Say(late, "Use one file", true)
	b.Resume(late)
	until(t, "the late one", func() bool { return b.run(late).State == RunFinished })
	if all := s.texts(); !strings.Contains(all, "Use one file") {
		t.Error(all)
	}
	third := b.start(BuildOrder{Task: Task{Title: "Long too"}})
	until(t, "the third", func() bool { return strings.Contains(s.texts(), "Long too") })
	b.Pause(third)
	b.Stop(third)
	until(t, "the stop", func() bool { return b.run(third).State == RunStopped })
}
