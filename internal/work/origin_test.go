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
	checkOrigin(t, "", "tasks")
	checkOrigin(t, "shop", "conversation")
	checkOrigin(t, "", "functions")
}

func checkOrigin(t *testing.T, conversation, origin string) {
	t.Helper()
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
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), conversationKey{}, conversation))
	engine, terms := EngineChoice{Engine: "played"}, Terms{}
	order := BuildOrder{Task: Task{Title: "Build catalog"}, Origin: origin}
	if conversation != "" {
		var err error
		engine, terms, err = h.termsOf(ctx, Worker, EngineChoice{}, false)
		if err != nil {
			t.Fatal(err)
		}
		order.Origin = ""
	}
	order.Engine, order.Terms = engine, terms
	cancel()
	j := &job{id: "catalog", about: about{what: "build", terms: terms}, grown: make(chan struct{})}
	if last := h.build(ctx, j, order, nil, rework.Told{}, false); !last.Stopped {
		t.Fatal(last)
	}
	next := New()
	next.Connect(n)
	defer next.Close()
	runs, err := next.SavedRuns()
	if err != nil || len(runs) != 1 || runs[0].State != RunStopped {
		t.Fatal(runs, err)
	}
	if runs[0].Conversation != conversation || runs[0].Origin != origin {
		t.Fatalf("lost order from %q in %q after restart", origin, conversation)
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

func TestMergeNoticeIdentifiesTheRun(t *testing.T) {
	var notices []Happening
	h := connected(Needs{Store: memory(), Happened: func(e Happening) { notices = append(notices, e) }})
	defer h.Close()
	// Replay the two completed deliveries at the notification boundary.
	h.happened(about{what: "merge", run: "page", title: "Add catalog"}, "finished")
	h.happened(about{what: "merge", run: "other", title: "Add catalog", chat: true, terms: Terms{conversation: "shop"}}, "finished")
	if len(notices) != 2 || notices[0].Run != "page" || notices[1].Run != "other" || notices[1].Conversation != "shop" {
		t.Fatal("cannot route identical titles", notices)
	}
}

// A tool can order a review and merge for work that started on a page.
// The tree refuses this merge even though the reviewer found nothing.
func TestReviewMergeKeepsToolConversation(t *testing.T) {
	n := shop(t)
	notice := make(chan Happening, 1)
	n.Happened = func(e Happening) {
		if e.What == "merge" {
			notice <- e
		}
	}
	n.Engine = Engine{
		OpenFor: func(context.Context, Opening) (Session, error) { return "review", nil },
		Close:   func(Session) {},
		Send: func(context.Context, Session, Message) <-chan Event {
			ch := make(chan Event, 2)
			ch <- Event{Kind: TextPiece, Text: "No findings."}
			ch <- Event{Kind: Finished}
			close(ch)
			return ch
		},
	}
	h := connected(n)
	defer h.Close()
	h.workers.Git = func(_ context.Context, _ string, args ...string) (string, string, int) {
		switch args[0] {
		case "rev-parse":
			return "worker", "", 0
		case "diff":
			if !strings.Contains(strings.Join(args, " "), "--name-only") {
				return "+import \"shop/catalog\"\n", "", 0
			}
			return "src/orders/orders.go\x00", "", 0
		case "worktree":
			return "", "", 0
		}
		t.Error(args)
		return "", "", 1
	}
	k := kept{Run: Run{ID: "orders", Origin: "tasks", State: RunFailed, Branch: "topic", Commit: "worker", Base: "base", Why: "The orders branch points sideways to catalog.", Join: []string{"main.go register orders"}}, Top: n.Folder, Scope: TreeHead{Folder: "src/orders"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	for e := range h.Review(t.Context(), ReviewOrder{Run: k.ID, Engine: EngineChoice{Engine: "played"}, Merge: true, Terms: Terms{conversation: "shop"}}) {
		if e.Kind == Failed {
			t.Fatal(e)
		}
	}
	h.wait.Wait()
	select {
	case e := <-notice:
		if e.Run != k.ID || e.Conversation != "shop" || !strings.Contains(e.Text, k.Why) {
			t.Fatal(e)
		}
	default:
		t.Fatal("missing refusal")
	}
}
