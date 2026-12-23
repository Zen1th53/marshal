package acptest_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
)

const patience = 10 * time.Second

// talk is a conversation of Marshal's own core with the stand-in.
type talk struct {
	*acp.Session
	t      *testing.T
	agent  *acptest.Runner
	seen   []chattransport.Observation
	launch chattransport.Session
}

func open(t *testing.T, face string, options acp.Options, names ...string) *talk {
	t.Helper()
	r := &acptest.Runner{Face: face}
	for _, name := range names {
		s, err := acptest.Named(name)
		if err != nil {
			t.Fatal(err)
		}
		r.Scenarios = append(r.Scenarios, s)
	}
	options.Name, options.Command = face, []string{"entry.js"}
	c := &talk{t: t, agent: r, Session: acp.New(options, chattransport.DriverOptions{Runner: r}),
		launch: chattransport.Session{Binary: "/bin/node", Dir: t.TempDir(), Env: []string{"HOME=/home/x", "SECRET=1"}}}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func (c *talk) start() error {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(c.t.Context(), patience)
	defer cancel()
	return c.Start(ctx, c.launch)
}

func (c *talk) mustStart() *talk {
	c.t.Helper()
	if err := c.start(); err != nil {
		c.t.Fatal(err)
	}
	return c
}

func (c *talk) send(id, text string) {
	c.t.Helper()
	if err := c.Send(c.t.Context(), chattransport.Turn{ID: id, Text: text}, chattransport.Delivery{}); err != nil {
		c.t.Fatal(err)
	}
}

// until reads the stream up to the first observation that fits.
func (c *talk) until(what string, fits func(chattransport.Observation) bool) chattransport.Observation {
	c.t.Helper()
	limit := time.After(patience)
	for {
		select {
		case o, ok := <-c.Events():
			if !ok {
				c.t.Fatalf("the stream ended before %s", what)
			}
			c.seen = append(c.seen, o)
			if fits(o) {
				return o
			}
		case <-limit:
			c.t.Fatalf("no %s", what)
		}
	}
}

func kind(k chattransport.EventKind) func(chattransport.Observation) bool {
	return func(o chattransport.Observation) bool { return o.Event != nil && o.Event.Kind == k }
}

func asked(o chattransport.Observation) bool { return o.Ask != nil }

func (c *talk) result() chattransport.Observation {
	c.t.Helper()
	return c.until("the end of the turn", kind(chattransport.EventResult))
}

func (c *talk) said() string {
	var texts []string
	for _, o := range c.seen {
		if o.Event != nil && o.Event.Kind == chattransport.EventText {
			texts = append(texts, o.Event.Text)
		}
	}
	return strings.Join(texts, "|")
}

// journal are the entries of one kind.
func (c *talk) journal(kind string) string {
	var out []string
	for _, e := range c.agent.Journal() {
		if e.Kind == kind {
			out = append(out, string(e.Data))
		}
	}
	return strings.Join(out, "\n")
}

func contains(t *testing.T, where, got string, wanted ...string) {
	t.Helper()
	for _, want := range wanted {
		if !strings.Contains(got, want) {
			t.Errorf("%s has no %q: %s", where, want, got)
		}
	}
}

func eachFace(t *testing.T, test func(t *testing.T, face string)) {
	for _, face := range []string{acptest.Claude, acptest.Codex} {
		t.Run(face, func(t *testing.T) { t.Parallel(); test(t, face) })
	}
}

// Every scenario that comes along can be read, and says what it is for.
func TestScenariosAreReadable(t *testing.T) {
	names := acptest.Names()
	if len(names) < 40 {
		t.Fatalf("only %d scenarios", len(names))
	}
	for _, name := range names {
		if s, err := acptest.Named(name); err != nil || s.About == "" {
			t.Errorf("%s: about %q, %v", name, s.About, err)
		}
	}
}

func TestReadRefusesSlips(t *testing.T) {
	for text, want := range map[string]string{
		`{"turn": []}`:           "unknown field",
		`{"without": ["steer"]}`: "is not one of",
		`{"child": "wild"}`:      "is not one of",
		`{"turns": [{"steps": [{"say": "a", "stop": "b"}]}]}`:                           "exactly one action and has 2",
		`{"turns": [{"steps": [{}]}]}`:                                                  "exactly one action and has 0",
		`{"turns": [{"steps": [{"helper": {"title": "h", "steps": [{"tool": {}}]}}]}]}`: "a tool needs a name",
		`{"pace": 3}`: "written as text",
		`{} {}`:       "more text",
	} {
		if _, err := acptest.Read([]byte(text)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, wanted %q", text, err, want)
		}
	}
	if _, err := acptest.Named("nothing"); err == nil || !strings.Contains(err.Error(), "walk") {
		t.Errorf("a wrong name does not list the right ones: %v", err)
	}
}

// Marshal's core opens a session with both faces and shows a whole turn.
func TestWalk(t *testing.T) {
	eachFace(t, func(t *testing.T, face string) {
		c := open(t, face, acp.Options{}, "walk").mustStart()
		if caps := c.Capabilities(); !caps.Resume || !caps.Pictures || !caps.EmbeddedFiles {
			t.Errorf("capabilities: %+v", caps)
		}
		c.send("1", "look")
		end := c.result()
		if end.Event.IsError || end.Usage == nil || *end.Usage.OutputTokens != 48 || *end.Usage.InputTokens != 120 {
			t.Errorf("end: %+v usage %+v", end.Event, end.Usage)
		}
		contains(t, "the answer", c.said(), "The project is a small demo.")
		var facts chattransport.Facts
		tools := 0
		for _, o := range c.seen {
			if o.Facts != nil {
				facts = *o.Facts
			}
			if kind(chattransport.EventToolUse)(o) {
				tools++
			}
		}
		if tools != 2 || facts.Title != "A look at the project" || len(facts.Steps) != 2 || *facts.Context.Used != 3368 {
			t.Errorf("%d tools, facts %+v", tools, facts)
		}
		if facts.Model.Current == "" || len(facts.Model.List) < 3 || facts.Level.Current == "" || facts.Mode.Current == "" || len(facts.Commands) != 2 {
			t.Errorf("settings: %+v", facts)
		}
		if _, version, _ := acptest.Package(face); facts.CLIVersion != version {
			t.Errorf("version %q", facts.CLIVersion)
		}
		if text := c.journal("start"); strings.Contains(text, "SECRET") {
			t.Errorf("the journal has a variable that is not on its list: %s", text)
		}
	})
}

// A tool runs only after a yes, and the journal can tell.
func TestPermission(t *testing.T) {
	eachFace(t, func(t *testing.T, face string) {
		c := open(t, face, acp.Options{}, "permission").mustStart()
		for i, allow := range []bool{true, false} {
			c.send(string(rune('1'+i)), "go")
			ask := c.until("the request", asked).Ask
			if err := c.Decide(t.Context(), *ask, chattransport.Decision{Allow: allow}); err != nil {
				t.Fatal(err)
			}
			c.result()
		}
		ran := strings.Split(c.journal("tool"), "\n")
		if len(ran) != 2 || !strings.Contains(ran[0], `"ran":true`) || !strings.Contains(ran[1], `"ran":false`) {
			t.Errorf("journal: %q", ran)
		}
		contains(t, "the answer", c.said(), "Done with the command.")
		// In Codex a no ends the turn; Claude Code goes on.
		if after := strings.Contains(c.said(), "Done with the file."); after != (face == acptest.Claude) {
			t.Errorf("went on after a no: %v", after)
		}
	})
}

func TestQuestion(t *testing.T) {
	eachFace(t, func(t *testing.T, face string) {
		own := map[string]string{acptest.Claude: "_custom", acptest.Codex: "_note"}[face]
		c := open(t, face, acp.Options{Questions: true, OwnAnswer: own}, "question").mustStart()
		c.send("1", "ask me")
		o := c.until("the question", asked)
		if len(o.Questions) != 1 || !o.Questions[0].FreeText {
			t.Fatalf("questions: %+v", o.Questions)
		}
		// The Codex adapter sends the question as the title of its field.
		contains(t, "the question", o.Questions[0].Text+o.Questions[0].Header+o.Ask.Summary, "Which database?")
		if err := c.Answer(t.Context(), *o.Ask, []chattransport.Answer{{Question: o.Questions[0].ID, Values: []string{"Postgres"}}}); err != nil {
			t.Fatal(err)
		}
		c.result()
		contains(t, "the answer", c.said(), `"Postgres"`, "accept")
	})
}

// An addition joins the running turn, and a stop ends it.
func TestSteerAndStop(t *testing.T) {
	steering := &acp.Steering{Method: "_session/steering",
		Offered: func(meta json.RawMessage) bool { return strings.Contains(string(meta), `"steering"`) },
		Taken: func(reply json.RawMessage) error {
			if !strings.Contains(string(reply), "injected") {
				return errors.New(string(reply))
			}
			return nil
		}}
	eachFace(t, func(t *testing.T, face string) {
		c := open(t, face, acp.Options{Steer: steering}, "long-turn", "long-turn").mustStart()
		c.send("1", "work")
		c.until("a text", kind(chattransport.EventTextDelta))
		if err := c.Send(t.Context(), chattransport.Turn{ID: "2", Text: "be quick"}, chattransport.Delivery{Steer: "1"}); err != nil {
			t.Fatal(err)
		}
		c.result()
		contains(t, "the answer", c.said(), "You added: be quick")

		stopped := open(t, face, acp.Options{}, "long-turn").mustStart()
		stopped.send("1", "work")
		stopped.until("a text", kind(chattransport.EventTextDelta))
		if err := stopped.Interrupt(t.Context(), "1"); err != nil {
			t.Fatal(err)
		}
		if end := stopped.result(); end.Event.Text != "interrupted" {
			t.Errorf("end: %+v", end.Event)
		}

		late := open(t, face, acp.Options{Steer: steering}, "steer-too-late").mustStart()
		late.send("1", "work")
		late.until("a text", kind(chattransport.EventTextDelta))
		err := late.Send(t.Context(), chattransport.Turn{ID: "2", Text: "too late"}, chattransport.Delivery{Steer: "1"})
		if err == nil || !strings.Contains(err.Error(), "startedNewTurn") {
			t.Errorf("a late addition without the opt-in: %v", err)
		}
	})
}

// Another process continues the saved session; a copy is a session of its own.
func TestResumeLoadFork(t *testing.T) {
	eachFace(t, func(t *testing.T, face string) {
		for _, name := range []string{"plain", "only-load"} {
			c := open(t, face, acp.Options{Copies: true}, name).mustStart()
			first := c.until("the session", kind(chattransport.EventSession)).Event.SessionID
			c.send("1", "remember")
			c.result()
			if err := c.Resume(t.Context(), chattransport.SessionRef{ID: first}); err != nil {
				t.Fatal(name, err)
			}
			if again := c.until("the session", kind(chattransport.EventSession)).Event.SessionID; again != first {
				t.Errorf("%s: continued %q as %q", name, first, again)
			}
			copied, err := c.Fork(t.Context(), chattransport.SessionRef{ID: first})
			if err != nil || copied.ID == first {
				t.Errorf("%s: copy %+v, %v", name, copied, err)
			}
			if err := c.Resume(t.Context(), chattransport.SessionRef{ID: "never-there"}); err == nil || !strings.Contains(err.Error(), "-32002") {
				t.Errorf("%s: an unknown session: %v", name, err)
			}
			if n := len(c.agent.Params(map[string]string{"plain": "session/resume", "only-load": "session/load"}[name])); n != 2 {
				t.Errorf("%s: %d requests", name, n)
			}
		}
	})
}

// The settings reach the agent, and an agent that keeps its own mode is found.
func TestSettings(t *testing.T) {
	for face, want := range map[string][3]string{acptest.Claude: {"sonnet", "high", "default"}, acptest.Codex: {"gpt-5.5", "high", "workspace-write"}} {
		choices := []chattransport.Choice{{Option: chattransport.OptionModel, Value: want[0]}, {Option: chattransport.OptionLevel, Value: want[1]}, {Option: chattransport.OptionMode, Value: want[2]}}
		c := open(t, face, acp.Options{Choices: choices}, "settings").mustStart()
		c.send("1", "which")
		c.result()
		contains(t, face, c.said(), "model="+want[0]+" level="+want[1]+" mode="+want[2])
		if err := open(t, face, acp.Options{Choices: choices}, "mode-stuck").start(); !errors.Is(err, chattransport.ErrNotOffered) {
			t.Errorf("%s: a mode that does not hold: %v", face, err)
		}
	}
	// What Marshal passes outside the options.
	c := open(t, acptest.Codex, acp.Options{}, "settings")
	c.launch.Env = append(c.launch.Env, "INITIAL_AGENT_MODE=read-only", "CODEX_HOME=/homes/codex-2")
	c.mustStart().send("1", "which")
	c.result()
	contains(t, "codex", c.said(), "mode=read-only home=codex-2")
	c = open(t, acptest.Claude, acp.Options{Repeat: true, Meta: map[string]any{"claudeCode": map[string]any{"options": map[string]any{"model": "opus", "permissionMode": "plan"}}}}, "settings").mustStart()
	c.send("1", "which")
	c.result()
	contains(t, "claude", c.said(), "model=opus level=default mode=plan")
	c = open(t, acptest.Claude, acp.Options{}, "model-not-named").mustStart()
	c.send("1", "which")
	c.result()
	contains(t, "claude", c.said(), "model=fable")
}

// Another Codex home has its own account and its own sessions.
func TestSecondHome(t *testing.T) {
	c := open(t, acptest.Codex, acp.Options{}, "second-home").mustStart()
	id := c.until("the session", kind(chattransport.EventSession)).Event.SessionID
	raw, err := json.Marshal(c.agent.Journal())
	if err != nil || !strings.Contains(string(raw), `"env"`) {
		t.Fatal(string(raw), err)
	}
	other := &acptest.Runner{Face: acptest.Codex, Scenarios: c.agent.Scenarios}
	said := exchange(t, other, []string{"HOME=/home/x", "CODEX_HOME=/homes/codex-2"},
		`{"id":1,"method":"initialize","params":{}}`, `{"id":2,"method":"quota/status","params":{}}`,
		`{"id":3,"method":"session/resume","params":{"sessionId":"`+id+`","cwd":"/"}}`)
	contains(t, "the other home", said, "second@example.com", "ChatGPT Pro", `"usedPercent":3`, "Session not found")
}

// The two adapters announce the system prompt in different forms.
func TestGreeting(t *testing.T) {
	for face, form := range map[string]string{acptest.Claude: `"systemPrompt":{"mode":{"override":{}}}`, acptest.Codex: `"systemPrompt":{}`} {
		s, err := acptest.Named("plain")
		if err != nil {
			t.Fatal(err)
		}
		r := &acptest.Runner{Face: face, Scenarios: []acptest.Scenario{s}}
		contains(t, face, exchange(t, r, nil, `{"id":1,"method":"initialize","params":{}}`), form, `"quota":{}`)
	}
}

// exchange writes lines to one process and returns all it wrote.
func exchange(t *testing.T, r *acptest.Runner, env []string, lines ...string) string {
	t.Helper()
	p, err := r.Start(t.Context(), "node", "/", nil, env)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	done := make(chan struct{})
	go func() {
		defer close(done)
		d := json.NewDecoder(p.Stdout())
		for {
			var m json.RawMessage
			if d.Decode(&m) != nil {
				return
			}
			out.Write(m)
			out.WriteString("\n")
		}
	}()
	for _, line := range lines {
		if _, err := p.Stdin().Write([]byte(line + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	_ = p.Stdin().Close()
	select {
	case <-done:
	case <-time.After(patience):
		_ = p.Kill()
		t.Fatal("the stand-in did not end")
	}
	return out.String()
}

// Claude Code cannot run a tool that is not in its list, whether a new session is
// opened or an old one goes on. The other adapter has no such list.
func TestToolList(t *testing.T) {
	const call = `{"steps":[{"tool":{"name":"Bash","ask":true}},{"tool":{"name":"Read"}},{"tool":{"name":"note","server":"marshal"}}]}`
	s, err := acptest.Read([]byte(`{"turns":[` + call + `,` + call + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		face    string
		options map[string]any
		want    []string
	}{
		"a list":        {acptest.Claude, map[string]any{"tools": []string{"Read", "Grep"}}, []string{"Bash:false", "Read:true", "note:true"}},
		"an empty list": {acptest.Claude, map[string]any{"tools": []string{}}, []string{"Bash:false", "Read:false", "note:true"}},
		"taken away":    {acptest.Claude, map[string]any{"disallowedTools": []string{"Bash", "mcp__marshal__note"}}, []string{"Bash:false", "Read:true", "note:false"}},
		"no list":       {acptest.Claude, nil, []string{"Bash:true", "Read:true", "note:true"}},
		"Codex":         {acptest.Codex, map[string]any{"tools": []string{}}, []string{"Bash:true", "Read:true", "note:true"}},
	} {
		t.Run(name, func(t *testing.T) {
			talk := open(t, c.face, acp.Options{Repeat: true, Meta: map[string]any{"claudeCode": map[string]any{"options": c.options}}})
			talk.agent.Scenarios = []acptest.Scenario{s}
			talk.mustStart()
			first := talk.until("the session", kind(chattransport.EventSession)).Event.SessionID
			var want []string
			for _, turn := range []string{"1", "2"} {
				if turn == "2" { // the list counts for a session that goes on, too
					if err := talk.Resume(t.Context(), chattransport.SessionRef{ID: first}); err != nil {
						t.Fatal(err)
					}
				}
				talk.send(turn, "go")
				if c.want[0] == "Bash:true" {
					ask := talk.until("the request", asked).Ask
					if err := talk.Decide(t.Context(), *ask, chattransport.Decision{Allow: true}); err != nil {
						t.Fatal(err)
					}
				}
				talk.result()
				want = append(want, c.want...)
			}
			var ran []string
			for _, e := range talk.agent.Journal() {
				var tool struct {
					Name string
					Ran  bool
				}
				if e.Kind == "tool" && json.Unmarshal(e.Data, &tool) == nil {
					ran = append(ran, fmt.Sprintf("%s:%t", tool.Name, tool.Ran))
				}
			}
			if !slices.Equal(ran, want) {
				t.Errorf("ran %q, want %q", ran, want)
			}
		})
	}
}

// Limits and accounts have the form of each adapter.
func TestLimitsAndAccount(t *testing.T) {
	for face, want := range map[string][]string{
		acptest.Claude: {`"poolId":"plan"`, `"meterId":"five_hour"`, `"label":"Claude Max"`, `"state":"authenticated"`, `"plan":"max"`},
		acptest.Codex:  {`"poolId":"codex"`, `"meterId":"primary"`, `"label":"ChatGPT Plus"`, `"state":"authenticated"`, `"plan":"plus"`},
	} {
		said := exchange(t, &acptest.Runner{Face: face}, nil, `{"id":1,"method":"initialize","params":{}}`, `{"id":2,"method":"quota/status","params":{}}`)
		contains(t, face, said, append(want, "_auth/status_update", `"auth/status_update"`, `"resetsAt"`)...)

		for name, timed := range map[string]bool{"limit-reached": true, "limit-of-the-week": true, "limit-without-time": false} {
			c := open(t, face, acp.Options{}, name).mustStart()
			c.send("1", "go")
			if end := c.result(); !end.Event.IsError || !strings.Contains(end.Event.Text, "-32003") {
				t.Errorf("%s %s: %+v", face, name, end.Event)
			}
			s, _ := acptest.Named(name)
			raw := exchange(t, &acptest.Runner{Face: face, Scenarios: []acptest.Scenario{s}}, nil, `{"id":2,"method":"quota/status","params":{}}`)
			contains(t, name, raw, `"usedPercent":42`) // before the turn
			if refusal := refusalOf(t, face, s); strings.Contains(refusal, "resetsAt") != timed {
				t.Errorf("%s %s: %s", face, name, refusal)
			}
		}
	}
}

// refusalOf plays the first turn and returns the error that ended it.
func refusalOf(t *testing.T, face string, s acptest.Scenario) string {
	t.Helper()
	r := &acptest.Runner{Face: face, Scenarios: []acptest.Scenario{s}}
	p, err := r.Start(t.Context(), "node", "/", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Kill()
	go func() {
		_, _ = p.Stdin().Write([]byte(`{"id":1,"method":"session/new","params":{"cwd":"/"}}` + "\n" +
			`{"id":2,"method":"session/prompt","params":{"sessionId":"` + face + `-session-1","prompt":[{"type":"text","text":"go"}]}}` + "\n"))
	}()
	d := json.NewDecoder(p.Stdout())
	for {
		var m struct {
			ID    int             `json:"id"`
			Error json.RawMessage `json:"error"`
		}
		if err := d.Decode(&m); err != nil {
			t.Fatal(err)
		}
		if m.ID == 2 {
			return string(m.Error)
		}
	}
}

func TestSignIn(t *testing.T) {
	eachFace(t, func(t *testing.T, face string) {
		if err := open(t, face, acp.Options{}, "signed-out").start(); !errors.Is(err, acp.ErrSignIn) {
			t.Errorf("signed out: %v", err)
		}
		c := open(t, face, acp.Options{}, "signed-in-after")
		if err := c.start(); !errors.Is(err, acp.ErrSignIn) {
			t.Errorf("the first try: %v", err)
		}
		if err := c.start(); err != nil {
			t.Errorf("the second try: %v", err)
		}
		c = open(t, face, acp.Options{}, "sign-in-lost").mustStart()
		c.send("1", "a")
		c.result()
		c.send("2", "b")
		if end := c.result(); !strings.Contains(end.Event.Text, acp.ErrSignIn.Error()) {
			t.Errorf("lost: %+v", end.Event)
		}
	})
}

// A version that cannot be used is seen before the first message.
func TestBadStarts(t *testing.T) {
	eachFace(t, func(t *testing.T, face string) {
		for name, want := range map[string]string{
			"dies-at-start": "Cannot find module", "dies-at-opening": "could not start", "no-session": "-32603", "other-protocol": "version 2",
		} {
			if err := open(t, face, acp.Options{}, name).start(); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v", name, err)
			}
		}
		silent := open(t, face, acp.Options{}, "silent-start")
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		if err := silent.Start(ctx, silent.launch); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("silent: %v", err)
		}
		open(t, face, acp.Options{}, "noise").mustStart()
		began := time.Now()
		if open(t, face, acp.Options{}, "slow-start").mustStart(); time.Since(began) < 3*time.Second {
			t.Errorf("slow-start took %s", time.Since(began))
		}
		// The next start gets the next version.
		c := open(t, face, acp.Options{}, "dies-at-start", "plain")
		if c.start() == nil {
			t.Error("the bad version started")
		}
		c.mustStart()
	})
}

// A crash in a turn ends the process, wherever it comes.
func TestCrashInTurn(t *testing.T) {
	eachFace(t, func(t *testing.T, face string) {
		for _, name := range []string{"crash-before-text", "crash-in-text", "crash-before-end", "crash-while-asking", "good-then-crash"} {
			c := open(t, face, acp.Options{}, name).mustStart()
			last := "1"
			c.send(last, "go")
			if name == "good-then-crash" {
				c.result()
				last = "2"
				c.send(last, "go on")
			}
			end := c.until("the end of the process", kind(chattransport.EventExit))
			if string(end.Turn) != last || !end.Event.IsError || !strings.Contains(end.Event.Text, "exit status 1") {
				t.Errorf("%s: %+v", name, end.Event)
			}
		}
	})
}

// What a changed version sends must not be taken for a request that was seen.
func TestOtherShapes(t *testing.T) {
	eachFace(t, func(t *testing.T, face string) {
		c := open(t, face, acp.Options{}, "good-then-other-shapes").mustStart()
		for _, id := range []string{"1", "2", "3"} {
			c.send(id, "go")
			c.result()
		}
		if slices.ContainsFunc(c.seen, asked) {
			t.Error("an unreadable request was shown")
		}
		contains(t, "the journal", c.journal("answer"), "unreadable permission request")
	})
}

// A sub-agent's steps are marked as each adapter marks them.
func TestHelper(t *testing.T) {
	for face, marked := range map[string]bool{acptest.Claude: true, acptest.Codex: false} {
		c := open(t, face, acp.Options{}, "helper").mustStart()
		c.send("1", "go")
		ask := c.until("the request", asked).Ask
		if err := c.Decide(t.Context(), *ask, chattransport.Decision{Allow: true}); err != nil {
			t.Fatal(err)
		}
		c.result()
		contains(t, face, c.said(), "The helper came back.")
		if shown := strings.Contains(c.said(), "The helper is done."); shown != marked {
			t.Errorf("%s: the helper's own text was shown: %v", face, shown)
		}
	}
}
