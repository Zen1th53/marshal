package work

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work/git"
)

// One task can be added, changed, arranged and dropped, and a waiting one starts
// when the one before it is merged.
func TestTasksOneByOne(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.scripted(func(folder, text string, _ <-chan struct{}) string {
		put(t, folder, strings.ToLower(text[strings.Index(text, "The task: ")+10:][:3])+".txt", "x\n")
		return text
	})
	one, _ := b.AddTask(Task{Title: "One"})
	two, _ := b.AddTask(Task{Do: "Two of them"})
	three, _ := b.AddTask(Task{Title: "Three"})
	if err := b.Arrange(two.ID, []string{one.ID}, []string{"./a/", "b.go"}); err != nil {
		t.Fatal(err)
	}
	b.Arrange(three.ID, nil, []string{"a/x.go"})
	if err := b.Arrange(one.ID, []string{two.ID}, nil); err == nil {
		t.Error("two tasks wait for each other")
	}
	text, _ := b.TasksText()
	b.SaveTasksText(text) // what stands beside the tasks outlives the text
	list, _ := b.TaskList()
	if len(list) != 3 || !slices.Equal(list[1].After, []string{one.ID}) || !slices.Equal(list[1].Files, []string{"a/", "b.go"}) || !slices.Equal(list[1].Shares, []string{three.ID}) {
		t.Fatalf("%+v", list)
	}

	events := b.Build(ctx, BuildOrder{Task: two})
	id := (<-events).Job
	go b.replay(events)
	until(t, "the wait", func() bool { return strings.Contains(b.run(id).Waits, "“One”") })
	_, first := b.last(b.Build(ctx, BuildOrder{Task: one}))
	if b.run(id).Branch != "" {
		t.Error("it did not wait for the merge")
	}
	if _, err := b.Accept(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	until(t, "the second", func() bool { return b.run(id).State == RunFinished })
	run := b.run(id)
	if b.git("show", run.Branch+":one.txt") != "x" || !strings.Contains(run.Report, "Change only these files") {
		t.Errorf("not on top of the first: %+v", run)
	}

	three.Title = "Drei"
	if err := b.ChangeTask(three); err != nil {
		t.Error(err)
	}
	b.DropTask(two.ID)
	if tasks, _ := b.Tasks(); len(tasks) != 2 || tasks[1] != three || b.DropTask(two.ID) == nil {
		t.Errorf("%+v", tasks)
	}
}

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
			return "Task: Beta\nDo: smaller\nTask: Gamma\nDo: the rest"
		case strings.HasPrefix(text, "You plan"):
			return "Task: Alpha\nDo: a\nTask: Beta\nDo: b"
		}
		put(t, folder, "a.txt", "a\n")
		return "Done."
	})
	b.needs.Known = func(role Role, _ string) string { return "remembered for " + string(role) }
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
	if last := s.told[len(s.told)-1]; !strings.Contains(last, "No new modules") || !strings.Contains(last, "Use one file.") || !strings.Contains(last, "remembered for build") {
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

// What the user, or the Marshal, changed in the folder can be seen and reviewed, and
// looking changes nothing.
func TestChanges(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	seen := ""
	b.scripted(func(folder, text string, _ <-chan struct{}) string {
		seen = read(folder, "new.txt")
		return "Finding: low | new.txt:1 | short"
	})
	put(t, b.repo, ".gitignore", "secret.txt\n")
	put(t, b.repo, "before.txt", "before\n")
	if err := b.Mark(ctx, "talk-1"); err != nil {
		t.Fatal(err)
	}
	put(t, b.repo, "a.txt", "one\ntwo\n")
	b.git("add", "a.txt")
	put(t, b.repo, "a.txt", "one\nthree\n")
	put(t, b.repo, "new.txt", "new\n")
	put(t, b.repo, "secret.txt", "s\n")
	put(t, b.repo, "huge.bin", strings.Repeat("x", 6<<20))
	before := b.git("status", "--porcelain")
	names := func(s Source) string {
		t.Helper()
		d, err := b.Changes(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		var all []string
		for _, f := range d.Files {
			all = append(all, fmt.Sprintf("%s+%d-%d", f.Path, f.Added, f.Removed))
		}
		return strings.Join(all, " ")
	}
	if got := names(Source{Kind: "folder"}); got != ".gitignore+1-0 a.txt+1-0 before.txt+1-0 new.txt+1-0" {
		t.Errorf("folder: %s", got)
	}
	sources, err := b.Sources(ctx, Source{Key: "talk-1", Title: "This conversation"}, Source{Key: "unknown"})
	if err != nil || len(sources) != 3 || sources[0].Title != "This conversation" || sources[2].Title != "first" {
		t.Fatalf("%+v %v", sources, err)
	}
	if got := names(sources[0]); got != "a.txt+1-0 new.txt+1-0" {
		t.Errorf("since: %s", got)
	}
	if got := names(sources[2]); got != "a.txt+1-0" {
		t.Errorf("commit: %s", got)
	}
	if last := b.read(b.ReviewChanges(ctx, sources[0], "", EngineChoice{}, Mode{})); last.Kind != Finished {
		t.Fatalf("%+v", last)
	}
	if all, err := b.ReviewsOfChanges(); err != nil || len(all) != 1 || all[0].Review.Findings[0].Wrong != "short" || seen != "new\n" {
		t.Errorf("%+v %v %q", all, err, seen)
	}
	if b.git("status", "--porcelain") != before {
		t.Error("looking changed the folder or the list of files")
	}
	b.git("checkout", "-q", "-b", "side")
	b.git("commit", "-q", "-am", "side")
	b.git("branch", "-q", "-m", "trunk", "main")
	if got := names(Source{Kind: "branch"}); got != "a.txt+1-0" {
		t.Errorf("branch: %s", got)
	}
}

// The tests run on a worker's result in a copy, with the user's installed parts.
func TestCheck(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.scripted(func(folder, _ string, _ <-chan struct{}) string { put(t, folder, "w.txt", "w\n"); return "Done." })
	_, run := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "W"}}))
	put(t, b.repo, ".gitignore", "node_modules\n")
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "ignore")
	os.Mkdir(filepath.Join(b.repo, "node_modules"), 0o700)
	put(t, b.repo, "node_modules/part.js", "part\n")
	code, output := 1, "1 failed, 2 passed\n"
	b.runTests = func(_ context.Context, folder, command string, out io.Writer) int {
		if command != "test it" || read(folder, "w.txt") != "w\n" || read(folder, "node_modules/part.js") != "part\n" {
			t.Errorf("%s in %s", command, folder)
		}
		io.WriteString(out, output)
		return code
	}
	b.needs.Rules = func() Rules { return Rules{TestCommand: "test it"} }
	last := b.read(b.Check(ctx, CheckOrder{Run: run.ID}))
	if c := b.run(run.ID).Check; last.Kind != Finished || c == nil || c.State != CheckFailed || c.Output != output {
		t.Fatalf("%+v %+v", last, c)
	}
	if read(b.repo, "node_modules/part.js") != "part\n" {
		t.Fatal("the user's installed parts are gone")
	}
	if got := found(b.run(run.ID)); len(got) != 1 || !strings.Contains(got[0], "1 failed") {
		t.Errorf("%q", got)
	}
	b.Accept(ctx, run.ID) // a failed check holds nothing back
	code, output = 0, "3 passed\n"
	b.read(b.Check(ctx, CheckOrder{}))
	if c, err := b.LastCheck(); err != nil || c == nil || c.State != CheckPassed {
		t.Errorf("%+v %v", c, err)
	}
}

func TestLeftoversAndBring(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.git("checkout", "-q", "-b", "mine/own")
	put(t, b.repo, "own.txt", "own\n")
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "By hand")
	b.git("checkout", "-q", "trunk")
	if all, err := b.Branches(ctx); err != nil || len(all) != 1 || all[0].Name != "mine/own" || all[0].Ahead != 1 {
		t.Fatalf("%+v %v", all, err)
	}
	own, err := b.Bring(ctx, "mine/own")
	if err != nil || own.Task.Title != "By hand" || own.Added != 1 {
		t.Fatalf("%+v %v", own, err)
	}
	if _, err := b.Bring(ctx, "mine/own"); err == nil {
		t.Error("brought in twice")
	}
	if _, err := b.Accept(ctx, own.ID); err != nil || read(b.repo, "own.txt") != "own\n" {
		t.Errorf("%v", err)
	}

	merged, open := b.build("Say hello"), Run{}
	b.Accept(ctx, merged.ID)
	b.play.write = func(folder string) { put(t, folder, "other.txt", "o\n") }
	open = b.build("Other")
	k, _ := b.load(open.ID)
	all, err := b.Leftovers(ctx)
	if err != nil || len(all) != 2 || all[0].ID != open.ID || !all[0].Folder || all[0].Size == 0 || !all[0].Commits || !all[1].Merged || all[1].Folder {
		t.Fatalf("%+v %v", all, err)
	}
	ids := []string{open.ID, merged.ID, own.ID}
	put(t, k.Path, "late.txt", "late\n")
	done, err := b.RemoveLeftovers(ctx, ids, true, false)
	if err != nil || done.Folders != 0 || done.Branches != 1 || len(done.Kept) != 1 || read(k.Path, "late.txt") == "" {
		t.Errorf("%+v %v", done, err)
	}
	os.Remove(filepath.Join(k.Path, "late.txt"))
	if done, _ = b.RemoveLeftovers(ctx, ids, true, false); done.Folders != 1 || done.Branches != 0 || done.Freed == 0 || b.git("show", open.Branch+":other.txt") != "o" {
		t.Errorf("%+v", done)
	}
	if done, _ = b.RemoveLeftovers(ctx, ids, true, true); done.Branches != 1 {
		t.Errorf("%+v", done)
	}
	if b.git("branch", "--format=%(refname:short)") != "mine/own\ntrunk" {
		t.Errorf("%s", b.git("branch"))
	}
}

// Only what a reviewer left counts as a stray, never a folder on a branch: it can
// belong to a worker of another project in the same repository.
func TestStrays(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	k, _ := b.load(b.build("Say hello").ID)
	home := filepath.Dir(k.Path)
	b.git("worktree", "add", "-q", "-b", "foreign", filepath.Join(home, "foreign"))
	b.git("worktree", "add", "-q", "--detach", filepath.Join(home, "stray"))
	b.git("worktree", "add", "-q", "--detach", filepath.Join(home, "fresh"))
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(filepath.Join(home, "foreign"), old, old)
	os.Chtimes(filepath.Join(home, "stray"), old, old)
	all, err := b.Leftovers(ctx)
	ids := []string{"folder:foreign", "folder:fresh"}
	n := 0
	for _, one := range all {
		if strings.HasPrefix(one.ID, "folder:") {
			ids = append(ids, one.ID)
			n++
		}
	}
	if err != nil || n != 1 || ids[2] != "folder:stray" {
		t.Fatalf("%+v %v", all, err)
	}
	if done, _ := b.RemoveLeftovers(ctx, ids, true, true); done.Folders != 1 || read(filepath.Join(home, "foreign"), "a.txt") == "" || read(filepath.Join(home, "fresh"), "a.txt") == "" {
		t.Errorf("%+v", done)
	}
}

func TestIdentity(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	if who := b.Identity(ctx); who != (Identity{}) {
		t.Errorf("%+v", who)
	}
	if b.SaveIdentity(ctx, "Somebody", "nowhere") == nil {
		t.Error("a wrong address was taken")
	}
	if err := b.SaveIdentity(ctx, "Somebody", "some@example.org"); err != nil || b.Identity(ctx) != (Identity{Name: "Somebody", Email: "some@example.org"}) {
		t.Errorf("%v %+v", err, b.Identity(ctx))
	}
}

func TestTooMuchToRead(t *testing.T) {
	b := newBench(t)
	put(t, b.repo, "big.txt", strings.Repeat("0123456789abcde\n", git.Most/16+10))
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "big")
	sources, _ := b.Sources(context.Background())
	if _, err := b.Changes(context.Background(), sources[1]); err == nil || !strings.Contains(err.Error(), "16 MB") {
		t.Errorf("%v", err)
	}
}

// The engine of the chat orders work by its tools, through the program that it starts.
func TestChatOrders(t *testing.T) {
	b := newBench(t)
	b.scripted(func(folder, text string, _ <-chan struct{}) string {
		if strings.HasPrefix(text, "You review") {
			return "No findings."
		}
		put(t, folder, "chat.txt", "chat\n")
		return "Done."
	})
	b.needs.Engines = func() []Named { return []Named{{"claude", "Claude Code"}, {"codex", "Codex"}} }
	happened := make(chan Happening, 99)
	b.needs.Happened = func(w Happening) { happened <- w }
	start, err := b.ToolsFor("/marshal", "one")
	if err != nil || start.Command != "/marshal" {
		t.Fatalf("%+v %v", start, err)
	}
	toProgram, in := io.Pipe()
	out, fromProgram := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		asked, err := New().ServeTools(start.Args, toProgram, fromProgram)
		if !asked {
			err = fmt.Errorf("not asked")
		}
		fromProgram.Close()
		ended <- err
	}()
	answers := bufio.NewReader(out)
	call := func(method, params string) (text string, failed bool) {
		t.Helper()
		fmt.Fprintf(in, `{"jsonrpc":"2.0","id":7,"method":%q,"params":%s}`+"\n", method, params)
		line, err := answers.ReadBytes('\n')
		var a struct {
			Result struct {
				Content []struct{ Text string }
				IsError bool
			}
		}
		if err != nil || json.Unmarshal(line, &a) != nil {
			t.Fatalf("%s: %v", line, err)
		}
		if len(a.Result.Content) == 0 {
			return string(line), false
		}
		return a.Result.Content[0].Text, a.Result.IsError
	}
	tool := func(name, args string) (string, bool) {
		t.Helper()
		return call("tools/call", fmt.Sprintf(`{"name":%q,"arguments":%s}`, name, args))
	}
	if got, _ := call("initialize", `{"protocolVersion":"2025-06-18"}`); !strings.Contains(got, "2025-06-18") {
		t.Error(got)
	}
	if got, _ := call("tools/list", `{}`); !strings.Contains(got, `"enum":["claude","codex"]`) || !strings.Contains(got, "work_merge") {
		t.Error(got)
	}
	if got, bad := tool("work_merge", `{}`); !bad {
		t.Error(got)
	}
	if got, bad := tool("work_build", `{"order":"x","engine":"gemini"}`); !bad || !strings.Contains(got, "claude, codex") {
		t.Error(got)
	}
	if got, bad := tool("work_build", `{"order":"Make chat.txt","then_review":true,"reviewer":"codex","then_merge":true}`); bad || !strings.Contains(got, "id is") {
		t.Error(got)
	}
	until(t, "the merge", func() bool { runs, _ := b.Runs(); return len(runs) == 1 && runs[0].State == RunAccepted })
	if got, bad := tool("work_wait", `{}`); bad || !strings.Contains(got, "merged into trunk") {
		t.Error(got)
	}
	if got, bad := tool("work_task", `{"do":"add","title":"Later","files":["a.txt"]}`); bad {
		t.Error(got)
	}
	if got, _ := tool("work_status", `{}`); !strings.Contains(got, "Later (open)") || !strings.Contains(got, "Make chat.txt") {
		t.Error(got)
	}
	if b.ToolTitle("work_merge") == "" || b.ToolTitle("other") != "" {
		t.Error("titles")
	}
	until(t, "the word of the merge", func() bool { return len(happened) >= 5 })
	var all []string
	for len(happened) > 0 {
		w := <-happened
		if !w.Chat || w.Title == "" {
			t.Errorf("%+v", w)
		}
		all = append(all, w.What+" "+w.Text)
	}
	if got := strings.Join(all, ", "); got != "build started, build finished, review started, review finished, merge finished" {
		t.Error(got)
	}

	b.Close()
	in.Close()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the program did not end with Marshal")
	}
}
