//go:build external

package work

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/work/tools"
)

// The chat reads what waits and what happened, gets a receipt for every order, claims a
// task, and finds the review of the user's own changes, also after a restart.
func TestChatLooksThingsUp(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	b.scripted(func(folder, text string, stop <-chan struct{}) string {
		switch {
		case strings.HasPrefix(text, "You review"):
			return "Finding: low | a.txt:1 | short"
		case strings.HasPrefix(text, "You plan"):
			return "Task: Alpha\nHead: alpha\nDo: a"
		case strings.Contains(text, "The task: Endless"):
			<-stop
		}
		put(t, folder, "a.txt", "two\n")
		return strings.Repeat("word ", 300) + "the very end"
	})
	b.needs.Engines = func() []Named { return []Named{{"played", "Played"}} }
	h := b.Head
	tool := func(name string, args map[string]any) string {
		t.Helper()
		call := tools.Call{}
		for k, v := range args {
			call[k], _ = json.Marshal(v)
		}
		for _, one := range h.tools() {
			if one.Name == name {
				text, err := one.Run(ctx, call)
				if err != nil {
					return "error: " + err.Error()
				}
				return text
			}
		}
		t.Fatalf("no tool %s", name)
		return ""
	}
	id := func(answer string) string {
		_, after, _ := strings.Cut(answer, "Its id is ")
		return strings.TrimSuffix(after, ".")
	}
	has := func(got string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%q is not in %s", want, got)
			}
		}
	}
	has(tool("work_status", map[string]any{"only": "waiting"}), "Nothing waits")
	plan := id(tool("work_plan", map[string]any{"order": "Do a"}))
	until(t, "the plan", func() bool { all, _ := b.Tasks(); return len(all) == 1 && len(b.Jobs()) == 0 })
	has(tool("work_receipt", map[string]any{"id": plan}), "the plan “Do a” started", "the plan “Do a” finished")
	has(tool("work_receipt", map[string]any{"id": "nothing"}), "error: There is no order")

	tasks, _ := b.Tasks()
	task := tasks[0].ID
	tool("work_task", map[string]any{"do": "claim", "task": task})
	b.Arrange(task, nil, []string{"a.txt"})
	has(tool("work_build", map[string]any{"task": task}), "error: You have claimed")
	has(tool("work_status", nil), "release it before sending it to a checked worker")
	if open, _ := b.openTasks(); len(open) != 0 {
		t.Error("a claimed task is given to a planner")
	}
	tool("work_task", map[string]any{"do": "release", "task": task})
	run := id(tool("work_build", map[string]any{"task": task}))
	until(t, "the build", func() bool { return b.run(run).State == RunFinished })
	has(tool("work_result", nil), "the very end", "It has no review")
	has(tool("work_status", map[string]any{"only": "waiting"}), "“Alpha” (run "+run+")")
	has(tool("work_task", map[string]any{"do": "claim", "task": task}), "error: A worker")

	long := id(tool("work_build", map[string]any{"order": "Endless"}))
	has(tool("work_status", map[string]any{"only": "engines"}), "- played: Played", "Endless")
	has(tool("work_pause", map[string]any{"run": long}), "is paused")
	has(tool("work_wait", map[string]any{"run": long}), "paused by the user")
	has(tool("work_status", map[string]any{"only": "waiting"}), "is paused by the user")
	has(tool("work_pause", map[string]any{"go_on": true}), "goes on")
	has(tool("work_status", map[string]any{"only": "advice"}), "no advice on the time")

	put(t, b.repo, "a.txt", "mine\n")
	tool("work_review", map[string]any{"own": true})
	until(t, "the review", func() bool { all, _ := b.ReviewsOfChanges(); return len(all) == 1 && len(b.Jobs()) == 0 })
	b.Close()
	h = New()
	h.Connect(b.needs)
	defer h.Close()
	has(tool("work_status", nil), "Reviews of the user's own changes", "low a.txt:1: short")
	has(tool("work_status", map[string]any{"only": "events"}), "plan “Do a” finished", "review “Changes in no commit yet” started")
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
	until(t, "the worker", func() bool { runs, _ := b.SavedRuns(); return len(runs) == 1 })
	runs, _ := b.SavedRuns()
	acceptReady(t, b.Head, runs[0].ID)
	until(t, "the merge", func() bool { runs, _ := b.Runs(); return len(runs) == 1 && runs[0].State == RunAccepted })
	if got, bad := tool("work_wait", `{}`); bad || !strings.Contains(got, "accepted into trunk") {
		t.Error(got)
	}
	if got, bad := tool("work_task", `{"do":"add","title":"Later","files":["a.txt"]}`); bad {
		t.Error(got)
	}
	if got, _ := tool("work_status", `{}`); !strings.Contains(got, "Later (open)") || !strings.Contains(got, "Make chat.txt") {
		t.Error(got)
	}
	if b.ToolTitle("work_merge") != "Ask to accept the work" || b.ToolTitle("work_put_aside") != "Decline the work" || b.ToolTitle("other") != "" {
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

// An engine reads the whole list of tasks, of the work and of what happened, page by page,
// each thing once.
func TestStatusByPages(t *testing.T) {
	w := newTalks(t)
	for i := range 120 {
		if _, err := w.AddTask(Task{Title: fmt.Sprintf("Task no %d.", i)}); err != nil {
			t.Fatal(err)
		}
		w.save(kept{Run: Run{ID: newID(), Task: Task{Title: fmt.Sprintf("Work no %d.", i)}, State: RunFailed, Started: time.Now()}})
		w.happened(about{what: "merge", title: fmt.Sprintf("Event no %d.", i)}, "finished")
	}
	ask := regexp.MustCompile(`only “(\w+)”, after “(\w+)”`)
	digest, _ := w.Digest()
	if all := ask.FindAllStringSubmatch(digest, -1); len(all) != 1 || all[0][1] != "work" || !strings.Contains(digest, "Task no 119. (open)") {
		t.Fatalf("the short state hides a task or does not lead to the older work: %q", all)
	}
	for only, name := range map[string]string{"tasks": "Task", "work": "Work", "events": "Event"} {
		all, after := "", ""
		for pages := 0; ; pages++ {
			text := w.orders("one", "work_status", fmt.Sprintf(`{"only":%q,"after":%q}`, only, after))
			all += text
			next := ask.FindStringSubmatch(text)
			if next == nil {
				break
			}
			if after = next[2]; next[1] != only || pages > 20 {
				t.Fatalf("%s: %q", only, next)
			}
		}
		for i := range 120 {
			if n := strings.Count(all, fmt.Sprintf("%s no %d.", name, i)); n != 1 {
				t.Errorf("%s no %d is there %d times", name, i, n)
			}
		}
	}
	for _, wrong := range []string{`{"after":"x"}`, `{"only":"tasks","after":"x"}`} {
		if text := w.orders("one", "work_status", wrong); strings.Contains(text, "Task no") {
			t.Errorf("%s: %s", wrong, text)
		}
	}
}

// The chat's orders about a named piece of work reach that one, also while another worker
// is at work.
func TestOrdersAboutNamedWork(t *testing.T) {
	w := newTalks(t)
	merged := make(chan Happening, 1)
	w.needs.Happened = func(e Happening) {
		if e.What == "merge" && e.Text == "finished" {
			merged <- e
		}
	}
	s := w.scripted(func(folder, text string, stop <-chan struct{}) string {
		if strings.Contains(text, "The task: Endless") || strings.Contains(text, "Use one file") {
			<-stop
			return "Stopped."
		}
		put(t, folder, "made.txt", "made\n")
		return "Done."
	})
	w.needs.Rules = func() Rules { return Rules{TestCommand: "make test"} }
	tested := ""
	w.runTests = func(_ context.Context, _, command string, out io.Writer) int {
		tested = command
		fmt.Fprint(out, "all is well")
		return 0
	}
	has := func(tool, arguments, want string) {
		t.Helper()
		if got := w.orders("two", tool, arguments); !strings.Contains(got, want) {
			t.Errorf("%s %s: %q is not in %s", tool, arguments, want, got)
		}
	}
	one, two := w.build("One"), w.build("Two")
	long := w.start(BuildOrder{Task: Task{Title: "Endless"}})
	named := func(id string) string { return fmt.Sprintf(`{"run":%q}`, id) }

	has("work_changes", `{}`, "pieces of work fit")
	has("work_changes", named(one.ID), "made.txt: added, +1 -0")
	has("work_test", named(one.ID), "The tests of “One” run")
	until(t, "the tests", func() bool { return w.run(one.ID).Check != nil })
	if c := w.run(one.ID).Check; c.State != CheckPassed || tested != "make test" || w.run(two.ID).Check != nil {
		t.Errorf("%+v with %q", c, tested)
	}
	has("work_put_aside", named(two.ID), "The work was declined and is kept on the branch "+two.Branch+".")
	after := w.start(BuildOrder{Task: Task{Title: "After"}, AfterRun: long})
	has("work_stop", named(after), "being stopped")
	until(t, "the stop", func() bool { return w.run(after).State != Running })
	has("work_put_aside", named(after), "The work was declined. Nothing of it had begun.")
	has("work_status", `{}`, "declined")
	has("work_merge", named(one.ID), "Accept in Tasks")
	acceptReady(t, w.Head, one.ID)
	select {
	case e := <-merged:
		if e.Run != one.ID || e.Conversation != "two" {
			t.Error(e)
		}
	default:
		t.Error("missing merge notice")
	}
	if a, b := w.run(one.ID).State, w.run(two.ID).State; a != RunAccepted || b != RunDeclined {
		t.Errorf("%s and %s", a, b)
	}

	has("work_say", fmt.Sprintf(`{"run":%q,"text":"Use one file","now":true}`, long), "The worker gets it")
	until(t, "the words", func() bool { return strings.Contains(s.texts(), "Use one file") })
	has("work_stop", named("nothing"), "Nothing runs under this id")
	has("work_stop", named(long), "It is being stopped")
	until(t, "the end", func() bool { return w.run(long).State != Running })
}
