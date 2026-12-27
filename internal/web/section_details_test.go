package web_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// Work that was ordered in the chat is followed here once, its question is answered
// here, and an answer from another window takes the question away.
func TestWorkFromTheChatIsFollowed(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	var question atomic.Pointer[web.WorkQuestion]
	question.Store(&web.WorkQuestion{ID: "q1", Text: "Which page?", Choices: []web.WorkChoice{{ID: "a", Label: "The first"}}})
	var watched atomic.Int32
	answered := make(chan string, 1)
	needs.Work = web.WorkNeeds{
		Functions: func(context.Context) []web.Function { return nil },
		Jobs: func() []web.WorkJob {
			return []web.WorkJob{{ID: "j1", What: "plan", Title: "A shop", Chat: true, Started: time.Now(), Question: question.Load()}, {ID: "j2", What: "plan", Title: "Of the terminal"}}
		},
		Watch: func(ctx context.Context, id string) (<-chan web.WorkEvent, bool) {
			watched.Add(1)
			events := make(chan web.WorkEvent, 2)
			events <- web.WorkEvent{Kind: web.WorkModeIs, Job: id, Mode: web.WorkMode{ID: "plan", Name: "Plan Mode"}}
			events <- web.WorkEvent{Kind: web.WorkAsked, Job: id, Question: *question.Load()}
			go func() { <-ctx.Done(); close(events) }()
			return events, true
		},
		AnswerJob: func(job, q, choice string) error { answered <- job + q + choice; return nil },
	}
	_, p := openWith(t, needs)
	p.shows("places.work.jobs.0.mode", "Plan Mode")
	p.shows("waits.0.text", "Which page?")
	board := p.shows("places.work.jobs.0.question.text", "Which page?")
	if at(board, "places.work.jobs.0.title") != "A shop" || at(board, "places.work.jobs.1") != nil {
		t.Fatalf("the work of the chat is %v", at(board, "places.work.jobs"))
	}
	job := at(board, "places.work.jobs.0").(fields)
	p.says(p.do("work", "answer", fields{"id": job["id"], "question": at(job, "question.id"), "choice": "a"}), "done")
	if got := <-answered; got != "j1q1a" {
		t.Errorf("the answer went to %s", got)
	}
	p.shows("places.work.jobs.0.question", nil)
	question.Store(&web.WorkQuestion{ID: "q2", Text: "And now?", Choices: []web.WorkChoice{{ID: "a", Label: "Yes"}}})
	p.shows("places.work.jobs.0.question.text", "And now?")
	question.Store(nil)
	p.shows("places.work.jobs.0.question", nil)
	if n := watched.Load(); n != 1 {
		t.Errorf("the job was followed %d times", n)
	}
}

// Everything that work gives of a run stands in the frame, and each new press goes out.
func TestWhatIsToldOfARun(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	went := make(chan string, 4)
	say := func(text string) error { went <- text; return nil }
	job := func(text string) <-chan web.WorkEvent {
		went <- text
		out := make(chan web.WorkEvent, 1)
		out <- web.WorkEvent{Kind: web.WorkFinished}
		close(out)
		return out
	}
	var waits atomic.Bool
	waits.Store(true)
	needs.Work = web.WorkNeeds{
		DefaultFor: func(what string) web.WorkWith {
			return web.WorkWith{Engine: map[string]string{"plan": "claude", "build": "codex", "review": "claude", "design": "claude"}[what]}
		},
		Runs: func() ([]web.Run, error) {
			first := web.Run{ID: "r1", Task: web.Task{Title: "Page"}, State: web.RunRunning, Started: time.Now()}
			if waits.Load() {
				first.Waits = "It waits for a free place."
			}
			return []web.Run{first, {ID: "r2", Task: web.Task{Title: "Shop"}, Engine: "codex", State: web.RunFinished, Conflict: []string{"a.go"}, Files: 2, Follow: "A review follows.",
				Mode: web.WorkMode{Name: "Always Ask"}, Check: &web.WorkCheck{Command: "go test ./...", State: web.CheckFailed}}}, nil
		},
		GoOn: func(_ context.Context, run, note string, _ web.WorkWith) <-chan web.WorkEvent {
			return job(run + " " + note)
		},
		Check:        func(_ context.Context, run string) <-chan web.WorkEvent { return job("check " + run) },
		LastCheck:    func() (*web.WorkCheck, error) { return &web.WorkCheck{State: web.CheckPassed}, nil },
		CheckCommand: func() string { return "go test ./..." },
		Steps: func(string) ([]web.WorkEvent, error) {
			return []web.WorkEvent{{Kind: web.WorkTextPiece, Text: "I "}, {Kind: web.WorkTextPiece, Text: "look."}, {Kind: web.WorkActivityStep, Activity: web.WorkActivity{ID: "1", Title: "Read a.go", State: "started"}},
				{Kind: web.WorkActivityStep, Activity: web.WorkActivity{ID: "1", State: "done"}}}, nil
		},
		StopAll:    func() int { went <- "stop"; return 1 },
		AddTask:    func(t web.Task) error { return say("add " + t.Do) },
		ChangeTask: func(t web.Task) error { return say(t.ID + " " + t.Title + " " + t.Do + " " + t.Done) },
		Talk:       func(run string, on bool) error { return say("talk " + run) },
		Goal:       func() (web.WorkGoal, error) { return web.WorkGoal{Requirements: "Go only"}, nil },
		SaveNotes:  func(r, d string) error { return say(r + "|" + d) },
		ForgetGoal: func() error { return say("forget") },
		Design: func(_ context.Context, text string, _ []web.WorkFile, with web.WorkWith) <-chan web.WorkEvent {
			return job("design " + text + " " + with.Engine)
		},
		ReviewPlan: func(_ context.Context, with web.WorkWith) <-chan web.WorkEvent { return job("plan by " + with.Engine) },
		Leftovers:  func(context.Context) ([]web.Leftover, error) { return []web.Leftover{{ID: "r9", Size: 5}}, nil },
		RemoveLeftovers: func(_ context.Context, ids []string, branches, lose bool) (web.LeftoversRemoved, error) {
			if lose || !branches {
				return web.LeftoversRemoved{}, errors.New("not what was asked")
			}
			return web.LeftoversRemoved{Folders: len(ids)}, nil
		},
		Branches:     func(context.Context) ([]web.WorkBranch, error) { return []web.WorkBranch{{Name: "mine"}}, nil },
		BranchesHeld: func(context.Context) (string, error) { return "One waits.", nil },
		Bring:        func(_ context.Context, branch string) error { return say("bring " + branch) },
		OwnIn: func(_ context.Context, conversation string) ([]web.OwnChanges, error) {
			return []web.OwnChanges{{ID: "since", Name: "Since the last message of " + conversation}}, nil
		},
		OwnDiff: func(context.Context, string) (web.Diff, error) { return web.Diff{}, nil },
	}
	_, p := openWith(t, needs)
	board := p.shows("places.work.runs.0.waits", "It waits for a free place.")
	for path, want := range map[string]any{"runs.1.conflict.0": "a.go", "runs.1.files": 2.0, "runs.1.follow": "A review follows.", "runs.1.mode": "Always Ask", "runs.1.check": "failed",
		"check.state": "passed", "command": "go test ./...", "goal.requirements": "Go only", "usual.plan.engine": "claude", "usual.build.engine": "codex"} {
		if got := at(board, "places.work."+path); got != want {
			t.Errorf("%s is %v, not %v", path, got, want)
		}
	}
	waits.Store(false)
	p.shows("places.work.runs.0.waits", "")
	for _, one := range []struct {
		action, want string
		more         fields
	}{
		{"goon", "r2 This work could not be merged", fields{"id": "r2", "repair": true}}, {"check", "check r2", fields{"id": "r2"}}, {"check", "check ", nil}, {"stopall", "stop", nil},
		{"add", "add One thing", fields{"text": "One thing"}}, {"words", "t1 A B C", fields{"id": "t1", "title": "A", "text": "B", "done": "C"}}, {"talk", "talk r1", fields{"id": "r1", "on": true}},
		{"notes", "a|b", fields{"requirements": "a", "design": "b"}}, {"forget", "forget", nil}, {"design", "design A shop claude", fields{"text": "A shop"}}, {"reviewplan", "plan by claude", nil},
		{"bring", "bring mine", fields{"id": "mine"}},
	} {
		p.says(p.do("work", one.action, one.more), "done")
		if got := <-went; !strings.HasPrefix(got, one.want) {
			t.Errorf("%s did %q", one.action, got)
		}
	}
	if got := p.do("work", "leftovers", fields{"ids": []string{"r9"}, "branches": true}); at(got, "removed.folders") != 1.0 {
		t.Errorf("the old work: %v", got)
	}
	if got := p.json("GET", "/api/places/work?what=steps&run=r2", nil); at(got, "steps.0.text") != "I look." || at(got, "steps.1.state") != "done" || at(got, "steps.1.title") != "Read a.go" {
		t.Errorf("the steps: %v", got)
	}
	if at(p.json("GET", "/api/places/work?what=leftovers", nil), "leftovers.0.id") != "r9" || at(p.json("GET", "/api/places/work?what=branches", nil), "branches.0.name") != "mine" || at(p.json("GET", "/api/places/work?what=branches", nil), "held") != "One waits." {
		t.Error("the old work or the branches are not there")
	}
	// What was changed since the last message belongs to the open conversation.
	p.tell(map[string]any{"action": "resume", "target": "kept-7"})
	p.shows("places.work.own.0.name", "Since the last message of kept-7")
}

func TestARunOnThePage(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`globalThis.can = Object.fromEntries("build plan goon accept decline check steps add words talk notes forget design reviewplan leftovers bring".split(" ").map(k => [k, true]));
	  const run = {started: "2026-01-02T09:00:00Z", ended: "2026-01-02T09:10:00Z", engine: "codex", model: "gpt", why: "", button: {}, conflict: []};
	  globalThis.work = {ready: true, loaded: true, version: 1, can, functions: [], own: [], tasks: [{id: "t1", title: "Page", do: "Make it", done: ""}], command: "go test", check: null,
	    goal: {orders: ["A shop"], requirements: "Go only", design: "", review: {engine: "claude", findings: [{wrong: "A task is missing.", place: "", serious: ""}]}}, usual: {plan: {engine: "claude"}, build: {engine: "codex"}},
	    jobs: [{id: "j1", kind: "build", title: "Waiter", run: "w", state: "running", started: run.started, steps: [], text: "", waits: "It waits for a free place."}],
	    runs: [{...run, id: "w", title: "Waiter", state: "running", waits: "It waits for a free place."}, {...run, id: "a", title: "Clash", state: "finished", yours: true, conflict: ["a.go"], check: "failed", mode: "Always Ask", follow: "A review follows."},
	      {...run, id: "b", title: "Nothing", state: "finished", empty: true}, {...run, id: "c", title: "Older", state: "stopped", next: "a"}]}; show({work});
	  globalThis.rowOf = name => slot.querySelectorAll(".ct-row").find(n => n.querySelector(".ct-name")?.textContent === name)`)
	b.says(`rowOf("Waiter").textContent`, "Waits", "It waits for a free place.")
	b.says(`slot.textContent`, "Let an engine review the plan")
	b.run(`show({work: {...work, version: 2, usual: {...work.usual, review: {engine: "claude"}}}})`)
	b.says(`slot.textContent`, "Let Claude review the plan", "While you choose nothing: Claude plans, Codex builds, Claude reviews.")
	b.run(`show({work: {...work, version: 3}})`)
	b.says(`rowOf("Clash").textContent`, "Let a worker repair it", "same places in a.go", "Tests failed", "Always Ask", "A review follows.")
	if got := b.says(`rowOf("Nothing").textContent`, "Nothing was changed"); strings.Contains(got, "Accept") {
		t.Errorf("work without a change can be accepted: %s", got)
	}
	if got := b.says(`rowOf("Older").textContent`, "A worker went on with it in “Clash”."); strings.Contains(got, "Go on") {
		t.Errorf("work is gone on from twice: %s", got)
	}
	b.says(`slot.textContent`, "While you choose nothing: Claude plans, Codex builds.", "A shop", "Always holds: Go only")
	b.run(`press(rowOf("The tests of your branch"), "Run them")`)
	b.last(`"check",{}`)
	b.run(`press(rowOf("Page"), "Change"); rowOf("Page").querySelectorAll("textarea")[1].value = "Make two"; press(rowOf("Page"), "Save it")`)
	b.last(`"words"`, `"id":"t1"`, `"text":"Make two"`)
	b.run(`answers["/api/places/work?what=leftovers"] = {status: "done", leftovers: [{id: "x", title: "Old", size: 3000000, folder: true, branch: "work/x", commits: true}, {id: "earlier", title: "2 work folders of the older Marshal", size: 7000000, older: true}]}; press(slot, "Look for it")`)
	// What an older Marshal needs is told with its size, and cannot be chosen.
	b.says(`rowOf("What old work still takes on the disk").textContent`, "10 MB", "2 work folders of the older Marshal · 7 MB")
	b.says(`String(slot.querySelectorAll("button").filter(n => n.textContent.includes("older Marshal")).length)`, "0")
	b.run(`press(slot, slot.querySelectorAll("button").map(n => n.textContent).find(n => n.startsWith("Old ·")))`)
	b.says(`rowOf("What old work still takes on the disk").textContent`, "10 MB", "Without its branch that is lost.")
	b.run(`replies.leftovers = {status: "done", removed: {folders: 1, branches: 0, freed: 3000000, kept: []}}; press(slot, "Remove 1 folder")`)
	b.last(`"leftovers",{"ids":["x"]}`)
	b.calm()
}

// A memory is answered as the user saw it, and what is there for all of them is offered.
func TestAMemoryIsAnsweredAsSeen(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	changed := time.Date(2026, 1, 2, 9, 0, 0, 123456789, time.UTC)
	went := make(chan string, 2)
	seen := func(what string, at time.Time) error {
		if !at.Equal(changed) {
			return errors.New("It was changed since you saw it.")
		}
		went <- what
		return nil
	}
	needs.Memory = web.MemoryNeeds{
		Waiting: func() ([]web.Candidate, error) {
			return []web.Candidate{{Memory: web.Memory{ID: "m1", Title: "Tabs", Changed: changed}, Choices: []web.MemoryChoice{{ID: "keep", Label: "Keep"}}}}, nil
		},
		ChooseSeen: func(id, choice string, at time.Time, _ string, _ time.Time) error { return seen(id+choice, at) },
		EditSeen:   func(id, title, _, _ string, at time.Time) error { return seen(id+title, at) },
		Forget:     func(id, why string, at time.Time) error { return seen(id+why, at) },
		History: func(string) ([]web.MemoryStep, error) {
			return []web.MemoryStep{{What: "changed", At: changed, Before: &web.MemoryText{Title: "Spaces"}}}, nil
		},
		BringBack: func(id string, at time.Time) error { return seen(id+" back", at) },
		Gone:      func() ([]web.MemoryGone, error) { return []web.MemoryGone{{Title: "Old"}}, nil },
		WriteFile: func() (string, []byte, error) { return "m.json", []byte("{}"), nil },
		LookInFile: func(content []byte) ([]web.MemoryInFile, error) {
			return []web.MemoryInFile{{ID: "f1", Title: string(content)}}, nil
		},
		TakeFromFile: func(_ []byte, ids []string) (int, error) { return len(ids), nil },
		NotTold:      func() ([]web.MemoryHidden, error) { return []web.MemoryHidden{{Author: "codex"}}, nil },
		Tell:         func(reader, author string, told bool) error { went <- reader + author; return nil },
	}
	_, p := openWith(t, needs)
	board := p.shows("places.memory.waiting.0.title", "Tabs")
	at1 := at(board, "places.memory.waiting.0.changed")
	p.says(p.do("memory", "choose", fields{"id": "m1", "choice": "keep", "seen": "2026-01-02T08:00:00Z"}), "refused", "changed since")
	for _, one := range []struct {
		action, want string
		more         fields
	}{{"choose", "m1keep", fields{"choice": "keep", "seen": at1}}, {"edit", "m1T", fields{"title": "T", "seen": at1}}, {"delete", "m1w", fields{"why": "w", "seen": at1}}, {"bringback", "m1 back", fields{"at": at1}}, {"tell", "codex", fields{"author": "codex"}}} {
		one.more["id"] = "m1"
		p.says(p.do("memory", one.action, one.more), "done")
		if got := <-went; got != one.want {
			t.Errorf("%s did %s", one.action, got)
		}
	}
	if at(p.do("memory", "look", fields{"content": "x"}), "found.0.title") != "x" || at(p.do("memory", "take", fields{"content": "x", "ids": []string{"f1"}}), "taken") != 1.0 {
		t.Error("a file is not read")
	}
	for path, want := range map[string]string{"what=history&id=m1:steps.0.before.title": "Spaces", "what=gone:gone.0.title": "Old", "what=told:hidden.0.author": "codex", "what=file:file.name": "m.json"} {
		ask, where, _ := strings.Cut(path, ":")
		if got := at(p.json("GET", "/api/places/memory?"+ask, nil), where); got != want {
			t.Errorf("%s is %v", path, got)
		}
	}
}

func TestTheHistoryOfAMemoryOnThePage(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.section("memory", "console-memory.js")
	b.run(`const m = {id: "m1", title: "Tabs", body: "Use tabs.", kind: "preference", by: "user", made: "2026-01-01T09:00:00Z", changed: "2026-01-02T09:00:00.123456789Z"};
	  answers["/api/places/memory?what=history"] = {status: "done", steps: [{what: "changed", at: "2026-01-02T09:00:00.123456789Z", before: {title: "Spaces", body: "Use spaces."}}], trouble: ""};
	  answers["/api/places/memory?what=gone"] = {status: "done", gone: [{title: "Port", kind: "fact", kept: true, why: "Wrong", at: "2026-01-01T09:00:00Z"}], trouble: ""};
	  answers["/api/places/memory?what=told"] = {status: "done", hidden: [{reader: "", author: "codex"}], trouble: ""};
	  answers["/api/places/memory?find"] = {entries: [m], trouble: ""};
	  show({memory: {ready: true, waiting: [], trouble: "", version: 1, can: {edit: true, delete: true, history: true, bringback: true, gone: true, told: true, write: true, take: true}}})`)
	b.run(`press(slot, "Open Tabs")`)
	b.says(`slot.textContent`, "You changed it", "What it said until then", "Use spaces.")
	b.run(`press(slot, "Bring this back")`)
	b.last(`"bringback",{"id":"m1","at":"2026-01-02T09:00:00.123456789Z"}`)
	b.run(`press(slot, "Forget it"); slot.querySelector(".me-why input").value = "Wrong"; press(slot, "Yes, forget it")`)
	b.last(`"delete"`, `"why":"Wrong"`, `"seen":"2026-01-02T09:00:00.123456789Z"`)
	b.run(`press(slot, "What was forgotten")`)
	b.says(`slot.querySelector(".pl-drawer").textContent`, "Port", "“Wrong”")
	b.run(`press(slot, "What engines tell each other")`)
	b.run(`slot.querySelector('.pl-drawer [aria-label="Who is told what Codex did"]').querySelectorAll("button").find(n => n.textContent === "Everybody").click()`)
	b.last(`"tell",{"reader":"","author":"codex","told":true}`)
	b.calm()
}

// A kept report is read from the list only, and a check that can wait stops nobody.
func TestReportsAndPrograms(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	file := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(file, []byte(`{"id":"secret-id","summary":"It stopped","os":"linux"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	when := time.Now()
	needs.Install = web.InstallNeeds{
		FirstUse: func(context.Context) []web.Check {
			return []web.Check{{Name: "Your name in Git", Sentence: "It is not set.", CanWait: true}}
		},
		Sent: func(context.Context) ([]web.SentReport, error) {
			return []web.SentReport{{At: when, About: "It stopped", File: file}}, nil
		},
		Inventory: func(context.Context) []web.InventoryLine { return []web.InventoryLine{{Name: "Git", Value: "2.50"}} },
		PrepareReportWith: func(words, contact string) (web.Report, error) {
			return web.Report{ID: words + contact, Issue: "https://example.org/new"}, nil
		},
		SendReport: func(context.Context, string) web.Outcome { return web.Outcome{} },
		KeepReport: func(id string) web.Outcome { return web.Outcome{File: "/r/" + id} },
		ReportFile: func(id string) (string, []byte, error) { return "r.json", []byte(id), nil },
	}
	_, p := openWith(t, needs)
	board := p.shows("places.install.sent.0.file", true)
	got := p.json("GET", "/api/places/install?what=kept&at="+strings.ReplaceAll(at(board, "places.install.sent.0.at").(string), "+", "%2B"), nil)
	if at(got, "fields.0.value") != "It stopped" || strings.Contains(at(got, "file").(string), "secret-id") {
		t.Errorf("the kept report is %v", got)
	}
	p.says(p.json("GET", "/api/places/install?what=kept&at=2020-01-01T00:00:00Z", nil), "refused", "not here")
	if at(p.json("GET", "/api/places/install?what=inventory", nil), "lines.0.value") != "2.50" {
		t.Error("the programs are not listed")
	}
	p.shows("places.install.can.contact", true)
	if at(p.do("install", "prepare", fields{"words": "a", "contact": "b"}), "report.id") != "ab" || at(p.do("install", "keep", fields{"id": "x"}), "outcome.file") != "/r/x" || at(p.do("install", "file", fields{"id": "x"}), "content") != "x" {
		t.Error("a report is not prepared, kept or given as a file")
	}
	p.shows("places.install.checked", true)
	b := newBrowser(t)
	feed := b.whole(p)
	feed()
	b.says(`String(document.querySelector("#console-first").textContent)`)
	if got := b.run(`document.querySelector("#console-first").textContent`).String(); strings.Contains(got, "Git") {
		t.Errorf("the Git name stands before the first message: %s", got)
	}
	b.run(`location.hash = "#console/report"; dispatchEvent(new Event("hashchange"))`)
	feed()
	feed()
	b.says(`document.querySelector("#console-section").textContent`, "Your name in Git")
	b.run(`press(document.querySelector("#console-section"), "Open it")`)
	b.says(`document.querySelector("#console-section").textContent`, "It is in "+file)
	b.run(`press(document.querySelector("#console-section"), "Show the programs and versions")`)
	b.says(`document.querySelector("#console-section").textContent`, "Git · 2.50")
	b.calm()
}

func TestReplyAndRunsWithSavedSettings(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	look := make(chan web.Look, 1)
	look <- web.Look{Navigation: "icons", StatusLine: []string{"branch", "workers", "resets", "tokens", "speed"}}
	var off atomic.Bool
	needs.Settings = web.SettingsNeeds{Look: func(context.Context) <-chan web.Look { return look }, Set: func(context.Context, string, string) error { off.Store(true); return nil }}
	needs.Conversation.Project = func() (web.Project, error) { return web.Project{Name: "notes", Folder: "/notes", Branch: "main"}, nil }
	needs.Limits.Limits = func(context.Context) ([]web.Account, error) {
		return []web.Account{{Engine: "claude", Spans: []web.LimitSpan{{Length: 5 * time.Hour, Resets: time.Now().Add(2*time.Hour + time.Minute)}}}}, nil
	}
	needs.Work.Build = func(ctx context.Context, _ web.Task, _ web.WorkWith) <-chan web.WorkEvent {
		out := make(chan web.WorkEvent)
		go func() { <-ctx.Done(); close(out) }()
		return out
	}
	needs.Team.Engines = func(context.Context) ([]web.TeamEngine, error) {
		why := ""
		if off.Load() {
			why = "It is switched off in Settings."
		}
		return []web.TeamEngine{{ID: "codex", Why: why}}, nil
	}
	_, p := openWith(t, needs)
	f := p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	_ = f
	p.do("work", "build", fields{"text": "A page"})
	p.tell(map[string]any{"action": "send", "text": "Look"})
	p.waitFor("the question", func() bool { return at(p.json("GET", "/api/board", nil), "decision.kind") == "ask" })
	p.act(p.until("the question", func(f frame) bool { return f.Decision != nil }), "choice:card.choose/ask:0", map[string]any{"value": "ask:0"})
	o.answered <- "y"
	p.shows("console.status.tokens", 940)
	p.shows("console.status.rate", 13)
	p.shows("console.status.workers", 1)
	p.shows("console.status.resets.medium", "resets in 2h")
	b := newBrowser(t)
	feed := b.whole(p)
	for range 4 {
		feed()
		b.run(`timers()`)
	}
	b.calm()
	b.says(`document.querySelector("#console-thread").textContent`, "13 tokens/s")
	b.says(`document.querySelector(".cc-context").title`, "940 tokens")
	b.says(`document.querySelector("#console-nav").dataset.mode`, "rail")
	b.says(`document.querySelector("#console-nav #console-open-runs").getAttribute("aria-label")`, "Runs · 1")
	b.run(`document.querySelector("#console-open-runs").click(); timers()`)
	b.says(`document.querySelector("#console-shell").dataset.section`, "tasks")
	b.calm()
	p.shows("workers.0.reason", "")
	p.says(p.do("settings", "set", fields{"id": "engines"}), "done")
	p.shows("workers.0.reason", "It is switched off in Settings.")
}

func TestAntigravityUnderBothNames(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.module("engines", "console-engines.js")
	b.run(`const one = document.createElement("i"), two = document.createElement("i"); engines.engineMark(one, {provider: "agy"}); engines.engineMark(two, {provider: "antigravity"});
	  globalThis.told = engines.engineName("agy") + engines.engineName("antigravity") + one.textContent + two.textContent`)
	b.says("told", "AntigravityAntigravityAA")
}

func TestWorkerWaitsBeforeBuilding(t *testing.T) {
	needs := newOutside().needs()
	var runs kept[[]web.Run]
	start := time.Now().UTC().Truncate(time.Second)
	run := web.Run{ID: "root", Task: web.Task{Title: "Connect catalog, basket and orders"}, Engine: "codex", State: web.RunRunning,
		Started: start.Add(-17 * time.Minute), Waits: "Waits until the work on this branch is merged or put aside."}
	runs.set([]web.Run{run})
	events := make(chan web.WorkEvent, 1)
	needs.Work = web.WorkNeeds{
		Runs: func() ([]web.Run, error) { return runs.get(), nil },
		Watch: func(ctx context.Context, _ string) (<-chan web.WorkEvent, bool) {
			go func() { <-ctx.Done(); close(events) }()
			return events, true
		},
	}
	_, p := openWith(t, needs)
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	p.shows("places.work.jobs.0.waits", run.Waits)
	b.run(`view.now = Date.parse("` + start.Format(time.RFC3339) + `"); show(` + p.text("/api/board") + `.places)`)
	b.says(`slot.textContent`, "1 job has not begun", run.Waits, "Waiting", "17 min")

	run.Queued = run.Started
	run.Waits, run.Started = "", start
	runs.set([]web.Run{run})
	p.do("work", "reload", nil)
	board := p.shows("places.work.runs.0.waits", "")
	if elapsed, ok := at(board, "lanes.items.0.elapsedSec").(float64); !ok || elapsed >= 60 {
		t.Errorf("worker just began, lane seconds = %v", at(board, "lanes.items.0.elapsedSec"))
	}
	b.run(`view.now += 5000; show(` + p.text("/api/board") + `.places)`)
	b.says(`slot.textContent`, "Building", "Waited 17 min")
	if clock := b.says(`slot.querySelector(".ct-clock").textContent`); clock != "5s" {
		t.Errorf("working clock = %s", clock)
	}

	run.State, run.Ended = web.RunFinished, start.Add(38*time.Second)
	runs.set([]web.Run{run})
	events <- web.WorkEvent{Kind: web.WorkFinished}
	p.do("work", "reload", nil)
	p.shows("places.work.runs.0.state", "finished")
	p.shows("places.work.jobs.0.state", "done")
	b.run(`view.now += 33000; show(` + p.text("/api/board") + `.places)`)
	b.says(`slot.querySelectorAll(".ct-row").find(r=>r.textContent.includes("Ready for you")).textContent`, "Waited 17 min", "Worked 38s")
}
