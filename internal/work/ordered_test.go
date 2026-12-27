//go:build external

package work

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
)

// talks is a bench whose tools are reached from conversations, each through the program
// that an engine starts.
type talks struct {
	*bench
	*script
	mu  sync.Mutex
	now map[string]Conversation
}

var manual, byItself = Mode{"default", "Manual"}, Mode{"auto", "Auto"}

func newTalks(t *testing.T) *talks {
	b := newBench(t)
	s := b.scripted(func(folder, text string, _ <-chan struct{}) string {
		if strings.HasPrefix(text, "You review") {
			return "No findings."
		}
		put(t, folder, "made.txt", "made\n")
		return "Done."
	})
	w := &talks{bench: b, script: s, now: map[string]Conversation{
		"one": {Engine: EngineChoice{"claude", "haiku", "low"}, Mode: manual, EngineName: "Claude Code", ModelName: "Haiku 5.5"},
		"two": {Engine: EngineChoice{Engine: "claude"}, Mode: byItself, Free: true, EngineName: "Claude Code"},
	}}
	b.needs.Start = func() EngineChoice { return EngineChoice{"claude", "opus", "max"} }
	b.needs.Engines = func() []Named { return []Named{{"claude", "Claude Code"}, {"codex", "Codex"}} }
	b.needs.Worker = func(engine string) EngineChoice { return EngineChoice{Engine: engine} }
	b.needs.StartMode = func(engine string) Mode { return Mode{engine + "-usual", "Usual"} }
	b.needs.Conversation = func(id string) (Conversation, bool) {
		w.mu.Lock()
		defer w.mu.Unlock()
		c, known := w.now[id]
		return c, known
	}
	return w
}

// opens is what the engine was asked to open so far.
func (w *talks) opens() []Opening {
	w.script.mu.Lock()
	defer w.script.mu.Unlock()
	return slices.Clone(w.opened)
}

// orders calls a tool from a conversation.
func (w *talks) orders(conversation, tool, arguments string) string {
	w.t.Helper()
	start, err := w.ToolsFor("/marshal", conversation)
	if err != nil {
		w.t.Fatal(err)
	}
	in, engine := io.Pipe()
	out, answers := io.Pipe()
	go func() {
		_, _ = New().ServeTools(start.Args, in, answers)
		answers.Close()
	}()
	defer engine.Close()
	fmt.Fprintf(engine, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`+"\n", tool, arguments)
	line, err := bufio.NewReader(out).ReadBytes('\n')
	var a struct {
		Result struct{ Content []struct{ Text string } }
	}
	if err != nil || json.Unmarshal(line, &a) != nil || len(a.Result.Content) == 0 {
		w.t.Fatalf("%s: %s %v", tool, line, err)
	}
	return a.Result.Content[0].Text
}

// asked is the one job that asks whether it may start.
func (w *talks) asked() Job {
	w.t.Helper()
	jobs := w.Jobs()
	if len(jobs) != 1 || !jobs[0].Asks || jobs[0].Question == nil {
		w.t.Fatalf("nobody is asked: %+v", jobs)
	}
	return jobs[0]
}

func (w *talks) ends(id string) Run {
	w.t.Helper()
	until(w.t, "the end", func() bool { return w.run(id).State != Running && len(w.Jobs()) == 0 })
	return w.run(id)
}

// A worker ordered in a conversation that asks before changes starts after a Yes only, and
// then runs as the conversation does, whatever a new conversation would begin with.
func TestWorkerRunsAsTheConversation(t *testing.T) {
	w := newTalks(t)
	happened := make(chan Happening, 99)
	w.needs.Happened = func(h Happening) { happened <- h }
	const who = "Claude Code · Haiku 5.5 · low effort · Manual"

	said := w.orders("one", "work_build", `{"order":"Make made.txt","then_review":true,"then_merge":true}`)
	j := w.asked()
	if !strings.Contains(said, "Nothing has started yet") || !strings.Contains(said, who) || !strings.Contains(said, j.ID) {
		t.Error(said)
	}
	if r := w.run(j.ID); r.Question == nil || r.Waits != waitsForIt || r.Branch != "" {
		t.Errorf("%+v", r)
	}
	q := j.Question
	for _, want := range []string{"Make made.txt", who, "Accept in Tasks"} {
		if !strings.Contains(q.Text, want) {
			t.Errorf("%q is not in %s", want, q.Text)
		}
	}
	if len(q.Choices) != 2 || q.Choices[0].No || !q.Choices[1].No {
		t.Errorf("%+v", q.Choices)
	}
	if len(w.opens()) != 0 || w.git("branch", "--list", "marshal*") != "" {
		t.Fatal("something was begun before the Yes")
	}
	if err := w.Answer(j.ID, q.ID, q.Choices[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := w.Answer(j.ID, q.ID, q.Choices[1].ID); err == nil {
		t.Error("a second click was taken")
	}
	acceptReady(t, w.Head, j.ID)
	until(t, "the merge", func() bool { return w.run(j.ID).State == RunAccepted && len(w.Jobs()) == 0 })
	all := w.opens()
	if len(all) != 2 || all[0].Role != Worker || all[1].Role != Reviewer {
		t.Fatalf("%+v", all)
	}
	for _, o := range all {
		if o.Engine != (EngineChoice{"claude", "haiku", "low"}) || o.Mode != manual {
			t.Errorf("%s: %+v in %+v", o.Role, o.Engine, o.Mode)
		}
	}
	var told []string
	for len(happened) > 0 {
		h := <-happened
		if h.What == "build" {
			told = append(told, h.Text)
		}
	}
	if !slices.Equal(told, []string{asksWords, "started", "finished"}) {
		t.Errorf("%q", told)
	}
}

// Another model that the user has set for workers counts before that of the conversation,
// and is named.
func TestSettingForWorkersCounts(t *testing.T) {
	w := newTalks(t)
	w.needs.Worker = func(engine string) EngineChoice {
		if engine == "codex" {
			return EngineChoice{Engine: engine}
		}
		return EngineChoice{"claude", "sonnet", "high"}
	}
	w.needs.Titles = func(_, model string) (string, string) {
		return "", map[string]string{"sonnet": "Sonnet 5.6"}[model]
	}
	const who = "Claude Code · Sonnet 5.6 · high effort · Manual"
	said := w.orders("one", "work_build", `{"order":"Make made.txt"}`)
	j := w.asked()
	if !strings.Contains(said, who) || !strings.Contains(j.Question.Text, who) {
		t.Errorf("%s\n%s", said, j.Question.Text)
	}
	if title := w.StepTitle("one", "work_build", []byte(`{"order":"Make made.txt"}`)); title != "Start a worker ("+who+"): Make made.txt" {
		t.Error(title)
	}
	if title := w.StepTitle("one", "work_build", []byte(`{"order":"Make made.txt","engine":"codex"}`)); title != "Start a worker (Codex · its usual model · Usual): Make made.txt" {
		t.Error(title)
	}
	if title := w.StepTitle("one", "work_build", nil); title != "Start a worker" {
		t.Error(title)
	}
	w.Answer(j.ID, j.Question.ID, "yes")
	w.ends(j.ID)
	if o := w.opens(); len(o) != 1 || o[0].Engine != (EngineChoice{"claude", "sonnet", "high"}) || o[0].Mode != manual {
		t.Errorf("%+v", o)
	}
}

// After a No nothing is there and nothing waits; the result that the worker was to go on
// with counts as before.
func TestNoStartsNothing(t *testing.T) {
	w := newTalks(t)
	w.orders("two", "work_build", `{"order":"Make made.txt"}`)
	first := w.Jobs()
	until(t, "the first", func() bool { runs, _ := w.Runs(); return len(runs) == 1 && runs[0].State == RunFinished })
	runs, _ := w.Runs()
	if len(first) > 0 && first[0].Asks {
		t.Error("a free conversation was asked")
	}
	w.orders("one", "work_again", `{"note":"Make it blue"}`)
	j := w.asked()
	if !strings.Contains(j.Question.Text, "Make it blue") || !strings.Contains(j.Question.Text, "Haiku") {
		t.Error(j.Question.Text)
	}
	w.Answer(j.ID, j.Question.ID, "no")
	r := w.ends(j.ID)
	if r.State != RunStopped || r.Why != saidNo || r.Wants != "" || r.Branch != "" || len(w.opens()) != 1 {
		t.Errorf("%+v", r)
	}
	if old := w.run(runs[0].ID); old.Wants != WantsWord || old.Why != "" || old.Newer != "" {
		t.Errorf("%+v", old)
	}
	if text, err := w.receipt(j.ID); err != nil || !strings.Contains(text, noWords) || strings.Contains(text, "not ended") {
		t.Errorf("%s %v", text, err)
	}

	// A stop is no Yes, and neither is the end of Marshal.
	w.orders("one", "work_build", `{"order":"Other"}`)
	j = w.asked()
	w.Stop(j.ID)
	if r := w.ends(j.ID); r.Why != stoppedBefore || w.Answer(j.ID, j.Question.ID, "yes") == nil {
		t.Errorf("%+v", r)
	}
	w.orders("one", "work_build", `{"order":"Third"}`)
	w.asked()
	w.Close()
	if len(w.opens()) != 1 {
		t.Errorf("%+v", w.opens())
	}
}

// What a conversation leaves to its engine is left to it for the work too, a changed mode
// counts from the next order on, and everything that is ordered keeps to it, also when
// the user goes on with it in a window later.
func TestOrdersFollowTheConversation(t *testing.T) {
	w := newTalks(t)
	usual := EngineChoice{Engine: "claude"}
	said := w.orders("two", "work_build", `{"order":"Make made.txt"}`)
	until(t, "the build", func() bool { return len(w.opens()) == 1 })
	if o := w.opens()[0]; o.Engine != usual || o.Mode != byItself || !strings.Contains(said, "Claude Code · its usual model · Auto") {
		t.Errorf("%+v %s", o, said)
	}
	runs, _ := w.Runs()
	first := w.ends(runs[0].ID)
	if first.Conversation != "two" {
		t.Fatal("missing ordering conversation")
	}
	w.bench.last(w.Rework(context.Background(), ReworkOrder{Run: first.ID, Note: "More", Engine: first.Ordered}))
	again, err := w.SavedRuns()
	if err != nil || len(again) != 2 || again[0].Conversation != "two" || again[1].Conversation != "two" {
		t.Fatal("rework lost the ordering conversation", err)
	}
	if o := w.opens()[1]; o.Engine != usual || o.Mode != byItself {
		t.Errorf("%+v", o)
	}

	w.mu.Lock()
	c := w.now["two"]
	c.Mode, c.Free, c.Engine.Model, c.ModelName = manual, false, "haiku", "Haiku 5.5" // both were changed in the open conversation
	w.now["two"] = c
	w.mu.Unlock()
	for i, one := range [][2]string{{"work_plan", `{"order":"Do a"}`}, {"work_design", `{"order":"Do a"}`}, {"work_check_plan", `{}`}} {
		w.orders("two", one[0], one[1])
		until(t, one[0], func() bool { return len(w.opens()) == 3+i && len(w.Jobs()) == 0 })
		if o := w.opens()[2+i]; o.Engine != (EngineChoice{Engine: "claude", Model: "haiku"}) || o.Mode != manual {
			t.Errorf("%s: %+v", one[0], o)
		}
	}
	w.orders("two", "work_build", `{"order":"Again","engine":"codex"}`)
	j := w.asked()
	if !strings.Contains(j.Question.Text, "Codex · its usual model · Usual") {
		t.Error(j.Question.Text)
	}
	w.Stop(j.ID)
	w.ends(j.ID)

	// Nobody knows this conversation, so the user is asked.
	w.orders("gone", "work_build", `{"order":"Fourth"}`)
	if j := w.asked(); !strings.Contains(j.Question.Text, "opus") {
		t.Error(j.Question.Text)
	}
}

// Before the Yes nothing is said to be built, and after it the worker counts as one.
func TestAskedWorkerIsNotBuilding(t *testing.T) {
	w := newTalks(t)
	task, _ := w.AddTask(Task{Title: "Make made.txt"})
	w.orders("one", "work_build", `{"task":"`+task.ID+`"}`)
	j := w.asked()
	digest, _ := w.Digest()
	if !w.run(j.ID).Asks || j.Waits != waitsForIt || !strings.Contains(digest, "waits for the user to press Start") || strings.Contains(digest, "Yes") || strings.Contains(digest, "a worker is at it") ||
		!strings.Contains(w.hands(), "has not started") || w.Functions(context.Background())[2].Why != "A worker waits for you to press Start." {
		t.Errorf("%+v\n%s\n%s", j, digest, w.hands())
	}
	w.Answer(j.ID, j.Question.ID, "yes")
	if r := w.ends(j.ID); r.Asks || r.State != RunFinished {
		t.Errorf("%+v", r)
	}
}

// A conversation can be opened before the models of its engine are read. Once they are,
// its steps name them.
func TestNamesAreLearnedLater(t *testing.T) {
	w := newTalks(t)
	w.needs.Worker = func(string) EngineChoice { return EngineChoice{"claude", "sonnet", ""} }
	read := false
	w.needs.Titles = func(_, model string) (string, string) {
		if read && model == "sonnet" {
			return "", "Sonnet 5.6"
		}
		return "", ""
	}
	if _, err := w.ToolsFor("marshal", "one"); err != nil {
		t.Fatal(err)
	}
	title := func() string { return w.StepTitle("one", "work_build", []byte(`{"order":"Make made.txt"}`)) }
	if got := title(); !strings.Contains(got, "· sonnet ·") {
		t.Error(got)
	}
	read = true
	w.LearnNames()
	if got := title(); !strings.Contains(got, "· Sonnet 5.6 ·") {
		t.Error(got)
	}
}
