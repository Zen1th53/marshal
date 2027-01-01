//go:build unix

package work

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/language"
	"github.com/Zen1th53/marshal/internal/work/tools"
)

func shop(t *testing.T) Needs {
	folder := t.TempDir()
	for _, name := range []string{"accounts", "orders", "orders/otp", "orders-old"} {
		dir := filepath.Join(folder, "src", name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		put(t, dir, "node.json", `{"address":"`+name+`"}`)
	}
	return Needs{Folder: folder, WorkersFolder: t.TempDir(), Store: memory(),
		Tree: func() (bool, string, error) { return true, "Keep old code in place.", nil },
		BranchProtocol: func(folder, card string, files []string) string {
			return "Import only your direct children. For the smallest call or registration, add or update node.json. Branch " + folder + " with card " + card + " and files " + strings.Join(files, ", ")
		},
		Resolve: func(_ context.Context, task Task) (TreeHead, error) {
			if _, err := os.Stat(filepath.Join(folder, "src", task.Head, "node.json")); err != nil {
				return TreeHead{}, placeChanged
			}
			return TreeHead{Head: task.Head, Folder: "src/" + task.Head, Revision: 4, Digest: "shop", Reference: "selection"}, nil
		},
		OpenWorker: func(context.Context, Opening, TreeHead) (Session, error) {
			return nil, errors.New("No worker expected.")
		},
		CheckTree: func(context.Context, TreeChange) (string, error) { return "", nil },
	}
}

func TestShopReservations(t *testing.T) {
	n := shop(t)
	n.Rules = func() Rules { return Rules{AtOnce: 3} }
	open := func() *Head { h := New(); h.Connect(n); t.Cleanup(h.Close); return h }
	h := open()
	live := open()
	lock, err := live.hold()
	if err != nil {
		t.Fatal(err)
	}
	makeRun := func(name string) kept {
		return kept{Run: Run{ID: newID(), State: Running}, Scope: TreeHead{Folder: "src/" + name}, Lock: lock}
	}
	try := func(h *Head, k *kept, want bool) {
		t.Helper()
		why, err := h.reserve(k, "engine", Rules{AtOnce: 3})
		if err != nil || (why == "") != want {
			t.Fatalf("%s: wait %q, error %v", k.Scope.Folder, why, err)
		}
	}
	orders := makeRun("orders")

	try(h, &orders, true)
	for _, head := range []string{"orders", "orders/otp", "accounts", "orders-old"} {
		k := makeRun(head)
		try(h, &k, head == "accounts" || head == "orders-old")
	}
	root := makeRun("root")
	root.Scope.Folder = "."
	try(h, &root, false)
	orders.State, orders.Branch = RunFailed, "repair"
	if err := h.save(orders); err != nil {
		t.Fatal(err)
	}
	live.Close()
	h.Close()
	next := open()
	child := makeRun("orders/otp")
	try(next, &child, false)
	repair := makeRun("orders")
	repair.From = orders.ID
	try(next, &repair, true)
	repair.State, repair.Branch = RunFinished, "repaired"
	if err := next.save(repair); err != nil {
		t.Fatal(err)
	}
	try(next, &child, false)
	j := &job{id: child.ID, grown: make(chan struct{})}
	waiting := j.grown
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	started := make(chan bool, 1)
	go func() { ok, _ := next.waitTurn(ctx, j, BuildOrder{}, "engine", &child); started <- ok }()
	select {
	case <-waiting:
	case <-ctx.Done():
		t.Fatal("no waiting message")
	}
	if _, err := next.Decline(t.Context(), repair.ID); err != nil {
		t.Fatal(err)
	}
	if !<-started {
		t.Fatal("child did not start after discard")
	}
}

func TestConcurrentAdmission(t *testing.T) {
	n := shop(t)
	start := make(chan struct{})
	results := make(chan bool, 2)
	for _, folder := range []string{"src/orders/otp", "src/orders"} {
		h := New()
		h.Connect(n)
		t.Cleanup(h.Close)
		go func() {
			<-start
			k := kept{Run: Run{ID: newID(), Branch: "pending", State: RunFinished}, Scope: TreeHead{Folder: folder}}
			why, err := h.reserve(&k, "engine", Rules{})
			if err != nil {
				t.Error(err)
			}
			results <- why == ""
		}()
	}
	close(start)
	if <-results == <-results {
		t.Fatal("exactly one overlapping request should start")
	}
}

func TestShopPlanAndChat(t *testing.T) {
	n := shop(t)
	n.ReplyLanguage = func() string { return "Answer in Russian." }
	n.Conversation = func(string) (Conversation, bool) { return Conversation{}, false }
	answer := "Task: Sign in\nHead: accounts\nDo: sign in\nTask: Pay\nHead: orders\nDo: pay"
	n.Engine = Engine{
		OpenFor: func(context.Context, Opening) (Session, error) { return "planner", nil },
		Close:   func(Session) {},
		Send: func(_ context.Context, _ Session, m Message) <-chan Event {
			checkReplyLanguage(t, m.Text)
			if strings.Count(m.Text, "Keep old code in place.") != 1 || strings.HasPrefix(m.Text, "You plan") && !strings.Contains(m.Text, "exactly one head") {
				t.Error(m.Text)
			}
			ch := make(chan Event, 2)
			ch <- Event{Kind: TextPiece, Text: answer}
			ch <- Event{Kind: Finished}
			close(ch)
			return ch
		},
	}
	h := New()
	h.Connect(n)
	defer h.Close()
	run := func() Event {
		var last Event
		for last = range h.Plan(t.Context(), PlanOrder{Text: "Open the shop with a catalog", Engine: EngineChoice{Engine: "test"}, Reference: "selection"}) {
		}
		return last
	}
	if last := run(); last.Kind != Finished {
		t.Fatal(last)
	}
	choice := EngineChoice{Engine: "test"}
	answer = "Use a catalog."
	for last := range h.Design(t.Context(), PlanOrder{Text: "Open the shop with a catalog", Engine: choice}) {
		if last.Kind == Failed {
			t.Fatal(last)
		}
	}
	answer = "No findings."
	for last := range h.ReviewPlan(t.Context(), choice, Mode{}) {
		if last.Kind == Failed {
			t.Fatal(last)
		}
	}
	for _, answer = range []string{"Task: Missing", "Task: Both\nHead: orders\nHead: accounts", "Task: Bad\nHead: ../orders"} {
		if run().Kind != Failed {
			t.Fatal(answer)
		}
	}
	text, revision, _ := h.TasksText()
	tasks, err := h.SaveTasksText(text, revision)
	if err != nil || len(tasks) != 2 || tasks[0].Head != "accounts" || tasks[1].Head != "orders" || tasks[1].Reference != "selection" || strings.Contains(text, "selection") {
		t.Fatal(tasks, err)
	}
	if !strings.Contains(guide, "no default limit") || strings.Contains(guide, "Send every change") || strings.Contains(guide, "read-only yourself") || !strings.Contains(guide, "edit files and run commands yourself") {
		t.Fatal(guide)
	}
	_, err = h.toolBuild(t.Context(), tools.Call{"engine": []byte(`"test"`), "head": []byte(`"orders"`), "reference": []byte(`"stale"`), "order": []byte(`"Pay"`)})
	if !errors.Is(err, placeChanged) {
		t.Fatal(err)
	}
}

func TestShopWorkerMessages(t *testing.T) {
	n := shop(t)
	n.ReplyLanguage = func() string { return "Answer in Russian." }
	h := New()
	var sent []string
	n.OpenWorker = func(_ context.Context, o Opening, b TreeHead) (Session, error) {
		if b.Reference != "selection" || b.Folder != "src/orders" {
			t.Error(b)
		}
		return o.Folder, nil
	}
	n.Engine.Close = func(Session) {}
	n.Engine.Send = func(_ context.Context, _ Session, m Message) <-chan Event {
		sent = append(sent, m.Text)
		ch := make(chan Event, 1)
		ch <- Event{Kind: Finished}
		close(ch)
		return ch
	}
	h.Connect(n)
	defer h.Close()
	scope, err := h.resolve(t.Context(), Task{Head: "orders"})
	if err != nil {
		t.Fatal(err)
	}
	for _, old := range []earlier{{}, {key: "session", text: "Open again"}} {
		j := &job{about: about{what: "build"}, branch: "work/orders", scope: scope, grown: make(chan struct{}), heard: time.Now()}
		j.words = []said{{text: "One more"}}
		_, last := h.converseFrom(t.Context(), j, old, Worker, n.Folder, EngineChoice{}, h.replyLanguage(language.Of("Open the shop with a catalog")), Message{Text: "Fresh"})
		if last.Kind != Finished {
			t.Fatal(last)
		}
	}
	if len(sent) != 4 || !strings.HasPrefix(sent[0], "Fresh") || !strings.HasPrefix(sent[2], "Open again") || !strings.HasPrefix(sent[3], "One more") {
		t.Fatal(sent)
	}
	for _, m := range sent {
		checkReplyLanguage(t, m)
		if strings.Contains(m, "leave it alone") || !strings.Contains(m, "Git branch is work/orders") || !strings.Contains(m, "Keep old code in place.") || !strings.Contains(m, "smallest call or registration") || !strings.Contains(m, "Branch src/orders with card src/orders/node.json") || !strings.Contains(m, "Import only your direct children") || !strings.Contains(m, "add or update node.json") {
			t.Error(m)
		}
	}
	if got := joins(nil, "Done.\nJoin: src/node.json needs orders\n"); len(got) != 1 || got[0] != "src/node.json needs orders" {
		t.Fatal(got)
	}
}

func connectionGit(t *testing.T, files ...string) func(context.Context, string, ...string) (string, string, int) {
	return func(_ context.Context, _ string, args ...string) (string, string, int) {
		switch args[0] {
		case "merge-tree":
			if args[2] == "combined" && args[3] == "prepared" {
				return "applied", "", 0
			}
		case "commit-tree":
			if args[1] == "applied" && args[3] == "combined" {
				return "joined", "", 0
			}
		case "show": // no card is in it
			if args[1] == "applied:src/node.json" {
				return "", "", 128
			}
		case "diff-tree":
			if slices.Contains(args, "--diff-filter=A") {
				return "", "", 0 // no first card
			}
			if args[len(args)-2] == "combined" && args[len(args)-1] == "joined" {
				var out string
				for _, file := range files {
					out += "M\x00" + file + "\x00"
				}
				return out, "", 0
			}
		}
		t.Fatalf("unexpected connection step %v", args)
		return "", "", 1
	}
}

func TestCombinedTreeBeforeDelivery(t *testing.T) {
	n := shop(t)
	outside := errors.New("The worker changed accounts outside orders.")
	n.CheckTree = func(_ context.Context, c TreeChange) (string, error) {
		if len(c.OrderedFiles) != 1 || c.OrderedFiles[0] != "src/main.go" || c.Scope.Folder != "src/orders" || !c.Joining || c.Base != "target" || c.BeforeJoin != "combined" || c.Result != "joined" {
			t.Error(c)
		}
		return "", outside
	}
	h := New()
	h.Connect(n)
	defer h.Close()
	h.workers.Git = connectionGit(t, "card", "entry")
	k := kept{Joined: "prepared", Run: Run{Task: Task{Do: "Change src/main.go."}, Join: []string{"card", "entry"}}, ConnectBranch: new(true), Scope: TreeHead{Folder: "src/orders"}}
	git := func(_ context.Context, _ string, args ...string) (string, string, int) {
		switch args[0] {
		case "rev-parse":
			if strings.Contains(args[3], "main") {
				return "target", "", 0
			}
			return "worker", "", 0
		case "merge-base":
			return "", "", 1
		case "merge-tree":
			return "tree", "", 0
		case "commit-tree":
			return "combined", "", 0
		default:
			t.Fatalf("unexpected delivery step %v", args)
			return "", "", 1
		}
	}
	_, err := deliver.Merge(t.Context(), git, nil, n.Folder, "work", "main", "Join", "worker", func(base, result string) (string, error) { return h.checkedTree(t.Context(), &k, base, result, true) })
	if !errors.Is(err, outside) || len(k.Join) != 2 || k.Join[0] != "card" || k.Join[1] != "entry" {
		t.Fatal(err)
	}
}

func TestOrdinaryPlanAndWorker(t *testing.T) {
	n := shop(t)
	n.Tree = func() (bool, string, error) { return false, "", nil }
	n.Resolve = nil
	n.OpenWorker = nil
	n.CheckTree = nil
	n.Engine = Engine{
		OpenFor: func(_ context.Context, o Opening) (Session, error) { return o.Role, nil },
		Close:   func(Session) {},
		Send: func(_ context.Context, s Session, m Message) <-chan Event {
			if strings.Contains(m.Text, "tree_find") || strings.Contains(m.Text, "Head:") || strings.Contains(m.Text, "Your branch starts") {
				t.Error(m.Text)
			}
			ch := make(chan Event, 2)
			if s == Planner {
				ch <- Event{Kind: TextPiece, Text: "Task: Pay\nDo: Take payment"}
			}
			ch <- Event{Kind: Finished}
			close(ch)
			return ch
		},
	}
	h := New()
	h.Connect(n)
	defer h.Close()
	var last Event
	for last = range h.Plan(t.Context(), PlanOrder{Text: "Shop", Engine: EngineChoice{Engine: "test"}}) {
	}
	tasks, err := h.Tasks()
	if last.Kind != Finished || err != nil || len(tasks) != 1 || tasks[0].Head != "" {
		t.Fatal(last, tasks, err)
	}
	k := kept{Run: Run{ID: "ordinary"}}
	if why, err := h.reserve(&k, "test", Rules{}); err != nil || why != "" || k.Owner != "" {
		t.Fatal(why, err, k)
	}
	j := &job{about: about{what: "build"}, grown: make(chan struct{}), heard: time.Now()}
	_, last = h.converseFrom(t.Context(), j, earlier{}, Worker, n.Folder, EngineChoice{}, language.Language{}, Message{Text: "Pay"})
	if last.Kind != Finished {
		t.Fatal(last)
	}
	for _, joining := range []bool{false, true} {
		if got, err := h.checkedTree(t.Context(), &k, "base", "result", joining); err != nil || got != "result" {
			t.Fatal(got, err)
		}
	}
}

func TestUnclearRun(t *testing.T) {
	const sentence = "Could not check the import in orders."
	n := shop(t)
	n.CheckTree = func(context.Context, TreeChange) (string, error) { return sentence, nil }
	h := New()
	h.Connect(n)
	defer h.Close()
	k := kept{Run: Run{ID: "orders", Branch: "work"}, Scope: TreeHead{Folder: "src/orders"}}
	if _, err := h.checkedTree(t.Context(), &k, "base", "worker", false); err != nil {
		t.Fatal(err)
	}
	if last := h.endRun(k, Event{Kind: Finished}); last.Kind != Finished {
		t.Fatal(last)
	}
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 || runs[0].State != RunFinished || runs[0].Unclear != sentence || !strings.Contains(result(runs[0]), sentence) {
		t.Fatal(runs, err)
	}
	events, err := h.lastEvents()
	if err != nil || len(events) != 1 || events[0].Run != k.ID || events[0].Text != sentence {
		t.Fatal(events, err)
	}
}

func TestChoosePlaceAfterRefusal(t *testing.T) {
	n := shop(t)
	n.CheckTree = func(_ context.Context, c TreeChange) (string, error) {
		if c.Scope.Reference != "selection" {
			return "", placeChanged
		}
		return "", nil
	}
	h := New()
	h.Connect(n)
	defer h.Close()
	k := kept{Run: Run{ID: "pay", Task: Task{Head: "orders", Reference: "old"}, Branch: "work", State: RunFinished}, Scope: TreeHead{Head: "orders", Folder: "src/orders", Reference: "old"}, Owner: "pay"}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	if _, err := h.checkedTree(t.Context(), &k, "target", "combined", true); !errors.Is(err, placeChanged) {
		t.Fatal(err)
	}
	view, err := h.SavedRuns()
	if err != nil || len(view) != 1 {
		t.Fatal(view, err)
	}
	shown := view[0].Decision
	if _, err := h.ChoosePlace(t.Context(), k.ID, shown, "wrong"); !errors.Is(err, placeChanged) {
		t.Fatal(err)
	}
	next, err := h.ChoosePlace(t.Context(), k.ID, shown, "selection")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := h.ChoosePlace(t.Context(), k.ID, shown, "selection"); !errors.Is(err, staleDecision) || got != "" {
		t.Error("accepted a stale place choice", err)
	}
	view, err = h.SavedRuns()
	if err != nil || len(view) != 1 || next == shown || view[0].Decision != next {
		t.Fatal("missing updated decision", err)
	}
	saved, err := h.load(k.ID)
	if err != nil || saved.Task.Reference != "selection" || saved.Owner != k.Owner || saved.Scope.Revision != 4 {
		t.Fatal(saved, err)
	}
	if got, err := h.checkedTree(t.Context(), &saved, "target", "combined", true); err != nil || got != "combined" {
		t.Fatal(got, err)
	}
}

func TestEntryChoice(t *testing.T) {
	for _, connect := range []bool{false, true} {
		n := shop(t)
		h := New()
		h.Connect(n)
		defer h.Close()
		k := kept{Run: Run{ID: "pay", Branch: "work", State: RunFinished}, Scope: TreeHead{Folder: "src/orders"}}
		k.keepReport(strings.Repeat("a", mostReport) + "\nJoin: main.go calls orders")
		if err := h.save(k); err != nil {
			t.Fatal(err)
		}
		runs, err := h.SavedRuns()
		if err != nil || len(runs) != 1 || len(runs[0].Join) != 1 || runs[0].Connection == nil || runs[0].Connection.Connect != "Connect the branch" || runs[0].Connection.Separate != "Keep separate" {
			t.Fatal(runs, err)
		}
		if _, err := h.checkedTree(t.Context(), &k, "target", "combined", true); err == nil {
			t.Fatal("joined without a click")
		}
		if err := h.AnswerJoin(k.ID, "", connect); !errors.Is(err, staleDecision) {
			t.Fatal(err)
		}
		if err := h.AnswerJoin(k.ID, runs[0].Decision, connect); err != nil {
			t.Fatal(err)
		}
		saved, err := h.load(k.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(saved.Join) != 1 || saved.Join[0] != "main.go calls orders" || saved.ConnectBranch == nil || *saved.ConnectBranch != connect {
			t.Fatal("wrong saved request", saved.Join)
		}
		want := "combined"
		if connect {
			if _, err := h.checkedTree(t.Context(), &saved, "target", "combined", true); err == nil {
				t.Fatal("accepted a connection without a prepared result")
			}
			h.workers.Git = connectionGit(t, "main.go")
			saved.Joined = "prepared"
			want = "joined"
		}
		if got, err := h.checkedTree(t.Context(), &saved, "target", "combined", true); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
}

func TestPostponedBranchAndWithdrawnQuestion(t *testing.T) {
	n := shop(t)
	resolve := n.Resolve
	skipped := 0
	n.Resolve = func(ctx context.Context, task Task) (TreeHead, error) {
		if task.Head == "cart" {
			skipped++
			return TreeHead{}, ErrBranchDeferred
		}
		return resolve(ctx, task)
	}
	stream := make(chan Event, 5)
	stream <- Event{Kind: Asked, Question: Question{ID: "first"}}
	stream <- Event{Kind: Asked, Question: Question{ID: "second"}}
	stream <- Event{Kind: Withdrawn, Question: Question{ID: "first"}}
	n.Engine = Engine{
		OpenFor: func(context.Context, Opening) (Session, error) { return "planner", nil },
		Send:    func(context.Context, Session, Message) <-chan Event { return stream },
		Answer: func(_ Session, q, c string) error {
			if q != "second" {
				t.Error(q)
			}
			return nil
		},
		Close: func(Session) {}, Cancel: func(Session) error { return nil },
	}
	h := New()
	h.Connect(n)
	defer h.Close()
	var last Event
	withdrawn := false
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for last = range h.Plan(ctx, PlanOrder{Text: "Shop", Engine: EngineChoice{Engine: "played"}}) {
		if last.Kind != Withdrawn {
			continue
		}
		withdrawn = true
		jobs := h.Jobs()
		if last.Question.ID != "first" || len(jobs) != 1 || jobs[0].Question == nil || jobs[0].Question.ID != "second" {
			t.Error(jobs, last)
		}
		if err := h.Answer(last.Job, "first", "yes"); err == nil || !strings.Contains(err.Error(), "not open") {
			t.Error(err)
		}
		if err := h.Answer(last.Job, "second", "no"); err != nil {
			t.Error(err)
		}
		stream <- Event{Kind: TextPiece, Text: "Task: Pay\nHead: orders\nTask: Add\nHead: cart\nTask: Remove\nHead: cart\nTask: Login\nHead: accounts"}
		stream <- Event{Kind: Finished}
		close(stream)
	}
	tasks, err := h.Tasks()
	if !withdrawn || last.Kind != Finished || skipped != 1 || err != nil || len(tasks) != 2 || tasks[0].Head != "orders" || tasks[1].Head != "accounts" {
		t.Fatal(last, skipped, tasks, err)
	}
}

func TestConnectBeforeDelivery(t *testing.T) {
	playConnection(t, "src/orders", "main.go", "calls orders", "M")
}

func TestReviewEndsDuringConnection(t *testing.T) {
	playConnection(t, "src/catalog", "src/main.go", "display catalog.List", "M")
}

func TestConnectImportedFunction(t *testing.T) {
	playConnection(t, "site/discount", "site/label.ts", "apply the discount", "M")
}

func TestConnectCards(t *testing.T) {
	t.Run("root", func(t *testing.T) {
		playConnection(t, "src", "src/node.json", `add "imports": ["catalog"] to the root card`, "M")
	})
	t.Run("parent", func(t *testing.T) {
		playConnection(t, "site/give_discount_ten", "site/node.json", "add child give_discount_ten", "A")
	})
}

func playConnection(t *testing.T, folder, path, change, status string) {
	request := path + " " + change
	base, before := "target", "worker"
	content := "connected"
	if path == "main.go" {
		base, before = "old", "preview"
		content = "basket and orders"
	}
	switch path {
	case "site/label.ts":
		content = `import { off } from "./discount/index.js";
export const label = off(3);`
	case "src/node.json":
		content = `{"imports":["catalog"]}`
	case "site/node.json":
		content = `{"children":["give_discount_ten"]}`
	}
	n := shop(t)
	n.ReplyLanguage = func() string { return "Answer in Russian." }
	h := New()
	review := func() Event {
		var last Event
		for last = range h.Review(t.Context(), ReviewOrder{Run: "pay", Engine: EngineChoice{Engine: "played"}}) {
		}
		return last
	}
	during := path == "src/main.go"
	n.Engine = Engine{
		OpenFor: func(_ context.Context, o Opening) (Session, error) {
			if o.Role == Reviewer {
				return Reviewer, nil
			}
			if o.Role != Worker || o.Engine.Engine != "played" || o.Folder == n.Folder {
				t.Error(o)
			}
			return o.Folder, nil
		},
		Send: func(_ context.Context, s Session, m Message) <-chan Event {
			checkReplyLanguage(t, m.Text)
			if s == Reviewer {
				if !strings.Contains(m.Text, "Keep old code in place.") || !strings.Contains(m.Text, "src/catalog") || !strings.Contains(m.Text, "Git branch work") {
					t.Error("missing branch in review")
				}
				if strings.Contains(m.Text, "+catalog.List()") && (!strings.Contains(m.Text, "authorized connection") || !strings.Contains(m.Text, "src/main.go")) {
					t.Error("review attributes the root edit to the catalog worker")
				}
				ch := make(chan Event, 2)
				ch <- Event{Kind: TextPiece, Text: "No findings."}
				ch <- Event{Kind: Finished}
				close(ch)
				return ch
			}
			if !h.folders.TryLock() {
				t.Error("folder lock held")
			} else {
				h.folders.Unlock()
			}
			unlock, err := h.projectLock()
			if err != nil {
				t.Error(err)
			} else {
				unlock()
			}
			if !strings.Contains(m.Text, "Keep old code in place.") || !strings.Contains(m.Text, "detached") || !strings.Contains(m.Text, "smallest call or registration") || !strings.Contains(m.Text, request) || !strings.Contains(m.Text, "add or update node.json") {
				t.Error(m.Text)
			}
			if err := os.MkdirAll(filepath.Dir(filepath.Join(s.(string), path)), 0700); err != nil {
				t.Error(err)
			}
			if path == "main.go" {
				if data, err := os.ReadFile(filepath.Join(s.(string), path)); err != nil || string(data) != "basket" {
					t.Error("missing accepted basket connection", string(data), err)
				}
			}
			put(t, s.(string), path, content)
			if during {
				during = false
				if last := review(); last.Kind != Finished {
					t.Error(last)
				}
			}
			ch := make(chan Event, 1)
			ch <- Event{Kind: Finished}
			close(ch)
			return ch
		},
		Close: func(Session) {},
	}
	checked := 0
	n.CheckTree = func(_ context.Context, c TreeChange) (string, error) {
		checked++
		if c.BeforeJoin == "" && c.Result == "combined" {
			return "", nil
		}
		if c.Base == "target" && c.BeforeJoin == before && c.Result == "prepared" || c.BeforeJoin == "combined" && c.Result == "final" {
			return "", nil
		}
		t.Error(c)
		return "", placeChanged
	}
	h.Connect(n)
	defer h.Close()
	file := path
	h.workers.Git = func(_ context.Context, dir string, args ...string) (string, string, int) {
		switch args[0] {
		case "diff":
			if strings.Contains(strings.Join(args, " "), "--name-only") {
				if args[len(args)-2] == "prepared" {
					if args[len(args)-3] == "prepared^" {
						return "src/main.go\x00", "", 0
					}
					return "src/catalog/catalog.go\x00src/main.go\x00", "", 0
				}
				return "src/catalog/catalog.go\x00", "", 0
			}
			if args[len(args)-2] == "prepared" {
				return "+func List() {}\n+catalog.List()", "", 0
			}
			return "+func List() {}", "", 0
		case "rev-parse":
			if args[3] == "refs/heads/main^{commit}" {
				return "target", "", 0
			}
			return "worker", "", 0
		case "worktree":
			if args[1] == "add" && status == "M" {
				copyDir := args[len(args)-2]
				if err := os.MkdirAll(filepath.Dir(filepath.Join(copyDir, path)), 0700); err != nil {
					t.Error(err)
				}
				data := "{}"
				if args[len(args)-1] == "preview" {
					data = "basket"
				}
				put(t, copyDir, path, data)
			}
			return "", "", 0
		case "add":
			if data, err := os.ReadFile(filepath.Join(dir, path)); err != nil || string(data) != content {
				t.Error(err)
			}
			return "", "", 0
		case "write-tree":
			return "edits", "", 0
		case "commit-tree":
			if args[1] == "both" && args[3] == "target" && args[5] == "worker" {
				return "preview", "", 0
			}
			if args[1] == "edits" && args[3] == before {
				return "prepared", "", 0
			}
			if args[1] == "applied" && args[3] == "combined" {
				return "final", "", 0
			}
		case "show":
			if path == "site/label.ts" {
				if strings.HasSuffix(args[1], "site/node.json") {
					return `{"children":["discount"]}`, "", 0
				}
				if args[1] == "prepared:"+path || args[1] == "final:"+path {
					return content, "", 0
				}
				return "export const label = 3;", "", 0
			}
			if strings.HasSuffix(args[1], "site/main.js") {
				if strings.HasPrefix(args[1], "prepared:") || strings.HasPrefix(args[1], "final:") {
					return "register(give_discount_ten)", "", 0
				}
				return "start()", "", 0
			}
			if path == "src/main.go" {
				if strings.HasSuffix(args[1], "node.json") {
					return `{"children":["catalog"]}`, "", 0
				}
				if strings.HasPrefix(args[1], "prepared:") || strings.HasPrefix(args[1], "final:") {
					return "package main\nimport \"shop/src/catalog\"\nfunc main(){catalog.List()}", "", 0
				}
				return "package main", "", 0
			}
			if path == "src/node.json" && args[1] == before+":"+path {
				return `{"children":[]}`, "", 0 // the card that the engine changed
			}
			return content, "", 0
		case "diff-tree":
			if slices.Contains(args, "--diff-filter=A") {
				return "", "", 0 // it has no branch to name beside this one
			}
			changes := status + "\x00" + file + "\x00"
			if path == "site/node.json" {
				changes += "M\x00site/main.js\x00"
			}
			return changes, "", 0
		case "merge-tree":
			if args[len(args)-2] == "target" && args[len(args)-1] == "worker" {
				return "both", "", 0
			}
			if args[2] == "combined" && args[3] == "prepared" {
				return "applied", "", 0
			}
		}
		t.Error(args)
		return "", "", 1
	}
	k := kept{Run: Run{ID: "pay", Base: base, Into: "main", Branch: "work", State: RunFinished, Commit: "worker"}, Scope: TreeHead{Folder: folder}, Choice: EngineChoice{Engine: "played"}, Top: n.Folder, Owner: "pay"}
	k.keepReport("Done.\nJoin: " + request)
	if path == "site/node.json" {
		k.keepReport("Join: site/main.js register give_discount_ten")
	}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	view, err := h.SavedRuns()
	if err != nil || len(view) != 1 {
		t.Fatal(view, err)
	}
	click := func(decision string) Event {
		var last Event
		for last = range h.JoinTreeAt(t.Context(), k.ID, decision) {
		}
		return last
	}
	if last := click(""); last.Kind != Failed || last.Text != staleDecision.Error() {
		t.Fatal(last)
	}
	if last := click(view[0].Decision); last.Kind != Finished || last.Job == k.ID {
		t.Fatal(last)
	}
	saved, err := h.load(k.ID)
	if err != nil || saved.Joined != "prepared" || saved.Commit != "worker" {
		t.Fatal(saved, err)
	}
	if got, err := h.checkedTree(t.Context(), &saved, "target", "combined", true); err != nil || got != "final" || checked != 2 {
		t.Fatal(got, err, checked)
	}
	if path == "src/main.go" {
		if saved.Review != nil || saved.ReviewWhy == "" {
			t.Fatal("the review of the worker alone still covers the connection")
		}
		if last := review(); last.Kind != Finished {
			t.Fatal(last)
		}
	}
	saved.Review = &Review{}
	saved.ReviewTip = "worker"
	if err := h.save(saved); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Accept(t.Context(), k.ID); err == nil || !strings.Contains(err.Error(), "changed after review") {
		t.Fatal(err)
	}
	if err := h.UndoJoin(k.ID, view[0].Decision); !errors.Is(err, staleDecision) {
		t.Fatal("old click undid the new connection", err)
	}
	current, err := h.SavedRuns()
	if err != nil || len(current) != 1 || !current[0].CanUndoJoin {
		t.Fatal(current, err)
	}
	if err := h.UndoJoin(k.ID, current[0].Decision); err != nil {
		t.Fatal(err)
	}
	if err := h.setJoin(saved, saved.JoinJob, "late"); !errors.Is(err, staleDecision) {
		t.Fatal(err)
	}
	file = "other.go"
	if last := click(view[0].Decision); last.Kind != Failed || last.Text != staleDecision.Error() {
		t.Fatal(last)
	}
	view, err = h.SavedRuns()
	if err != nil || len(view) != 1 {
		t.Fatal(view, err)
	}
	if last := click(view[0].Decision); last.Kind != Failed || last.Text == staleDecision.Error() {
		t.Fatal(last)
	}
	if err := h.AnswerJoin(k.ID, view[0].Decision, false); err != nil {
		t.Fatal(err)
	}
	separate, err := h.load(k.ID)
	if err != nil || separate.Joined != "" {
		t.Fatal(separate, err)
	}
	if got, err := h.checkedTree(t.Context(), &separate, "target", "combined", true); got != "combined" || err != nil {
		t.Fatal(got, err)
	}
}

func TestConnectAfterReplacement(t *testing.T) {
	h := New()
	h.Connect(Needs{Folder: t.TempDir(), WorkersFolder: t.TempDir(), Store: memory()})
	defer h.Close()
	original := Run{ID: "original", Branch: "first", State: RunFinished, Commit: "worker", Base: "base", Join: []string{"main.go calls orders"}}
	if err := h.save(kept{Run: original, Scope: TreeHead{Folder: "orders"}}); err != nil {
		t.Fatal(err)
	}
	view, err := h.SavedRuns()
	if err != nil || len(view) != 1 {
		t.Fatal(view, err)
	}
	replacement := Run{ID: "replacement", From: original.ID, Branch: "second", Base: "base", State: RunFinished}
	if err := h.save(kept{Run: replacement}); err != nil {
		t.Fatal(err)
	}
	if err := h.AnswerJoin(original.ID, view[0].Decision, false); !errors.Is(err, staleDecision) {
		t.Errorf("keep separate after replacement: %v", err)
	}
	var last Event
	for last = range h.JoinTreeAt(t.Context(), original.ID, view[0].Decision) {
	}
	if last.Kind != Failed || last.Text != staleDecision.Error() {
		t.Fatal(last)
	}
}

func TestRefusalKeepsDecision(t *testing.T) {
	h := connected(shop(t))
	defer h.Close()
	k := kept{Run: Run{ID: "pay", Branch: "work", State: RunFinished}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	shown, err := h.SavedRuns()
	if err != nil || len(shown) != 1 {
		t.Fatal(shown, err)
	}
	k.Refused, k.InTheWay = true, []string{"orders.go"}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	after, err := h.SavedRuns()
	if err != nil || len(after) != 1 || after[0].Decision != shown[0].Decision || len(after[0].InTheWay) != 1 {
		t.Fatal("refusal invalidated the displayed choice or lost the file list", err)
	}
}

func TestReviewDuringPlaceLookup(t *testing.T) {
	n := shop(t)
	h := New()
	k := kept{Run: Run{ID: "pay", Task: Task{Head: "orders", Reference: "old"}, Branch: "work", State: RunFinished}, Scope: TreeHead{Head: "orders", Folder: "src/orders", Reference: "old"}}
	resolve := n.Resolve
	n.Resolve = func(ctx context.Context, task Task) (TreeHead, error) {
		k.ReviewID = "new-review"
		if err := h.save(k); err != nil {
			t.Fatal(err)
		}
		return resolve(ctx, task)
	}
	h.Connect(n)
	defer h.Close()
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	view, err := h.SavedRuns()
	if err != nil || len(view) != 1 {
		t.Fatal(view, err)
	}
	if next, err := h.ChoosePlace(t.Context(), k.ID, view[0].Decision, "selection"); !errors.Is(err, staleDecision) || next != "" {
		t.Fatal("place changed despite intervening review", err)
	}
	view, err = h.SavedRuns()
	if err != nil || len(view) != 1 || view[0].Task.Reference != "old" {
		t.Fatal(view, err)
	}
}

func TestBasketRootRequestAfterSidewaysImport(t *testing.T) {
	const why = "src/basket/basket.go, line 6: basket points sideways to catalog. Only the root may use catalog. Write what basket needs in basket."
	checkSideways(t, why, "Join: src/main.go Initialize the basket with the agreed whole-soʻm conversion rate using basket.New.")
	checkSideways(t, "The connection must change only the existing files named in the request.", "Join: src/main.go Initialize the basket with basket.New.")
}

func TestSidewaysWorkNeedsRepair(t *testing.T) {
	const why = "src/basket/basket.go, line 8: basket points sideways to catalog. Only the root may use catalog."
	checkSideways(t, why, "Join: src/node.json add catalog to the imports of the root card\nJoin: src/basket/basket.go accept the catalog import")
}

func checkSideways(t *testing.T, why, report string) {
	n := shop(t)
	h := New()
	h.Connect(n)
	defer h.Close()
	k := kept{Owner: "basket", Run: Run{ID: "basket", Branch: "work", State: RunFailed, Commit: "worker", Why: why}, Scope: TreeHead{Folder: "src/basket"}}
	k.keepReport(report)
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 {
		t.Fatal(runs, err)
	}
	r := runs[0]
	if r.Connection != nil || len(r.Join) != 0 || !strings.Contains(r.Why, why) || !strings.Contains(r.Why, "Go on") {
		t.Error("unusable choice", r.Join, r.Why)
	}
	_, err = h.checkedTree(t.Context(), &k, "base", "combined", true)
	check := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), why) || !strings.Contains(err.Error(), "Go on") || !strings.Contains(err.Error(), "Decline") || strings.Contains(err.Error(), "Choose whether to connect") {
			t.Error("wrong refusal", err)
		}
	}
	check(err)
	h.workers.Git = func(context.Context, string, ...string) (string, string, int) {
		t.Error("attempted delivery of failed work")
		return "", "", 1
	}
	_, _, err = h.Decide(t.Context(), r.ID, r.Decision, true, "", nil)
	check(err)
	if h.AnswerJoin(r.ID, r.Decision, false) == nil {
		t.Error("accepted Keep separate")
	}
	var last Event
	for last = range h.JoinTreeAt(t.Context(), r.ID, r.Decision) {
	}
	if last.Kind != Failed || !strings.Contains(last.Text, "Go on") {
		t.Error(last.Text)
	}
}

func checkReplyLanguage(t *testing.T, text string) {
	t.Helper()
	last := text[strings.LastIndex(text, "\n")+1:]
	if strings.Contains(text, "language of the user's order") || strings.Contains(text, "Write to the user in English") || !strings.Contains(last, "Answer in Russian.") {
		t.Error("missing or conflicting reply preference", last)
	}
}

func TestNoConnectionNeeded(t *testing.T) {
	h := New()
	h.Connect(shop(t))
	defer h.Close()
	k := kept{Run: Run{ID: "catalog", Branch: "work", State: RunFinished}, Scope: TreeHead{Folder: "src/catalog"}}
	k.keepReport("Join: none needed.\nJoin: N/A - no changes needed.")
	last := k.finishRequests(Event{Kind: Finished})
	h.endRun(k, last)
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 || runs[0].Connection != nil || len(runs[0].Join) != 0 {
		t.Fatal("offered a connection for an empty request", runs, err)
	}
}

func TestDiscountCardNeedsParentCall(t *testing.T) {
	n := shop(t)
	h := New()
	h.Connect(n)
	defer h.Close()
	if err := os.MkdirAll(filepath.Join(n.Folder, "price/give_discount_ten"), 0700); err != nil {
		t.Fatal(err)
	}
	put(t, n.Folder, "price/price.go", "package price\nfunc Total(n int) int { return n }")
	k := kept{Run: Run{ID: "discount", Branch: "work", State: RunFinished}, Path: n.Folder, Scope: TreeHead{Folder: "price/give_discount_ten"}}
	k.keepReport(`Join: price/node.json add a card with address "price", does "Work out what a customer pays", children ["give_discount_ten"], imports []`)
	last := k.finishRequests(Event{Kind: Finished})
	h.endRun(k, last)
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 || len(runs[0].Join) != 2 || !strings.HasPrefix(runs[0].Join[1], "price/price.go ") {
		t.Fatal("only the card was requested", runs, err)
	}
}

func TestOutsideEditCanGoBackWithoutJoinLines(t *testing.T) {
	h := New()
	h.Connect(shop(t))
	defer h.Close()
	const why = "price/price.go: This file was changed, but it lies outside price/work_out_price, the branch of this work."
	k := kept{Run: Run{ID: "price", Task: Task{Title: "Work out the price for a member and let price.go offer it as MemberTotal"}, State: RunFailed, Branch: "work", Commit: "worker", Why: why}, Scope: TreeHead{Folder: "price/work_out_price"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 || !strings.Contains(runs[0].Why, "Go on") || runs[0].Connection != nil {
		t.Fatal("missing repair choice", runs, err)
	}
}

// The parent often has several code files. The one who connects chooses the file, so good
// work is neither refused nor sent back for that.
func TestCardWithSeveralEntryFilesIsConnected(t *testing.T) {
	n := shop(t)
	h := New()
	h.Connect(n)
	defer h.Close()
	put(t, n.Folder, "src/main.go", "package main")
	put(t, n.Folder, "src/shop.go", "package main")
	k := kept{Run: Run{ID: "orders", Branch: "work", State: RunFinished}, Path: n.Folder, Scope: TreeHead{Folder: "src/orders"}}
	k.keepReport("Join: src/node.json add orders")
	last := k.finishRequests(Event{Kind: Finished})
	h.endRun(k, last)
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 || runs[0].State != RunFinished || runs[0].Connection == nil || len(runs[0].Join) != 1 {
		t.Fatal("not offered to connect", runs, err)
	}
}

// One wrong name among the requests does not take the others away.
func TestMissingFileIsLeftOutOfTheConnection(t *testing.T) {
	n := shop(t)
	h := connected(n)
	defer h.Close()
	put(t, n.Folder, "src/main.go", "package main")
	k := kept{Run: Run{ID: "orders", Branch: "work", Commit: "tip"}, Path: n.Folder, Scope: TreeHead{Folder: "src/orders"}}
	k.keepReport("Join: src/missing.go call orders\nJoin: src/main.go call orders")
	h.endRun(k, k.finishRequests(Event{Kind: Finished}))
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 || runs[0].Connection == nil || strings.Contains(strings.Join(runs[0].Join, "\n"), "missing") || len(runs[0].Join) != 2 {
		t.Fatal(runs, err)
	}
}

// The only file named is not there. The branch can still be connected where its parent does
// not know it, and nothing untrue is said where the parent does.
func TestOnlyMissingFileNamed(t *testing.T) {
	for _, listed := range []bool{false, true} {
		n := shop(t)
		h := connected(n)
		defer h.Close()
		put(t, n.Folder, "src/main.go", "package main")
		if listed {
			put(t, n.Folder, "src/node.json", `{"children":["orders"]}`)
		}
		k := kept{Run: Run{ID: "orders", Branch: "work", Commit: "tip"}, Path: n.Folder, Scope: TreeHead{Folder: "src/orders"}}
		k.keepReport("Join: src/missing.go call orders")
		h.endRun(k, k.finishRequests(Event{Kind: Finished}))
		runs, err := h.SavedRuns()
		if err != nil || len(runs) != 1 || runs[0].State != RunFinished || strings.Contains(runs[0].Why, "found no code file") {
			t.Fatal(runs, err)
		}
		join := strings.Join(runs[0].Join, "\n")
		if !listed && (runs[0].Connection == nil || !strings.Contains(join, "src/node.json ") || !strings.Contains(join, "src/main.go ")) {
			t.Error("not offered", join)
		}
		if listed && (runs[0].Connection != nil || !strings.Contains(runs[0].Why, "named a file that is not there")) {
			t.Error(join, runs[0].Why)
		}
	}
}

// Nothing in the parent can call the branch, so there is nothing to connect and the work
// still waits for the user's word.
func TestNothingCanCallTheBranch(t *testing.T) {
	n := shop(t)
	h := connected(n)
	defer h.Close()
	k := kept{Run: Run{ID: "orders", Branch: "work", Commit: "tip"}, Path: n.Folder, Scope: TreeHead{Folder: "src/orders"}}
	k.keepReport("Join: src/node.json add orders")
	h.endRun(k, k.finishRequests(Event{Kind: Finished}))
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 || runs[0].State != RunFinished || runs[0].Connection != nil || len(runs[0].Join) > 0 {
		t.Fatal(runs, err)
	}
	if !strings.Contains(runs[0].Why, "Nothing uses this work yet") {
		t.Error(runs[0].Why)
	}
	saved, _ := h.load(k.ID)
	if got, err := h.checkedTree(t.Context(), &saved, "target", "combined", true); err != nil || got != "combined" {
		t.Error("the work cannot be accepted", got, err)
	}
}

func TestAcceptedConnectionHasNoPendingChoice(t *testing.T) {
	h := New()
	h.Connect(shop(t))
	defer h.Close()
	k := kept{Run: Run{ID: "orders", State: RunAccepted, Branch: "work", Join: []string{"src/main.go Pass basket items to orders.Store.Place and display the returned confirmation."}}, Joined: "connected", ConnectBranch: new(true)}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 || runs[0].State != RunAccepted || runs[0].Connection != nil || runs[0].CanUndoJoin {
		t.Fatal(runs, err)
	}
}

func TestParentCallNeedsMissingCard(t *testing.T) {
	n := shop(t)
	h := New()
	h.Connect(n)
	defer h.Close()
	put(t, n.Folder, "src/main.go", "package main")
	k := kept{Run: Run{ID: "orders", Branch: "work"}, Path: n.Folder, Scope: TreeHead{Folder: "src/orders"}}
	k.keepReport("Join: src/main.go Pass basket items to orders.Store.Place and display the returned confirmation.")
	last := k.finishRequests(Event{Kind: Finished})
	h.endRun(k, last)
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 || len(runs[0].Join) != 2 || !strings.HasPrefix(runs[0].Join[1], "src/node.json ") {
		t.Fatal("missing parent card", runs, err)
	}
}

func TestUnusableConnectionsStayOffTheCard(t *testing.T) {
	for _, report := range []string{"Join: `none` needed.", "Join: src/main.go none needed.", "Join: src/accounts/user.go change accounts", "Join: src/orders/pay.go fix the worker's code", "Join: src/missing.js register orders"} {
		n := shop(t)
		h := connected(n)
		defer h.Close()
		k := kept{Run: Run{ID: "pay", Branch: "work", Commit: "tip"}, Scope: TreeHead{Folder: "src/orders"}, Path: n.Folder}
		k.keepReport(report)
		h.endRun(k, k.finishRequests(Event{Kind: Finished}))
		runs, err := h.SavedRuns()
		if err != nil || len(runs) != 1 || runs[0].Connection != nil || len(runs[0].Join) > 0 {
			t.Error(report, err)
		}
	}
}

func TestNoJoinWithdrawsEarlierRequest(t *testing.T) {
	h := connected(shop(t))
	defer h.Close()
	k := kept{Run: Run{ID: "orders", Branch: "work", Commit: "worker", Join: []string{"src/main.go register orders"}}, Scope: TreeHead{Folder: "src/orders"}}
	k.keepReport("Join: none needed.")
	h.endRun(k, k.finishRequests(Event{Kind: Finished}))
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 || len(runs[0].Join) != 0 || runs[0].Connection != nil || runs[0].State != RunFinished {
		t.Fatal(runs, err)
	}
}
