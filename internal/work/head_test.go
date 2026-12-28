//go:build external

package work

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work/git"
)

// These tests start git, and only git, in temporary folders of their own.

// played is an engine that answers by what it is asked.
type played struct {
	mu      sync.Mutex
	folders []string
	write   func(folder string) // what a worker does
	hang    bool                // a worker waits for its stop
	closed  int
}

type playedSession struct {
	folder string
	stop   chan struct{}
	click  chan string
}

func (p *played) engine() Engine {
	return Engine{
		OpenFor: func(_ context.Context, o Opening) (Session, error) {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.folders = append(p.folders, o.Folder)
			return &playedSession{o.Folder, make(chan struct{}), make(chan string, 1)}, nil
		},
		Send: func(ctx context.Context, s Session, m Message) <-chan Event {
			out := make(chan Event)
			go func() {
				defer close(out)
				ps := s.(*playedSession)
				text := func(t string) { out <- Event{Kind: TextPiece, Text: t} }
				switch {
				case strings.HasPrefix(m.Text, "You plan"):
					text("I read the project.")
					out <- Event{Kind: ActivityStep, Activity: Activity{ID: "1", Title: "Read", State: ActivityDone}}
					text("**Task 1:** Say hello\nHead: hello\nDo: Write hello.txt\n- in English\nDo")
					text("ne: the file is there\n")
				case strings.HasPrefix(m.Text, "You review"):
					if !strings.Contains(m.Text, "+hello") || strings.Contains(m.Text, "secret talk") {
						text("wrong message")
						break
					}
					os.WriteFile(filepath.Join(ps.folder, "hello.txt"), []byte("spoiled"), 0o600)
					text("- Finding: low | `hello.txt:1` | no greeting for the evening")
				default:
					out <- Event{Kind: Asked, Question: Question{ID: "q", Text: "Write?", Choices: []Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
					<-ps.click
					p.write(ps.folder)
					text("secret talk")
					if p.hang {
						<-ps.stop
						out <- Event{Kind: Failed, Text: "cancelled"}
						return
					}
				}
				out <- Event{Kind: Finished, Facts: Facts{Engine: "Played", Model: "one", Duration: time.Second}}
			}()
			return out
		},
		Answer: func(s Session, _, choice string) error { s.(*playedSession).click <- choice; return nil },
		Cancel: func(s Session) error { close(s.(*playedSession).stop); return nil },
		Close:  func(Session) { p.mu.Lock(); p.closed++; p.mu.Unlock() },
	}
}

type bench struct {
	*Head
	t    *testing.T
	repo string
	play *played
}

// settings are all that git finds of its settings outside of a repository.
func settings(t *testing.T, folder, text string) {
	put(t, folder, "settings", text)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(folder, "settings"))
}

// newBench is a project with one commit. Nothing in it depends on the settings of git on
// this computer: git has a name for its commits, and may not guess one.
func newBench(t *testing.T) *bench {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", base)
	settings(t, base, "[user]\n\tuseConfigOnly = true\n")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "Somebody")
		t.Setenv("GIT_"+who+"_EMAIL", "some@example.org")
	}
	b := &bench{Head: New(), t: t, repo: filepath.Join(base, "repo")}
	b.play = &played{write: func(folder string) { put(t, folder, "hello.txt", "hello\n") }}
	os.Mkdir(b.repo, 0o700)
	b.Connect(Needs{
		Tree: func() (bool, string, error) { return true, "Keep old code in place.", nil },
		Resolve: func(_ context.Context, t Task) (TreeHead, error) {
			head := t.Head
			if head == "" {
				head = newID()
			}
			return TreeHead{Head: head, Folder: head, Revision: 1, Digest: "shop", Reference: "first"}, nil
		},
		OpenWorker: func(ctx context.Context, o Opening, _ TreeHead) (Session, error) {
			return b.needs.Engine.OpenFor(ctx, o)
		},
		CheckTree: func(context.Context, TreeChange) (string, error) { return "", nil },
		Engine:    b.play.engine(), Store: memory(), Folder: b.repo, WorkersFolder: filepath.Join(base, "workers"),
		Start: func() EngineChoice { return EngineChoice{Engine: "played", Model: "usual", Effort: "high"} },
		Conversation: func(string) (Conversation, bool) {
			return Conversation{Engine: EngineChoice{Engine: "played", Model: "usual", Effort: "high"}, Mode: byItself, Free: true}, true
		}})
	t.Cleanup(b.Close)
	if f := b.Functions(context.Background()); f[1].Ready || f[1].Why == "" || !f[0].Ready {
		t.Errorf("without a repository: %+v", f)
	}
	b.git("init", "-q", "-b", "trunk")
	put(t, b.repo, "a.txt", "one\n")
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "first")
	return b
}

func (b *bench) git(args ...string) string {
	b.t.Helper()
	out, says, code := git.Run(context.Background(), b.repo, args...)
	if code != 0 {
		b.t.Fatalf("git %v: %d %s", args, code, says)
	}
	return strings.TrimSpace(out)
}

// read reads a stream to its end, clicks Yes, and returns the last event.
func (b *bench) read(events <-chan Event) Event {
	b.t.Helper()
	var last Event
	for e := range events {
		if last.Kind == Finished || last.Kind == Failed {
			b.t.Fatalf("%+v came after the end", e)
		}
		if e.Kind == Asked {
			if err := b.Answer(e.Job, e.Question.ID, "y"); err != nil {
				b.t.Fatal(err)
			}
		}
		last = e
	}
	return last
}

func (b *bench) build(title string) Run {
	b.t.Helper()
	last := b.read(b.Build(context.Background(), BuildOrder{Task: Task{Title: title}, Engine: EngineChoice{Engine: "played"}}))
	if last.Kind != Finished {
		b.t.Fatalf("build ended with %+v", last)
	}
	return b.run(last.Job)
}

func (b *bench) run(id string) Run {
	b.t.Helper()
	runs, err := b.Runs()
	if err != nil {
		b.t.Fatal(err)
	}
	for _, r := range runs {
		if r.ID == id {
			return r
		}
	}
	b.t.Fatalf("run %s is not listed in %+v", id, runs)
	return Run{}
}

func TestFromPlanToDelivery(t *testing.T) {
	b, ctx := newBench(t), context.Background()

	if last := b.read(b.Plan(ctx, PlanOrder{Text: "Greet"})); last.Kind != Finished {
		t.Fatalf("plan ended with %+v", last)
	}
	text, revision, _ := b.TasksText()
	tasks, err := b.SaveTasksText(text, revision) // unchanged by the user
	if err != nil || len(tasks) != 1 || tasks[0].Title != "Say hello" || tasks[0].Do != "Write hello.txt\n- in English" || tasks[0].Done != "the file is there" {
		t.Fatalf("tasks %+v, %v", tasks, err)
	}

	first := b.read(b.Build(ctx, BuildOrder{Task: tasks[0], Engine: EngineChoice{Engine: "played"}}))
	run := b.run(first.Job)
	if run.State != RunFinished || run.Engine != "Played" || run.Into != "trunk" || run.Ended.IsZero() || run.Task != tasks[0] {
		t.Fatalf("run %+v", run)
	}
	if again, ok := b.Watch(ctx, run.ID); !ok || b.replay(again) != Finished {
		t.Error("the run cannot be watched again")
	}
	if _, err := os.Stat(filepath.Join(b.repo, "hello.txt")); err == nil {
		t.Fatal("the worker wrote into the user's folder")
	}

	if last := b.read(b.Review(ctx, ReviewOrder{Run: run.ID, Engine: EngineChoice{Engine: "played"}})); last.Kind != Finished {
		t.Fatalf("review ended with %+v", last)
	}
	r := b.run(run.ID).Review
	if r == nil || len(r.Findings) != 1 || r.Findings[0] != (Finding{"hello.txt:1", "no greeting for the evening", "low"}) {
		t.Fatalf("review %+v", r)
	}
	if b.play.folders[1] == b.play.folders[2] || b.play.closed != 3 {
		t.Errorf("folders %v, %d closed", b.play.folders, b.play.closed)
	}

	d, err := b.Diff(ctx, run.ID)
	if err != nil || len(d.Files) != 1 || d.Added != 1 || d.Files[0].Path != "hello.txt" || d.Files[0].Change != "added" || d.Files[0].Lines[0] != (Line{"added", 0, 1, "hello"}) {
		t.Fatalf("diff %+v, %v", d, err)
	}

	// The user went on in the meantime, and has a file in no commit.
	put(t, b.repo, "b.txt", "two\n")
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "second")
	put(t, b.repo, "a.txt", "not yet\n")
	work := b.git("rev-parse", run.Branch)
	got, err := b.Accept(ctx, run.ID)
	if err != nil || got != (Delivery{Branch: run.Branch, Into: "trunk"}) {
		t.Fatalf("accept %+v, %v", got, err)
	}
	b.git("merge-base", "--is-ancestor", work, "trunk")
	if data, _ := os.ReadFile(filepath.Join(b.repo, "hello.txt")); string(data) != "hello\n" {
		t.Errorf("hello.txt has %q", data)
	}
	if s := b.git("status", "--porcelain"); s != "M a.txt" {
		t.Errorf("status %q", s)
	}
	if b.run(run.ID).State != RunAccepted || strings.Count(b.git("worktree", "list"), "\n") != 0 {
		t.Error("the run is not accepted, or a folder was left")
	}
}

func (b *bench) replay(events <-chan Event) EventKind {
	var last Event
	for e := range events {
		last = e
	}
	return last.Kind
}

func TestDeclineKeepsTheBranch(t *testing.T) {
	b := newBench(t)
	before := b.git("rev-parse", "trunk")
	run := b.build("Say hello")
	got, err := b.Decline(context.Background(), run.ID)
	if err != nil || got.Branch != run.Branch || got.Into != "" {
		t.Fatalf("decline %+v, %v", got, err)
	}
	if b.git("show", run.Branch+":hello.txt") != "hello" || b.git("rev-parse", "trunk") != before {
		t.Error("the work is gone, or the user's branch moved")
	}
}

func TestAutoIsLocked(t *testing.T) {
	b := newBench(t)
	notes := b.TakeEarlier(context.Background(), Earlier{Mode: "auto", Auto: []EarlierRun{{ID: "old", Branches: []string{"old/work"}}}}).Notes
	if len(notes) != 2 || !strings.Contains(notes[0], "Auto is locked and comes soon, so this project is now in Manual.") || !strings.HasPrefix(notes[1], "An Auto run of the older Marshal is not finished.") {
		t.Errorf("%q", notes)
	}
}

// Nothing is half-merged: neither after a conflict nor when a file is in the way.
func TestRefusedMergeChangesNothing(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.play.write = func(folder string) { put(t, folder, "a.txt", "worker\n") }
	run := b.build("Change a")

	put(t, b.repo, "a.txt", "mine\n")
	before := b.git("rev-parse", "trunk") + b.git("status", "--porcelain")
	if _, err := b.Accept(ctx, run.ID); err == nil || !strings.Contains(err.Error(), "a.txt") {
		t.Errorf("a file in the way: %v", err)
	}
	if b.git("rev-parse", "trunk")+b.git("status", "--porcelain") != before {
		t.Error("something changed")
	}

	b.git("commit", "-q", "-am", "mine")
	before = b.git("rev-parse", "trunk")
	if _, err := b.Accept(ctx, run.ID); err == nil || !strings.HasSuffix(err.Error(), "in a.txt.") {
		t.Errorf("a conflict: %v", err)
	}
	if b.git("rev-parse", "trunk")+b.git("status", "--porcelain") != before || b.run(run.ID).State != RunFinished {
		t.Error("something changed")
	}

	// In the middle of a rebase the branch is in use, though none is open.
	b.git("branch", "-q", "side", "HEAD~1")
	b.git("checkout", "-q", "side")
	put(t, b.repo, "a.txt", "side\n")
	b.git("commit", "-q", "-am", "side")
	b.git("checkout", "-q", "trunk")
	git.Run(ctx, b.repo, "rebase", "side")
	if _, err := b.Accept(ctx, run.ID); err == nil || b.git("rev-parse", "trunk") != before {
		t.Errorf("in a rebase: %v", err)
	}
	b.git("rebase", "--abort")

	// On another branch now: the work still goes where it was meant to go.
	b.git("reset", "-q", "--hard", "HEAD~1")
	b.git("checkout", "-q", "-b", "other")
	if got, err := b.Accept(ctx, run.ID); err != nil || got.Into != "trunk" || b.git("show", "trunk:a.txt") != "worker" || b.git("show", "other:a.txt") != "one" {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestStopKeepsTheWork(t *testing.T) {
	b := newBench(t)
	b.play.hang = true
	events := b.Build(context.Background(), BuildOrder{Task: Task{Do: "Say hello"}})
	var last Event
	for e := range events {
		switch e.Kind {
		case Asked:
			b.Answer(e.Job, "q", "y")
		case TextPiece:
			if f := b.Functions(context.Background()); f[2].Ready || !strings.Contains(f[2].Why, "running") {
				t.Errorf("%+v", f[2])
			}
			b.Stop(e.Job)
		}
		last = e
	}
	run := b.run(last.Job)
	if last.Kind != Finished || !last.Stopped || run.State != RunStopped || b.git("show", run.Branch+":hello.txt") != "hello" {
		t.Errorf("%+v %+v", last, run)
	}

	// A run of a Marshal that is gone is ended, and its files are kept.
	k, _ := b.load(run.ID)
	put(t, k.Path, "more.txt", "more\n")
	k.State, k.Lock = Running, "gone"
	b.save(k)
	if run := b.run(run.ID); run.State != RunStopped || run.Why == "" || b.git("show", run.Branch+":more.txt") != "more" {
		t.Errorf("%+v", run)
	}
}

// start begins a build that nobody watches.
func (b *bench) start(o BuildOrder) string {
	events := b.Build(context.Background(), o)
	id := (<-events).Job
	go b.replay(events)
	return id
}

// says lets the engine answer each message with these events.
func (b *bench) says(answer func(folder string, c EngineChoice) []Event) {
	type session struct {
		folder string
		choice EngineChoice
	}
	b.needs.Engine = Engine{
		OpenFor: func(_ context.Context, o Opening) (Session, error) { return session{o.Folder, o.Engine}, nil },
		Send: func(_ context.Context, s Session, _ Message) <-chan Event {
			all := answer(s.(session).folder, s.(session).choice)
			out := make(chan Event, len(all))
			for _, e := range all {
				out <- e
			}
			close(out)
			return out
		},
		Cancel: func(Session) error { return nil },
		Close:  func(Session) {},
	}
}

// Another project in the same Marshal: the head of the first is closed, a new one is
// connected, and what was in the first is there when it is opened again.
func TestAnotherProject(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.play.hang = true
	events := b.Build(ctx, BuildOrder{Task: Task{Title: "Say hello"}})
	id := ""
	for e := range events {
		if id = e.Job; e.Kind == Asked {
			b.Answer(e.Job, "q", "y")
		}
		if e.Kind == TextPiece {
			go b.Close()
		}
	}
	b.Close()

	folder := filepath.Join(filepath.Dir(b.repo), "second")
	os.Mkdir(folder, 0o700)
	git.Run(ctx, folder, "init", "-q", "-b", "main")
	put(t, folder, "z.txt", "z\n")
	git.Run(ctx, folder, "add", "-A")
	git.Run(ctx, folder, "commit", "-q", "-m", "z")
	b.play.hang = false
	open := func(folder string, store Store) *bench {
		needs := b.needs
		needs.Folder, needs.Store = folder, store
		other := &bench{Head: New(), t: t, repo: folder, play: b.play}
		other.Connect(needs)
		t.Cleanup(other.Close)
		return other
	}
	second := open(folder, memory())
	if run := second.build("There"); run.State != RunFinished || run.Into != "main" {
		t.Errorf("%+v", run)
	}
	second.Close()
	if run := open(b.repo, b.needs.Store).run(id); run.State != RunStopped || b.git("show", run.Branch+":hello.txt") != "hello" {
		t.Errorf("%+v", run)
	}
}

func TestOrdinaryBuildAndMerge(t *testing.T) {
	for _, choice := range []string{"never studied", "left as it is"} {
		t.Run(choice, func(t *testing.T) {
			b := newBench(t)
			b.needs.Tree = nil
			if choice == "left as it is" {
				b.needs.Tree = func() (bool, string, error) { return false, "", nil }
			}
			b.needs.Resolve = nil
			b.needs.OpenWorker = nil
			b.needs.CheckTree = nil
			b.needs.ReplyLanguage = func() string { return "Answer in Russian." }
			var notice Happening
			b.needs.Happened = func(e Happening) {
				if e.What == "merge" {
					notice = e
				}
			}
			s := b.scripted(func(folder, text string, _ <-chan struct{}) string {
				put(t, folder, "hello.txt", "hello\n")
				return "Done."
			})
			last := b.read(b.Build(t.Context(), BuildOrder{Origin: "functions", Task: Task{Title: "Write the greeting with a newline"}, Engine: EngineChoice{Engine: "played"}}))
			if last.Kind != Finished || strings.Count(s.texts(), "Answer in Russian.") != 2 || strings.Contains(s.texts(), "Write to the user in English") {
				t.Fatal(last, s.texts())
			}
			run := b.run(last.Job)
			k, err := b.load(run.ID)
			if err != nil || k.Owner != "" || k.Scope.Folder != "" || k.Task.Head != "" {
				t.Fatal(k, err)
			}
			if _, _, err := b.Decide(t.Context(), run.ID, run.Decision, true, "", nil); err != nil {
				t.Fatal(err)
			}
			if run.Origin != "functions" || run.Conversation != "" || notice.Run != run.ID || notice.Text != "finished" {
				t.Fatal(run, notice)
			}
			if got := b.git("show", "HEAD:hello.txt"); got != "hello" {
				t.Fatal(got)
			}
		})
	}
}

func TestDeliveryWithNewPlace(t *testing.T) {
	b := newBench(t)
	refreshed := false
	b.needs.Resolve = func(_ context.Context, task Task) (TreeHead, error) {
		ref := task.Reference
		if ref == "" {
			ref = "old"
		}
		return TreeHead{Head: "orders", Folder: "orders", Revision: 2, Digest: "shop", Reference: ref}, nil
	}
	b.needs.CheckTree = func(_ context.Context, c TreeChange) (string, error) {
		if c.Joining && c.Scope.Reference != "fresh" {
			return "", placeChanged
		}
		return "Could not check an import.", nil
	}
	b.needs.FollowTree = func(context.Context) error { refreshed = true; return nil }
	r := b.build("Say hello")
	if r.State != RunFinished || r.Unclear == "" {
		t.Fatal(r)
	}
	if _, err := b.Accept(t.Context(), r.ID); err != placeChanged || refreshed {
		t.Fatal(err, refreshed)
	}
	next, err := b.ChoosePlace(t.Context(), r.ID, r.Decision, "fresh")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Decide(t.Context(), r.ID, next, true, "", nil); err != nil || !refreshed || b.run(r.ID).State != RunAccepted {
		t.Fatal(err, refreshed)
	}
}

func prepareRegistry(b *bench) {
	b.needs.Resolve = func(_ context.Context, task Task) (TreeHead, error) {
		head := strings.ToLower(task.Title)
		return TreeHead{Head: head, Folder: head, Revision: 1, Digest: "shop", Reference: "first"}, nil
	}
	put(b.t, b.repo, "app.js", "one\n")
	put(b.t, b.repo, "node.json", `{"children":["basket","orders","greet"]}`)
	b.git("add", "app.js", "node.json")
	b.git("commit", "-m", "Add the branch registry")
}

func TestConnectionReachesOnlyAcceptedBranch(t *testing.T) {
	b := newBench(t)
	prepareRegistry(b)
	b.says(func(folder string, _ EngineChoice) []Event {
		put(t, folder, "hello.txt", "hello")
		return []Event{{Kind: TextPiece, Text: "Join: app.js include the greeting"}, {Kind: Finished}}
	})
	r := b.build("Greet")
	b.says(func(folder string, _ EngineChoice) []Event {
		put(t, folder, "app.js", "register(greet)")
		return []Event{{Kind: Finished}}
	})
	if last := b.read(b.JoinTreeAt(t.Context(), r.ID, r.Decision)); last.Kind != Finished {
		t.Fatal(last)
	}
	if b.git("show", "HEAD:app.js") != "one" || b.git("show", r.Branch+":app.js") != "one" {
		t.Fatal("branch changed before acceptance")
	}
	current := b.run(r.ID)
	if _, _, err := b.Decide(t.Context(), r.ID, current.Decision, true, "", nil); err != nil {
		t.Fatal(err)
	}
	if b.git("show", "HEAD:app.js") != "register(greet)" || b.git("show", "HEAD:hello.txt") != "hello" || b.git("show", r.Branch+":app.js") != "one" {
		t.Fatal("incorrect connection")
	}
}

func TestSuccessiveRootConnections(t *testing.T) {
	b := newBench(t)
	prepareRegistry(b)
	var runs []Run
	for _, name := range []string{"basket", "orders"} {
		b.says(func(folder string, _ EngineChoice) []Event {
			put(t, folder, name+".txt", name)
			return []Event{{Kind: TextPiece, Text: "Join: app.js register " + name}, {Kind: Finished}}
		})
		runs = append(runs, b.build(name))
	}
	for _, r := range runs {
		b.says(func(folder string, _ EngineChoice) []Event {
			data, err := os.ReadFile(filepath.Join(folder, "app.js"))
			if err != nil {
				t.Error(err)
			}
			put(t, folder, "app.js", strings.TrimSpace(string(data))+" register("+r.Task.Title+")\n")
			return []Event{{Kind: Finished}}
		})
		if last := b.read(b.JoinTreeAt(t.Context(), r.ID, r.Decision)); last.Kind != Finished {
			t.Fatal(last)
		}
		if _, _, err := b.Decide(t.Context(), r.ID, b.run(r.ID).Decision, true, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.git("show", "HEAD:app.js"); got != "one register(basket) register(orders)" {
		t.Fatal(got)
	}
}

func TestMemberPriceIncludesOrderedEdit(t *testing.T) {
	b := newBench(t)
	if err := os.Mkdir(filepath.Join(b.repo, "price"), 0700); err != nil {
		t.Fatal(err)
	}
	put(t, b.repo, "price/price.go", "package price\n")
	b.git("add", "price")
	b.git("commit", "-m", "Add prices")
	b.needs.CheckTree = func(ctx context.Context, c TreeChange) (string, error) {
		tip := c.Result
		if c.BeforeJoin != "" {
			tip = c.BeforeJoin
		}
		if _, _, code := git.Run(ctx, c.Repository, "diff", "--quiet", c.Base, tip, "--", "price/price.go"); code != 0 && (len(c.OrderedFiles) != 2 || c.OrderedFiles[0] != "price/price.go" || c.OrderedFiles[1] != "price.go") {
			return "", errors.New("price/price.go: This file was changed, but it lies outside price/work_out_price, the branch of this work.")
		}
		return "", nil
	}
	const member = "package price\nimport member \"shop/price/work_out_price\"\nfunc MemberTotal(n int) int { return member.Total(n) }"
	b.says(func(folder string, _ EngineChoice) []Event {
		if err := os.Mkdir(filepath.Join(folder, "price/work_out_price"), 0700); err != nil {
			t.Error(err)
		}
		put(t, folder, "price/work_out_price/member.go", "package member\nfunc Total(n int) int { return n*95/100 }")
		put(t, folder, "price/price.go", member)
		return []Event{{Kind: Finished}}
	})
	task := Task{Head: "price/work_out_price", Title: "Work out the price for a member: five percent off a total in cents, and let price.go offer it as MemberTotal"}
	last := b.read(b.Build(t.Context(), BuildOrder{Task: task, Engine: EngineChoice{Engine: "played"}}))
	r := b.run(last.Job)
	if last.Kind != Finished || r.Connection != nil || len(r.Join) != 0 || b.git("show", r.Branch+":price/price.go") != member {
		t.Fatal(last, r)
	}
	if _, _, err := b.Decide(t.Context(), r.ID, b.run(r.ID).Decision, true, "", nil); err != nil || b.git("show", "HEAD:price/price.go") != member {
		t.Fatal(err)
	}
}
