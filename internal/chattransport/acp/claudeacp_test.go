package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
	"github.com/Zen1th53/marshal/internal/usage"
)

// claudeTalk is a conversation with the stand-in for Claude Code's adapter.
type claudeTalk struct {
	*claudeSession
	t       *testing.T
	agent   *acptest.Runner
	seen    []chattransport.Observation
	mu      sync.Mutex
	limits  []string // what went to the cache of Claude's limits
	session chattransport.Session
}

func scenario(t *testing.T, name string) acptest.Scenario {
	t.Helper()
	s, err := acptest.Named(name)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func claudeWith(t *testing.T, o ClaudeOptions, agent *acptest.Runner) *claudeTalk {
	t.Helper()
	if o.Model == "" {
		o.Model = "opus"
	}
	c := &claudeTalk{t: t, agent: agent, session: chattransport.Session{Binary: "/bin/node", Args: []string{"index.js"}, Dir: t.TempDir()}}
	var err error
	c.claudeSession, err = newClaude(o, chattransport.DriverOptions{Runner: agent}, func(line []byte) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.limits = append(c.limits, string(line))
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func claude(t *testing.T, o ClaudeOptions, name string) *claudeTalk {
	t.Helper()
	return claudeWith(t, o, &acptest.Runner{Face: acptest.Claude, Scenarios: []acptest.Scenario{scenario(t, name)}})
}

func (c *claudeTalk) start() *claudeTalk {
	c.t.Helper()
	if err := c.Start(timeout(c.t, patience), c.session); err != nil {
		c.t.Fatal(err)
	}
	return c
}

func (c *claudeTalk) say(id string) {
	c.t.Helper()
	if err := c.Send(timeout(c.t, patience), chattransport.Turn{ID: id, Text: "go"}, chattransport.Delivery{}); err != nil {
		c.t.Fatal(err)
	}
}

func (c *claudeTalk) until(what string, fits func(chattransport.Observation) bool) chattransport.Observation {
	c.t.Helper()
	limit := time.After(patience)
	for {
		select {
		case o, ok := <-c.Events():
			if !ok {
				c.t.Fatalf("the stream ended before %s", what)
			}
			if c.seen = append(c.seen, o); fits(o) {
				return o
			}
		case <-limit:
			c.t.Fatalf("no %s", what)
		}
	}
}

func (c *claudeTalk) ended() *chattransport.Event {
	c.t.Helper()
	return c.until("the end of the turn", func(o chattransport.Observation) bool {
		return o.Event != nil && o.Event.Kind == chattransport.EventResult
	}).Event
}

func (c *claudeTalk) asks() chattransport.Observation {
	c.t.Helper()
	return c.until("a request", func(o chattransport.Observation) bool { return o.Ask != nil })
}

func (c *claudeTalk) decide(ask *chattransport.PermissionAsk, yes bool) {
	c.t.Helper()
	if err := c.Decide(timeout(c.t, patience), *ask, chattransport.Decision{Allow: yes}); err != nil {
		c.t.Fatal(err)
	}
}

// wrote is what the stand-in wrote down about itself.
func (c *claudeTalk) wrote(kind string) string {
	var out []string
	for _, e := range c.agent.Journal() {
		if e.Kind == kind {
			out = append(out, string(e.Data))
		}
	}
	return strings.Join(out, "\n")
}

func has(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%q is not in %s", part, text)
		}
	}
}

// What Marshal decides reaches every session that is opened, however it is
// opened, since the adapter keeps none of it.
func TestClaudeGetsTheSameSettingsInEverySession(t *testing.T) {
	const settings = `{"claudeCode":{"options":{"model":"opus","effort":"high","strictMcpConfig":true,"allowDangerouslySkipPermissions":false,
		"settings":{"permissions":{"deny":["Bash(sudo:*)"]}},"tools":["Read"],"disallowedTools":["Bash"]}}}`
	for name, again := range map[string]string{"plain": "session/resume", "only-load": "session/load"} {
		c := claude(t, ClaudeOptions{OnlyMCPServers: true, Level: "high", Instructions: "Plan first.", Folders: []string{"/more"}, Deny: []string{"Bash(sudo:*)"},
			Tools: []string{"Read"}, Without: []string{"Bash"}, MCPServers: []MCPServer{{Name: "marshal", Command: "/bin/marshal"}}}, name).start()
		c.say("1")
		c.ended()
		ref := chattransport.SessionRef{ID: "claude-session-1"}
		methods := []string{"session/new", again}
		if name == "plain" {
			if _, err := c.Fork(timeout(t, patience), ref); err != nil {
				t.Fatal(err)
			}
			methods = append(methods, "session/fork")
		}
		if err := c.Resume(timeout(t, patience), ref); err != nil {
			t.Fatal(err)
		}
		for _, method := range methods {
			sent := c.agent.Params(method)
			if len(sent) != 1 {
				t.Fatalf("%s: %d requests", method, len(sent))
			}
			var in struct {
				Meta    json.RawMessage `json:"_meta"`
				Folders []string        `json:"additionalDirectories"`
				Servers []struct {
					Name string `json:"name"`
				} `json:"mcpServers"`
			}
			if err := json.Unmarshal(sent[0], &in); err != nil {
				t.Fatal(err)
			}
			sameJSON(t, string(in.Meta), settings)
			has(t, string(sent[0]), `"Plan first."`)
			if !slices.Equal(in.Folders, []string{"/more"}) || len(in.Servers) != 1 || in.Servers[0].Name != "marshal" {
				t.Errorf("%s: folders %q, servers %v", method, in.Folders, in.Servers)
			}
		}
	}
}

// Nobody gets Fable without having named it.
func TestClaudeModelIsTheNamedOne(t *testing.T) {
	if d, err := NewClaude(ClaudeOptions{}, chattransport.DriverOptions{}); err == nil || d != nil {
		t.Fatalf("a conversation without a model: %v, %v", d, err)
	}
	for _, model := range []string{"opus", "fable"} {
		c := claude(t, ClaudeOptions{Model: model}, "model-not-named").start()
		c.say("1")
		c.ended()
		has(t, c.wrote("turn"), `"model":"`+model+`"`)
	}

	// A saved session is in the model that it was left in.
	first := claude(t, ClaudeOptions{Model: "fable"}, "settings").start()
	first.say("1")
	first.ended()
	c := claudeWith(t, ClaudeOptions{Model: "claude-opus-5-5"}, first.agent)
	c.session.SessionID = "claude-session-1"
	c.start().say("2")
	c.ended()
	if turns := strings.Split(c.wrote("turn"), "\n"); len(turns) != 2 || !strings.Contains(turns[1], `"model":"opus"`) {
		t.Errorf("continued: %q", turns)
	}

	// When it cannot be changed, no message goes there.
	first = claude(t, ClaudeOptions{Model: "fable"}, "settings").start()
	first.say("1")
	first.ended()
	c = claudeWith(t, ClaudeOptions{Model: "my-gateway-model"}, first.agent)
	c.session.SessionID = "claude-session-1"
	err := c.Start(timeout(t, patience), c.session)
	refused(t, err, chattransport.ErrNotOffered)
	has(t, err.Error(), `"fable"`, `"my-gateway-model"`)
}

func TestClaudeModelFits(t *testing.T) {
	list := []chattransport.ModelOption{{ID: "default", Name: "Default (recommended)"}, {ID: "best", Name: "Fable 5"}, {ID: "opus", Name: "Opus"}}
	for _, c := range []struct {
		named, now string
		fits       bool
	}{
		{"opus", "opus", true}, {"claude-opus-5-5", "opus", true}, {"opus", "claude-opus-5-5[1m]", true}, {"fable", "best", true},
		{"opus", "default", true}, // the row does not say more
		{"opus", "fable", false}, {"opus", "best", false}, {"opus", "sonnet", false}, {"my-gateway-model", "fable", false},
		{"my-gateway-model", "sonnet", true}, {"opus", "", false},
	} {
		if err := claudeModelFits(c.named, chattransport.ModelFacts{Current: c.now, List: list}); (err == nil) != c.fits {
			t.Errorf("named %q, reported %q: %v", c.named, c.now, err)
		}
	}
}

// Claude Code would start in a mode where a model decides. Every process is in
// the one that asks before it gets a message, or it gets none.
func TestClaudeAsksTheOwner(t *testing.T) {
	c := claude(t, ClaudeOptions{}, "mode-other-after-resume").start()
	c.say("1")
	c.ended()
	if err := c.Resume(timeout(t, patience), chattransport.SessionRef{ID: "claude-session-1"}); err != nil {
		t.Fatal(err)
	}
	c.say("2")
	c.ended()
	turns := strings.Split(c.wrote("turn"), "\n")
	if len(turns) != 2 {
		t.Fatal(turns)
	}
	for _, turn := range turns {
		has(t, turn, `"mode":"default"`)
	}
	stuck := claude(t, ClaudeOptions{}, "mode-stuck")
	refused(t, stuck.Start(timeout(t, patience), stuck.session), chattransport.ErrNotOffered)

	// The mode that grants everything is neither shown nor taken.
	if _, err := NewClaude(ClaudeOptions{Model: "opus", Mode: claudeAsksNobody}, chattransport.DriverOptions{}); err == nil {
		t.Error("a conversation in which nobody is asked")
	}
	refused(t, c.Configure(timeout(t, patience), chattransport.Choice{Option: chattransport.OptionMode, Value: claudeAsksNobody}), chattransport.ErrNotOffered)
	modes := 0
	for _, o := range c.seen {
		if o.Facts != nil {
			for _, m := range o.Facts.Mode.List {
				if modes++; m.ID == claudeAsksNobody {
					t.Fatal("the mode is offered")
				}
			}
		}
	}
	if modes == 0 {
		t.Error("no mode is offered")
	}

	plan := claude(t, ClaudeOptions{Mode: "plan"}, "plain").start()
	plan.say("1")
	plan.ended()
	has(t, plan.wrote("turn"), `"mode":"plan"`)
}

// A request waits for the owner. No is no, and Yes is for this one time.
func TestClaudePermission(t *testing.T) {
	c := claude(t, ClaudeOptions{}, "permission").start()
	c.say("1")
	first := c.asks().Ask
	if first.ToolName != "Bash" || !strings.Contains(string(first.Input), "make check") {
		t.Errorf("the request: %+v", first)
	}
	select { // nobody answers for the owner
	case o := <-c.Events():
		t.Errorf("something came without an answer: %+v", o)
	case <-time.After(300 * time.Millisecond):
	}
	if ran := c.wrote("tool"); ran != "" {
		t.Errorf("ran before the answer: %s", ran)
	}
	c.decide(first, true)
	c.ended()
	sameJSON(t, c.wrote("tool"), `{"name":"Bash","server":"","answer":"allow-once","ran":true}`)

	c.say("2")
	c.decide(c.asks().Ask, false)
	c.ended()
	_, second, _ := strings.Cut(c.wrote("tool"), "\n")
	sameJSON(t, second, `{"name":"Write","server":"","answer":"reject","ran":false}`)
	if !c.Capabilities().NoWithoutWords {
		t.Error("the owner's words with a No would be lost")
	}
}

// Only the whole name says that a tool is Marshal's own.
func TestClaudeNamesTheServerOfATool(t *testing.T) {
	c := claude(t, ClaudeOptions{}, "own-tool").start()
	c.say("1")
	ask := c.asks().Ask
	if ask.ToolName != ClaudeToolName("marshal", "project_status") {
		t.Errorf("the tool is %q", ask.ToolName)
	}
	c.decide(ask, true)
	c.ended()
}

// The steps of a helper are known as its own, and its request is asked too.
func TestClaudeHelper(t *testing.T) {
	c := claude(t, ClaudeOptions{}, "helper").start()
	c.say("1")
	c.decide(c.asks().Ask, false)
	c.ended()
	helpers := 0
	for _, o := range c.seen {
		if o.Parent != "" {
			helpers++
		}
	}
	if helpers == 0 {
		t.Error("no step is marked as one of the helper")
	}
	has(t, c.wrote("tool"), `{"answer":"reject","name":"Bash","ran":false,"server":""}`)
}

func TestClaudeQuestion(t *testing.T) {
	c := claude(t, ClaudeOptions{}, "question").start()
	c.say("1")
	one := c.asks()
	if len(one.Questions) != 1 || one.Questions[0].Text != "Which database?" || one.Questions[0].Header != "Database" || len(one.Questions[0].Options) != 2 || !one.Questions[0].FreeText {
		t.Fatalf("the question: %+v", one.Questions)
	}
	answer := func(o chattransport.Observation, values ...string) {
		t.Helper()
		if err := c.Answer(timeout(t, patience), *o.Ask, []chattransport.Answer{{Question: o.Questions[0].ID, Values: values}}); err != nil {
			t.Fatal(err)
		}
		c.ended()
	}
	answer(one, "My own database")
	has(t, c.wrote("answer"), `"question_0_custom":"My own database"`)
	c.say("2")
	two := c.asks()
	if !two.Questions[0].Multiple {
		t.Errorf("the second question: %+v", two.Questions)
	}
	answer(two, "Tests", "Lint")
	has(t, c.wrote("answer"), `"question_0":["Tests","Lint"]`)
}

// Stop ends the turn, takes back its request, and a deaf agent is not reported
// as stopped.
func TestClaudeStops(t *testing.T) {
	c := claude(t, ClaudeOptions{}, "long-turn").start()
	c.say("1")
	c.until("the first words", func(o chattransport.Observation) bool {
		return o.Event != nil && o.Event.Kind == chattransport.EventTextDelta
	})
	if err := c.Interrupt(timeout(t, patience), "1"); err != nil {
		t.Fatal(err)
	}
	c.ended()
	if len(c.agent.Params("session/cancel")) == 0 {
		t.Error("the agent was not told")
	}

	c = claude(t, ClaudeOptions{}, "permission").start()
	c.say("1")
	ask := c.asks().Ask
	if err := c.Interrupt(timeout(t, patience), "1"); err != nil {
		t.Fatal(err)
	}
	c.ended()
	if err := c.Decide(timeout(t, patience), *ask, chattransport.Decision{Allow: true}); !errors.Is(err, chattransport.ErrNotPending) {
		t.Errorf("a Yes after Stop: %v", err)
	}
	if ran := c.wrote("tool"); strings.Contains(ran, `"ran":true`) {
		t.Errorf("ran after Stop: %s", ran)
	}

	c = claude(t, ClaudeOptions{}, "deaf-to-stop").start()
	c.say("1")
	c.until("the first words", func(o chattransport.Observation) bool {
		return o.Event != nil && o.Event.Kind == chattransport.EventTextDelta
	})
	short, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_ = c.Interrupt(short, "1")
	for {
		select {
		case o := <-c.Events():
			if o.Event != nil && o.Event.Kind == chattransport.EventResult && !o.Event.IsError {
				t.Fatal("the turn is shown as ended while the agent goes on")
			}
			continue
		case <-time.After(300 * time.Millisecond):
		}
		break
	}
}

// Words that are added during a turn reach that turn, or are given back.
func TestClaudeTakesAnAddition(t *testing.T) {
	add := func(c *claudeTalk) error {
		c.say("1")
		c.until("the first words", func(o chattransport.Observation) bool {
			return o.Event != nil && o.Event.Kind == chattransport.EventTextDelta
		})
		return c.Send(timeout(t, patience), chattransport.Turn{ID: "2", Text: "and the tests"}, chattransport.Delivery{Steer: "1"})
	}
	c := claude(t, ClaudeOptions{}, "long-turn").start()
	if err := add(c); err != nil {
		t.Fatal(err)
	}
	c.until("the addition", func(o chattransport.Observation) bool {
		return o.Event != nil && strings.Contains(o.Event.Text, "You added: and the tests")
	})
	c.ended()
	refused(t, add(claude(t, ClaudeOptions{}, "steer-too-late").start()), chattransport.ErrNotRunning)
}

// The limits come with the turn, and Marshal's record of Claude's limits gets
// them in the form it has from Claude Code itself.
func TestClaudeLimits(t *testing.T) {
	c := claude(t, ClaudeOptions{}, "quota-rises").start()
	c.say("1")
	c.ended()
	q, err := c.Limits(timeout(t, patience))
	if err != nil {
		t.Fatal(err)
	}
	left := map[string]float64{}
	for _, w := range q.Windows {
		left[w.Label] = w.LeftPercent
	}
	if left[claudeFiveHours] != 19 || left[claudeWeek] != 88 {
		t.Errorf("left: %v", left)
	}
	var line string
	eventually(t, "the limits are not recorded", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		if len(c.limits) > 0 {
			line = c.limits[len(c.limits)-1]
		}
		return strings.Contains(line, `"utilization":0.81`)
	})
	has(t, line, `"type":"rate_limit_event"`, `"five_hour"`, `"seven_day"`, `"status":"allowed"`, `"utilization":0.12`)
}

func TestClaudeLimitEvent(t *testing.T) {
	soon := time.Now().Add(time.Hour)
	if line := claudeLimitEvent(usage.Quota{Windows: []usage.Window{
		{Label: claudeFiveHours, LeftPercent: 50, ResetsAt: time.Now().Add(-time.Minute)},
		{Label: claudeWeek, LimitID: "seven_day_opus", LeftPercent: 50, ResetsAt: soon},
		{Label: claudeWeek + "-with-extra", LeftPercent: 50, ResetsAt: soon},
	}}); line != nil {
		t.Errorf("recorded a limit that is over or belongs to one model: %s", line)
	}
	has(t, string(claudeLimitEvent(usage.Quota{Windows: []usage.Window{{Label: claudeWeek, LeftPercent: 0, ResetsAt: soon}}})), `"rejected"`, `"seven_day"`)
}

// Without a sign-in the owner is told how to get one, and Marshal starts none.
func TestClaudeSignedOut(t *testing.T) {
	c := claude(t, ClaudeOptions{}, "signed-out")
	err := c.Start(timeout(t, patience), c.session)
	if !errors.Is(err, ErrSignIn) {
		t.Fatalf("signed out: %v", err)
	}
	has(t, err.Error(), claudeSignIn)
	if n := len(c.agent.Params("authenticate")); n != 0 {
		t.Error("Marshal signs in by itself")
	}
}

// A crash is not a finished turn.
func TestClaudeCrash(t *testing.T) {
	for _, name := range []string{"crash-before-text", "crash-in-text", "crash-before-end", "crash-while-asking"} {
		c := claude(t, ClaudeOptions{}, name).start()
		c.say("1")
		end := c.until("the end of the process", func(o chattransport.Observation) bool {
			return o.Event != nil && o.Event.Kind == chattransport.EventExit
		})
		if end.Turn != "1" || !end.Event.IsError {
			t.Errorf("%s: %+v", name, end.Event)
		}
	}
}

// The adapter names the tool and the helper's call in its own field.
func TestClaudeReadsTheAdaptersMarks(t *testing.T) {
	mark := json.RawMessage(`{"claudeCode":{"toolName":"mcp__marshal__plan","parentToolUseId":"call-1"}}`)
	if tool, parent := claudeTool(mark), claudeParent(mark); tool != "mcp__marshal__plan" || parent != "call-1" {
		t.Errorf("tool %q, helper %q", tool, parent)
	}
	c, err := newClaude(ClaudeOptions{Model: "opus"}, chattransport.DriverOptions{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if name := c.options.ToolName; name == nil || name(mark) != "mcp__marshal__plan" {
		t.Error("the driver does not read the tool's name")
	}
}

// opensSignedOut is the adapter as it is without a sign-in: it opens a session
// and only reports that nobody is signed in.
type opensSignedOut struct{ *acptest.Runner }

type rewritten struct {
	chattransport.Process
	out io.Reader
}

func (r rewritten) Stdout() io.Reader { return r.out }

func (r opensSignedOut) Start(ctx context.Context, binary, dir string, args, env []string) (chattransport.Process, error) {
	p, err := r.Runner.Start(ctx, binary, dir, args, env)
	if err != nil {
		return nil, err
	}
	in, out := io.Pipe()
	go func() {
		lines := bufio.NewScanner(p.Stdout())
		for lines.Scan() {
			line := strings.Replace(lines.Text(), `"state":"authenticated"`, `"state":"unauthenticated"`, 1)
			_, _ = io.WriteString(out, line+"\n")
		}
		_ = out.Close()
	}()
	return rewritten{p, in}, nil
}

func TestClaudeThatOpensSignedOutIsRefused(t *testing.T) {
	agent := &acptest.Runner{Face: acptest.Claude, Scenarios: []acptest.Scenario{scenario(t, "plain")}}
	c, err := newClaude(ClaudeOptions{Model: "opus"}, chattransport.DriverOptions{Runner: opensSignedOut{agent}}, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	err = c.Start(timeout(t, patience), chattransport.Session{Binary: "/bin/node", Dir: t.TempDir()})
	refused(t, err, ErrSignIn)
	has(t, err.Error(), claudeSignIn)
	if len(agent.Params("session/new")) != 1 || len(agent.Params("authenticate")) != 0 {
		t.Error("the session was not opened, or Marshal signs in by itself")
	}
}
