//go:build unix

package work

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work/rework"
)

func TestStoppedOrderKeepsConversation(t *testing.T) {
	n := Needs{Folder: t.TempDir(), WorkersFolder: t.TempDir(), Store: memory(), Conversation: func(string) (Conversation, bool) { return Conversation{Engine: EngineChoice{Engine: "played"}}, true }}
	h := New()
	h.Connect(n)
	defer h.Close()
	h.workers.Git = func(_ context.Context, _ string, args ...string) (string, string, int) {
		switch args[1] {
		case "--show-toplevel":
			return n.Folder, "", 0
		case "--show-prefix":
			return "", "", 0
		case "--verify":
			return "base", "", 0
		case "--quiet":
			return "main", "", 0
		}
		t.Fatal(args)
		return "", "", 1
	}
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), conversationKey{}, "shop"))
	engine, terms, err := h.termsOf(ctx, Worker, EngineChoice{}, false)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	j := &job{id: "catalog", about: about{what: "build", terms: terms}, grown: make(chan struct{})}
	if last := h.build(ctx, j, BuildOrder{Task: Task{Title: "Build catalog"}, Engine: engine, Terms: terms}, nil, rework.Told{}, false); !last.Stopped {
		t.Fatal(last)
	}
	next := New()
	next.Connect(n)
	defer next.Close()
	runs, err := next.SavedRuns()
	if err != nil || len(runs) != 1 || runs[0].State != RunStopped {
		t.Fatal(runs, err)
	}
	if runs[0].Conversation != "shop" {
		t.Fatal("lost the ordering conversation")
	}
}

func TestWorkerCardReply(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	j := &job{id: "catalog", about: about{what: "build", terms: Terms{ask: true}}}
	reply, err := begun(ctx, j, nil, "A worker has started.")
	if err != nil || !strings.Contains(reply, "Start") || !strings.Contains(reply, "Not now") || strings.Contains(reply, "Yes") {
		t.Fatal(reply, err)
	}
}

func TestWorkerWaitIsNotWork(t *testing.T) {
	n := shop(t)
	n.Rules = func() Rules { return Rules{AtOnce: 1} }
	h := connected(n)
	defer h.Close()
	h.taken["catalog"] = "played"
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	started := make(chan struct{})
	j, err := h.begin(ctx, about{what: "build", title: "orders"}, func(ctx context.Context, j *job) Event {
		k := kept{Run: Run{ID: j.id, Started: j.began, State: Running, Task: Task{Title: "orders"}}, Scope: TreeHead{Folder: "src/orders"}}
		if err := h.save(k); err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		if ok, why := h.waitTurn(ctx, j, BuildOrder{}, "played", &k); !ok {
			return Event{Kind: Failed, Text: why}
		}
		close(started)
		<-ctx.Done()
		return Event{Kind: Finished, Stopped: true}
	})
	if err != nil {
		t.Fatal(err)
	}
	stream := j.watch(ctx, false)
	if e := <-stream; e.Kind != Progress {
		t.Fatal(e)
	}
	asked, stop := context.WithCancel(ctx)
	stop()
	reply, err := begun(asked, j, nil, "A worker has started.")
	if err != nil || !strings.Contains(reply, "Waits for a free place") || strings.Contains(reply, "has started") {
		t.Error(reply, err)
	}
	if status := h.hands(); !strings.Contains(status, "Waits for a free place") {
		t.Error(status)
	}
	permit := time.Now()
	h.leave("catalog")
	h.wake()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("worker did not start")
	}
	jobs := h.Jobs()
	runs, err := h.SavedRuns()
	if err != nil || len(jobs) != 1 || len(runs) != 1 {
		t.Fatal(jobs, runs, err)
	}
	if jobs[0].Started.Before(permit) || runs[0].Started.Before(permit) {
		t.Error("worker time includes the queue")
	}
}
