//go:build unix

package work

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// standing is a worker of the walk. It sends what plays gives it, in each of its answers, and then
// nothing until it is cut off. hears tells whether it ends an answer when it is asked to.
func standing(t *testing.T, hears bool, plays func(answer int, ch chan<- Event)) (h *Head, run string, sent func() []string) {
	t.Helper()
	old, oldBeat, oldPatience := standsStill, beat, patience
	standsStill, beat, patience = 60*time.Millisecond, 5*time.Millisecond, 50*time.Millisecond
	n := shop(t)
	n.Resolve = func(context.Context, Task) (TreeHead, error) {
		return TreeHead{Head: "price", Folder: "price", Revision: 1, Digest: "digest", Reference: "place"}, nil
	}
	n.CheckTree = func(context.Context, TreeChange) (string, error) { return "", nil }
	n.OpenWorker = func(context.Context, Opening, TreeHead) (Session, error) { return "worker", nil }
	var mu sync.Mutex
	var texts []string
	asked := make(chan struct{}, 8)
	n.Engine.Close = func(Session) {}
	n.Engine.Cancel = func(Session) error {
		if hears {
			asked <- struct{}{}
		}
		return nil
	}
	n.Engine.Send = func(ctx context.Context, _ Session, m Message) <-chan Event {
		mu.Lock()
		texts = append(texts, m.Text)
		answer := len(texts)
		mu.Unlock()
		ch := make(chan Event, 8)
		go func() {
			plays(answer, ch)
			select {
			case <-asked:
				ch <- Event{Kind: Finished, Stopped: true}
			case <-ctx.Done():
			}
		}()
		return ch
	}
	h = connected(n)
	var branch string
	h.workers.Git = workerGit(t, n.Folder, &branch)
	t.Cleanup(func() { h.Close(); standsStill, beat, patience = old, oldBeat, oldPatience })
	events := h.Build(context.WithoutCancel(t.Context()), BuildOrder{Task: Task{Head: "price", Title: "price/discount"}, Engine: EngineChoice{Engine: "test"}})
	run = (<-events).Job
	go func() {
		for range events {
		}
	}()
	return h, run, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string{}, texts...) }
}

func soon(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if is() {
			return
		}
	}
	t.Fatal("not seen: ", what)
}

const firstWords = "I’ll compare both versions of price/price.go and check the existing discount work before resolving the conflict."

// The first words of a worker came at once and then nothing for five minutes. Its row went on saying
// that it writes, and offered nothing.
func TestAWorkerThatStandsStillIsNotSaidToWrite(t *testing.T) {
	more := make(chan Event)
	h, _, _ := standing(t, true, func(_ int, ch chan<- Event) {
		ch <- Event{Kind: TextPiece, Text: firstWords}
		for e := range more {
			ch <- e
		}
	})
	defer close(more)
	still := func() bool { return !card(t, h).Still.IsZero() }
	if still() {
		t.Error("it stands still from the start")
	}
	news := h.Changed(t.Context())
	soon(t, "that it stands still", still)
	select {
	case <-news:
	case <-time.After(time.Second):
		t.Error("the windows are not told")
	}
	more <- Event{Kind: TextPiece, Text: "Both change Total."}
	soon(t, "that it is heard again", func() bool { return !still() })
	// A command can take long and print nothing. That is work.
	more <- Event{Kind: ActivityStep, Activity: Activity{ID: "1", Title: "go test ./...", State: ActivityStarted}}
	time.Sleep(20 * time.Millisecond)
	for end := time.Now().Add(4 * standsStill); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if still() {
			t.Fatal("a running command is said to stand still")
		}
	}
	more <- Event{Kind: ActivityStep, Activity: Activity{ID: "1", State: ActivityDone}}
	soon(t, "that it stands still after the command", still)
}

// The same click as in a conversation: the answer that does not come is ended, and the worker goes on.
func TestAStandingWorkerIsSentItsWorkAgain(t *testing.T) {
	for name, hears := range map[string]bool{"that ends its answer": true, "that does not even hear the stop": false} {
		t.Run(name, func(t *testing.T) {
			h, run, sent := standing(t, hears, func(answer int, ch chan<- Event) {
				if answer == 1 {
					ch <- Event{Kind: TextPiece, Text: firstWords}
					return
				}
				ch <- Event{Kind: TextPiece, Text: "Both are in Total now."}
				ch <- Event{Kind: Finished}
			})
			soon(t, "that it stands still", func() bool { return !card(t, h).Still.IsZero() })
			if err := h.SendAgain(run); err != nil {
				t.Fatal(err)
			}
			soon(t, "the end", func() bool { return card(t, h).State == RunFinished })
			if all := sent(); len(all) != 2 || !strings.Contains(all[1], "go on there") || strings.Contains(all[1], "paused") {
				t.Errorf("%d messages, the last %q", len(all), all[len(all)-1])
			}
			if done := card(t, h); !strings.Contains(done.Report, "Both are in Total now.") || !done.Still.IsZero() {
				t.Errorf("%+v", done)
			}
			if err := h.SendAgain(run); err == nil {
				t.Error("a worker that has ended is sent its work")
			}
		})
	}
}
