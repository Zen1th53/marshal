package web_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

type fields = map[string]any

// at walks into what the page gets: "places.work.jobs.0.state".
func at(v any, path string) any {
	for _, step := range strings.Split(path, ".") {
		switch x := v.(type) {
		case fields:
			v = x[step]
		case []any:
			i := 0
			if _, err := fmt.Sscan(step, &i); err != nil || i >= len(x) {
				return nil
			}
			v = x[i]
		default:
			return nil
		}
	}
	return v
}

func (p *page) json(method, path string, body any) fields {
	p.t.Helper()
	data, _ := json.Marshal(body)
	_, text := p.raw(method, path, string(data))
	var out fields
	_ = json.Unmarshal([]byte(text), &out)
	return out
}

func (p *page) raw(method, path, body string) (int, string) {
	p.t.Helper()
	q, _ := http.NewRequest(method, p.base+path, strings.NewReader(body))
	q.Header.Set("Authorization", "Bearer "+p.bearer)
	if method == http.MethodPost {
		q.Header.Set("Origin", p.base)
		q.Header.Set("Content-Type", "application/json")
	}
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		p.t.Fatal(err)
	}
	defer r.Body.Close()
	text, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(text)
}

// do presses a button of a section and returns the answer.
func (p *page) do(section, action string, more fields) fields {
	p.t.Helper()
	body := fields{"section": section, "action": action}
	for k, v := range more {
		body[k] = v
	}
	return p.json("POST", "/api/do", body)
}

// shows waits until the page is told want at path.
func (p *page) shows(path string, want any) fields {
	p.t.Helper()
	var got any
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		board := p.json("GET", "/api/board", nil)
		if got = at(board, path); fmt.Sprint(got) == fmt.Sprint(want) {
			return board
		}
	}
	p.t.Fatalf("%s is %v, not %v", path, got, want)
	return nil
}

func (p *page) says(answer fields, status string, words ...string) {
	p.t.Helper()
	if answer["status"] != status {
		p.t.Fatalf("the answer is %v", answer)
	}
	for _, w := range words {
		if !strings.Contains(fmt.Sprint(answer["text"]), w) {
			p.t.Errorf("%v does not say %q", answer, w)
		}
	}
}

func newOutside() *outside {
	return &outside{answered: make(chan string), stopped: make(chan string, 1), kept: map[string]string{}}
}

// Without its needs every section says so, and refuses what it does not offer.
func TestSectionsWithoutNeeds(t *testing.T) {
	_, p := open(t, newOutside())
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	board := p.json("GET", "/api/board", nil)
	for _, name := range []string{"settings", "work", "map", "memory", "logs", "limits", "team", "computer"} {
		if at(board, "places."+name+".ready") != false {
			t.Errorf("%s is ready without its needs", name)
		}
		p.says(p.do(name, "build", nil), "refused", "not offered")
		p.json("GET", "/api/places/"+name+"?run=1", nil)
	}
	if board["look"] != nil {
		t.Errorf("a look came from nowhere: %v", board["look"])
	}
	p.says(p.do("install", "look", nil), "refused", "not offered")
	p.says(p.do("nowhere", "look", nil), "refused")
}

func TestSecurityIsLocked(t *testing.T) {
	_, p := open(t, newOutside())
	board := p.json("GET", "/api/board", nil)
	if at(board, "places.security.locked") != true || at(board, "places.security.says") != "Security is coming soon." {
		t.Errorf("the frame does not list Security as locked: %v", at(board, "places.security"))
	}
	p.says(p.do("security", "look", nil), "refused")
}

func TestNewConversationStartsAsSet(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	var mu sync.Mutex
	start := [3]string{"codex", "gpt", "high"}
	needs.Conversation.Start = func() (string, string, string) {
		mu.Lock()
		defer mu.Unlock()
		return start[0], start[1], start[2]
	}
	_, p := openWith(t, needs)
	f := p.until("the start", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	if f.Conversation.Facts.Provider != "codex" || f.Conversation.Facts.Level.Current != "high" {
		t.Fatalf("not what was set: %+v", f.Conversation.Facts)
	}
	mu.Lock()
	start = [3]string{}
	mu.Unlock()
	p.act(f, "say", map[string]any{"action": "say", "text": "bad button"})
	f = p.until("the end", func(f frame) bool { return len(f.Thread.Turns) == 1 && f.Thread.Turns[0].State == "failed" })
	if m := o.got[0]; m.Engine != "codex" || m.Model != "gpt" || m.Effort != "high" {
		t.Fatalf("sent with %+v", m)
	}
	p.talk("/api/conversation", map[string]any{"action": "new"})
	f = p.until("a new one", func(f frame) bool { return len(f.Thread.Turns) == 0 })
	if f.Conversation.Facts.Provider != "claude" || f.Conversation.Facts.Level.Current != "low" {
		t.Fatalf("the new conversation does not start anew: %+v", f.Conversation.Facts)
	}
	// Nothing was picked: the first message fixes what it went with.
	p.act(f, "say", map[string]any{"action": "say", "text": "bad button"})
	p.until("the second end", func(f frame) bool { return len(f.Thread.Turns) == 1 && f.Thread.Turns[0].State == "failed" })
	if m := o.got[1]; m.Engine != "claude" || m.Model != "opus" || m.Effort != "low" {
		t.Fatalf("sent with %+v", m)
	}
}

func TestFollowsARunningReply(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	needs.Conversation.Open = func(string) ([]web.Turn, error) {
		return []web.Turn{{ID: "1", Text: "From the other window", Engine: "codex", State: web.TurnRunning, Reply: []web.Part{{Text: "Hal"}}}}, nil
	}
	events := make(chan web.Event)
	needs.Conversation.Follow = func(_ context.Context, id string) (<-chan web.Event, bool) { return events, id == "kept-9" }
	_, p := openWith(t, needs)
	p.talk("/api/conversation", map[string]any{"action": "resume", "target": "kept-9"})
	ask := web.Question{ID: "q", Text: "Go on?", Choices: []web.Choice{{ID: "y", Label: "Yes"}}}
	events <- web.Event{Kind: web.TextPiece, Text: "Half and more."}
	events <- web.Event{Kind: web.Asked, Question: ask}
	f := p.until("the question", func(f frame) bool { return f.Decision != nil })
	if turn := f.Thread.Turns[0]; turn.State != "streaming" || len(turn.Blocks) != 1 || turn.Blocks[0].Text != "Half and more." {
		t.Fatalf("not the running reply: %+v", turn)
	}
	// The other window answers, and stops the reply later.
	ask.Answer = "y"
	events <- web.Event{Kind: web.Asked, Question: ask}
	f = p.until("the card settled", func(f frame) bool { return f.Decision == nil })
	if b := f.Thread.Turns[0].Blocks; b[len(b)-1].Text != "Go on? · Yes" {
		t.Fatalf("the answer is not shown: %+v", b)
	}
	events <- web.Event{Kind: web.Finished, Stopped: true}
	close(events)
	f = p.until("the end", func(f frame) bool { return f.Thread.Turns[0].Cut != "" })
	if turn := f.Thread.Turns[0]; turn.State != "interrupted" || turn.Cut != "Stopped by you" {
		t.Fatalf("not a stop: %+v", turn)
	}
}

func TestLogs(t *testing.T) {
	needs := newOutside().needs()
	needs.Logs.LastLines = func(int) ([]web.LogLine, error) {
		return []web.LogLine{{Time: time.Now(), Text: "Project opened."}, {Time: time.Now(), Text: "The engine did not start.", Kind: "failed"}}, nil
	}
	_, p := openWith(t, needs)
	board := p.shows("activity.0.text", "The engine did not start.")
	if at(board, "activity.0.tone") != "bad" || at(board, "activity.1.text") != "Project opened." {
		t.Fatalf("the lines are %v", board["activity"])
	}
}

func TestSettings(t *testing.T) {
	needs := newOutside().needs()
	var mu sync.Mutex
	chosen := "default"
	looks := make(chan web.Look, 2)
	looks <- web.Look{Appearance: "dark", Navigation: "icons", StatusLine: []string{"clock", "engine"}}
	needs.Settings = web.SettingsNeeds{
		Settings: func(context.Context) ([]web.SettingGroup, error) {
			mu.Lock()
			defer mu.Unlock()
			return []web.SettingGroup{{Heading: "Work", Settings: []web.Setting{{ID: "permissions", Title: "Permissions a new conversation starts with", Kind: web.SettingChoose,
				Parts: []web.SettingPart{{Options: []web.SettingOption{{ID: "plan", Name: "Plan Mode", Chosen: chosen == "plan"}, {ID: "default", Name: "Always Ask", Chosen: chosen == "default"}}}}}}}}, nil
		},
		Set: func(_ context.Context, id, option string) error {
			if id != "permissions" {
				return errors.New("There is no such setting.")
			}
			mu.Lock()
			defer mu.Unlock()
			chosen = option
			return nil
		},
		Look: func(context.Context) <-chan web.Look { return looks },
	}
	w, p := openWith(t, needs)
	board := p.shows("look.appearance", "dark")
	if at(board, "statusLine") != nil {
		t.Fatalf("the status line is %v", at(board, "statusLine"))
	}
	p.shows("places.settings.groups.0.settings.0.parts.0.options.1.chosen", true)
	p.says(p.do("settings", "set", fields{"id": "permissions", "option": "plan"}), "done")
	p.shows("places.settings.groups.0.settings.0.parts.0.options.0.chosen", true)
	p.says(p.do("settings", "set", fields{"id": "x"}), "refused", "no such setting")
	looks <- web.Look{Appearance: "light"}
	p.shows("look.appearance", "light")
	close(looks)
	w.Close()
}

func TestWork(t *testing.T) {
	needs := newOutside().needs()
	var mu sync.Mutex
	run := web.Run{ID: "r1", Task: web.Task{Title: "Add a page"}, State: web.RunRunning, Started: time.Now()}
	events, answered := make(chan web.WorkEvent), make(chan string, 1)
	var with web.WorkWith
	needs.Work = web.WorkNeeds{
		Functions: func(context.Context) []web.Function { return []web.Function{{ID: "build", Name: "Build", Ready: true}} },
		Tasks:     func() ([]web.Task, error) { return []web.Task{{ID: "t1", Title: "Add a page"}}, nil },
		Runs: func() ([]web.Run, error) {
			mu.Lock()
			defer mu.Unlock()
			if with.Engine == "" {
				return nil, nil
			}
			return []web.Run{run}, nil
		},
		Build: func(_ context.Context, task web.Task, w web.WorkWith) <-chan web.WorkEvent {
			mu.Lock()
			defer mu.Unlock()
			with = w
			return events
		},
		AnswerJob: func(job, question, choice string) error { answered <- job + question + choice; return nil },
		Diff: func(context.Context, string) (web.Diff, error) {
			return web.Diff{Added: 2, Files: []web.Changed{{Path: "page.go", Change: "added"}}}, nil
		},
		Accept: func(_ context.Context, id, _, _ string) (web.Delivery, error) {
			mu.Lock()
			defer mu.Unlock()
			run.State = web.RunAccepted
			return web.Delivery{Branch: "worker", Into: "main"}, nil
		},
	}
	_, p := openWith(t, needs)
	p.shows("conversation.facts.provider", "claude")
	p.shows("places.work.tasks.0.title", "Add a page")
	p.says(p.do("work", "build", fields{}), "refused", "Write first")
	p.says(p.do("work", "build", fields{"id": "t1"}), "done")
	p.says(p.do("work", "build", fields{"id": "t1"}), "refused", "already")
	events <- web.WorkEvent{Kind: web.WorkProgress, Job: "r1", Text: "Installing…"}
	p.shows("places.work.jobs.0.progress", "Installing…")
	events <- web.WorkEvent{Kind: web.WorkAsked, Job: "r1", Question: web.WorkQuestion{ID: "q", Text: "Run it?", Choices: []web.WorkChoice{{ID: "y", Label: "Yes"}}}}
	board := p.shows("places.work.jobs.0.question.text", "Run it?")
	p.shows("places.work.runs.0.id", "r1")
	p.says(p.do("work", "answer", fields{"id": at(board, "places.work.jobs.0.id"), "question": at(board, "places.work.jobs.0.question.id"), "choice": "y"}), "done")
	if got := <-answered; got != "r1qy" {
		t.Fatalf("answered %s", got)
	}
	mu.Lock()
	run.State = web.RunFinished
	if with.Engine != "claude" || with.Model != "opus" {
		t.Errorf("built with %+v", with)
	}
	mu.Unlock()
	events <- web.WorkEvent{Kind: web.WorkFinished, Job: "r1"}
	close(events)
	p.shows("places.work.runs.0.state", "finished")
	if one := p.json("GET", "/api/places/work?run=r1", nil); at(one, "diff.files.0.path") != "page.go" {
		t.Fatalf("the run is %v", one)
	}
	if done := p.do("work", "accept", fields{"id": "r1"}); at(done, "delivery.into") != "main" {
		t.Fatalf("accepted: %v", done)
	}
	p.shows("places.work.runs.0.state", "accepted")
}

func TestMap(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	sent := make(chan web.Message, 1)
	needs.Conversation.Send = func(_ context.Context, m web.Message) <-chan web.Event {
		sent <- m
		out := make(chan web.Event, 1)
		out <- web.Event{Kind: web.Finished}
		close(out)
		return out
	}
	var mu sync.Mutex
	drawn, accepted, digest := false, false, "one"
	restored := make(chan int, 1)
	needs.Map = web.MapNeeds{
		Show: func(l web.MapLook) (web.Drawing, error) {
			mu.Lock()
			defer mu.Unlock()
			if !drawn {
				return web.Drawing{}, fmt.Errorf("show: %w", web.ErrNoMap)
			}
			d := web.Drawing{Revision: 1, Digest: digest, Accepted: accepted}
			if l.Inside == "shop" {
				d.Parts = []web.MapBox{{ID: "price", Name: "Price"}}
				return d, nil
			}
			d.Parts = []web.MapBox{{ID: "shop", Name: "Shop", Inner: 1}, {ID: "store", Name: "Store"}}
			d.Lines = []web.MapLine{{ID: "l1", From: "shop", To: "store", Label: "saves"}}
			d.Areas = []web.MapArea{{ID: "a", Name: "Back", Parts: []string{"store"}}}
			return d, nil
		},
		ShowAt: func(revision int, _ web.MapLook) (web.Drawing, error) {
			if revision != 7 {
				return web.Drawing{}, errors.New("This revision is not kept.")
			}
			return web.Drawing{Revision: 7, Digest: "seven", Parts: []web.MapBox{{ID: "old", Name: "Older part"}}}, nil
		},
		Restore: func(revision int) error { restored <- revision; return nil },
		Functions: func() (map[string][]web.PartFunction, error) {
			return map[string][]web.PartFunction{"store": {{ID: "save", Title: "Keeps an order", Status: "partial"}}}, nil
		},
		CreateWith: func(context.Context, string, web.MapBuilder) <-chan web.MapEvent {
			mu.Lock()
			drawn = true
			mu.Unlock()
			out := make(chan web.MapEvent, 1)
			out <- web.MapEvent{Kind: web.MapFinished}
			close(out)
			return out
		},
		Accept: func(revision int, d string) error {
			mu.Lock()
			defer mu.Unlock()
			if d != digest {
				return web.ErrMapChanged
			}
			accepted = true
			return nil
		},
		Index: func(context.Context) <-chan web.IndexLine {
			out := make(chan web.IndexLine, 1)
			out <- web.IndexLine{Text: "One file could not be read.", Failed: true}
			close(out)
			return out
		},
		Conform: func(context.Context, string) (web.MapReport, error) {
			return web.MapReport{Findings: []web.MapFinding{{Part: "price", Text: "Its file is gone.", File: "price.go"}}}, nil
		},
		Point: func(_ context.Context, s web.Selection, _ string) (web.Pointed, error) {
			if s.Digest != digest {
				return web.Pointed{}, web.ErrMapChanged
			}
			return web.Pointed{Text: s.Kind + " " + strings.Join(s.Parts, "+")}, nil
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.map.state", "none")
	p.says(p.do("map", "create", nil), "done")
	p.shows("places.map.state", "map")
	m := p.json("GET", "/api/architecture", nil)
	if at(m, "layouts.sub:shop.nodes.0.id") != "price" || at(m, "connections.l1.carries") != "saves" || at(m, "groups.architecture.0.name") != "Back" ||
		at(m, "proposal.revision") != 1.0 || len(at(m, "layouts.architecture.edges.0.points").([]any)) < 2 {
		t.Fatalf("the map is %v", m)
	}
	if at(p.json("GET", "/api/places/map?what=revision&number=7", nil), "map.parts.old.name") != "Older part" {
		t.Error("an earlier revision cannot be opened")
	}
	p.says(p.json("GET", "/api/places/map?what=revision&number=8", nil), "refused", "not kept")
	p.says(p.do("map", "restore", fields{"revision": 7}), "done")
	if got := <-restored; got != 7 {
		t.Errorf("went back to %d", got)
	}
	pressMap(t, m)
	if old := p.do("map", "accept", fields{"revision": 1, "digest": "old"}); old["state"] != "changed" {
		t.Fatalf("an old map was taken: %v", old)
	}
	p.says(p.do("map", "accept", fields{"revision": 1, "digest": "one"}), "done")
	p.says(p.do("map", "conform", nil), "done")
	if m = p.json("GET", "/api/architecture", nil); m["accepted"] != true || at(m, "findings.price.0.title") != "Its file is gone." {
		t.Fatalf("the map is %v", m)
	}
	b := mountMap(t, m, p.json("GET", "/api/board", nil))
	b.says(`slot.textContent`, "Revision 1 is accepted", "Compared with the code: 1 difference.")
	p.says(p.do("map", "index", nil), "done")
	b = mountMap(t, m, p.shows("places.map.index.failed", true))
	b.says(`slot.textContent`, "One file could not be read.", "Read the code again")
	b.calm()
	p.says(p.do("map", "point", fields{"kind": "area", "parts": []string{"shop", "store"}, "revision": 1, "digest": "one", "name": "2 parts"}), "done")
	p.shows("conversation.facts.about", "2 parts")
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	p.act(p.now(), "say", map[string]any{"action": "say", "text": "Change these"})
	if got := <-sent; got.About != "area shop+store" || got.Text != "Change these" {
		t.Fatalf("sent %+v", got)
	}
	p.shows("conversation.facts.about", nil)
}

// now is the page as it is, with buttons that still work.
func (p *page) now() (f frame) {
	p.t.Helper()
	code, text := p.raw("GET", "/api/board", "")
	if err := json.Unmarshal([]byte(text), &f); code != 200 || err != nil {
		p.t.Fatalf("the page is not there: %d %v", code, err)
	}
	return f
}

func TestMemory(t *testing.T) {
	needs := newOutside().needs()
	var mu sync.Mutex
	waiting := []web.Candidate{{Memory: web.Memory{ID: "m1", Title: "Uses Go"}, Choices: []web.MemoryChoice{{ID: "keep", Label: "Keep"}}}}
	needs.Memory = web.MemoryNeeds{
		Waiting: func() ([]web.Candidate, error) {
			mu.Lock()
			defer mu.Unlock()
			return waiting, errors.New("One could not be read.")
		},
		ChooseSeen: func(string, string, time.Time, string, time.Time) error {
			mu.Lock()
			defer mu.Unlock()
			waiting = nil
			return nil
		},
		Search: func(text string) ([]web.Memory, error) { return []web.Memory{{ID: "m2", Title: "Found " + text}}, nil },
	}
	_, p := openWith(t, needs)
	board := p.shows("places.memory.waiting.0.title", "Uses Go")
	if at(board, "places.memory.trouble") != "One could not be read." {
		t.Error("the trouble is not told")
	}
	p.says(p.do("memory", "choose", fields{"id": "m1", "choice": "keep"}), "done")
	p.shows("places.memory.waiting.0", nil)
	if found := p.json("GET", "/api/places/memory?find=go", nil); at(found, "entries.0.title") != "Found go" {
		t.Fatalf("found %v", found)
	}
}

func TestInstall(t *testing.T) {
	needs := newOutside().needs()
	asked := make(chan bool, 1)
	asked <- true
	needs.Install = web.InstallNeeds{
		Version:       func() string { return "1.1.0" },
		FirstUse:      func(context.Context) []web.Check { return []web.Check{{Name: "Git", Sentence: "Git is missing."}} },
		LookForUpdate: func(context.Context) web.Update { return web.Update{Newer: true, Version: "1.2.0"} },
		InstallUpdate: func(_ context.Context, version string) <-chan web.UpdateLine {
			out := make(chan web.UpdateLine, 1)
			out <- web.UpdateLine{Line: version + " is here.", Done: true}
			close(out)
			return out
		},
		Crashed: func(context.Context) (*web.CrashQuestion, *web.Outcome) {
			select {
			case <-asked:
				return &web.CrashQuestion{ID: "c", Sentence: "Send it?"}, nil
			default:
				return nil, nil
			}
		},
		AnswerCrash: func(context.Context, string, string) web.Outcome { return web.Outcome{Sentence: "Not sent."} },
	}
	_, p := openWith(t, needs)
	p.shows("places.install.checks.0.sentence", "Git is missing.")
	p.says(p.do("install", "install", nil), "refused", "Look for")
	p.says(p.do("install", "look", nil), "done")
	p.shows("places.install.update.version", "1.2.0")
	p.says(p.do("install", "install", nil), "done")
	p.shows("places.install.line.line", "1.2.0 is here.")
	p.shows("places.install.question.sentence", "Send it?")
	p.says(p.do("install", "crash", fields{"id": "c", "choice": "never"}), "done")
	board := p.shows("places.install.question", nil)
	if at(board, "places.install.outcome.sentence") != "Not sent." {
		t.Errorf("the outcome is %v", at(board, "places.install.outcome"))
	}
}

func TestNewConversationKeepsChosenModel(t *testing.T) {
	n := newOutside().needs()
	n.Conversation.Start = func() (string, string, string) { return "claude", "opus", "" }
	n.Conversation.Engines = func(context.Context) ([]web.Engine, error) {
		return []web.Engine{{ID: "claude", Models: []web.Model{{ID: "opus", Name: "Opus 5.6"}, {ID: "haiku", Name: "Haiku 5.5"}}}}, nil
	}
	n.Conversation.Send = func(_ context.Context, m web.Message) <-chan web.Event {
		out := make(chan web.Event, 2)
		out <- web.Event{Kind: web.TextPiece, Conversation: "kept-1", Text: "The first tree is planned."}
		out <- web.Event{Kind: web.Finished, Conversation: "kept-1", Facts: web.Facts{Engine: m.Engine, Model: m.Model}}
		close(out)
		return out
	}
	_, p := openWith(t, n)
	p.shows("conversation.facts.model.current", "opus")
	p.says(p.press(fields{"action": "model", "provider": "claude", "value": "haiku"}), "done")
	p.act(p.until("chosen", func(f frame) bool { return f.Conversation.Facts.Model.Current == "haiku" }), "say", fields{"action": "say", "text": "Make a small shop."})
	p.until("end", func(f frame) bool { return len(f.Thread.Turns) == 1 && f.Thread.Turns[0].State == "complete" })
	p.says(p.json("POST", "/api/conversation", fields{"action": "new"}), "done")
	if got := at(p.json("GET", "/api/board", nil), "conversation.facts.model.current"); got != "haiku" {
		t.Fatalf("new conversation uses %v", got)
	}
}
