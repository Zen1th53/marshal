package acp

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/usage"
)

func hooked(t *testing.T, a *scriptedAgent, o Options) *Session {
	t.Helper()
	o.Name = "synthetic"
	s := New(o, chattransport.DriverOptions{Runner: a})
	t.Cleanup(func() { s.Close() })
	return s
}

func opened(t *testing.T, a *scriptedAgent, o Options) *Session {
	t.Helper()
	s := hooked(t, a, o)
	if err := s.Start(timeout(t, patience), launch()); err != nil {
		t.Fatal(err)
	}
	return s
}

// canInstruct is an agent that takes instructions and can go on with a session.
func canInstruct() object {
	return object{"loadSession": true, "sessionCapabilities": object{"resume": object{}, "fork": object{}, "systemPrompt": object{}}}
}

const synthPrompt = `{"mode":"append","content":[{"type":"text","text":"Plan first."}]}`

func setup(t *testing.T, a *scriptedAgent, method string) (prompt, meta string) {
	t.Helper()
	var in struct {
		Prompt json.RawMessage `json:"systemPrompt"`
		Meta   json.RawMessage `json:"_meta"`
	}
	if err := json.Unmarshal([]byte(a.params(t, method)), &in); err != nil {
		t.Fatal(err)
	}
	return string(in.Prompt), string(in.Meta)
}

func TestInstructionsGoOnlyWhereTheyAreWanted(t *testing.T) {
	for _, repeat := range []bool{false, true} {
		for _, c := range []struct {
			caps   object
			method string
		}{{canInstruct(), "session/resume"}, {object{"loadSession": true, "sessionCapabilities": object{"systemPrompt": object{}}}, "session/load"}} {
			a := newAgent(c.caps)
			s := opened(t, a, Options{SystemPrompt: "Plan first.", Meta: object{"own": object{"deny": []string{"x"}}}, Repeat: repeat, Copies: true})
			prompt, meta := setup(t, a, "session/new")
			sameJSON(t, prompt, synthPrompt)
			sameJSON(t, meta, `{"own":{"deny":["x"]}}`)
			methods := []string{c.method}
			if c.method == "session/resume" {
				if _, err := s.Fork(timeout(t, patience), chattransport.SessionRef{ID: "new-session"}); err != nil {
					t.Fatal(err)
				}
				methods = append(methods, "session/fork")
			}
			if err := s.Resume(timeout(t, patience), chattransport.SessionRef{ID: "new-session"}); err != nil {
				t.Fatal(err)
			}
			for _, method := range methods {
				prompt, meta := setup(t, a, method)
				if !repeat {
					if prompt+meta != "" {
						t.Fatalf("%s got %s %s", method, prompt, meta)
					}
					continue
				}
				sameJSON(t, prompt, synthPrompt)
				sameJSON(t, meta, `{"own":{"deny":["x"]}}`)
			}
		}
	}
}

// An agent that would drop the instructions silently gets no conversation.
func TestAgentWithoutInstructionsIsRefused(t *testing.T) {
	a := newAgent(canBoth)
	s := hooked(t, a, Options{SystemPrompt: "Plan first."})
	refused(t, s.Start(timeout(t, patience), launch()), chattransport.ErrUnqualified)
	if got := a.methods(); !slices.Equal(got, []string{"initialize"}) {
		t.Fatalf("Marshal sent %q", got)
	}
}

func TestSteeringAsksForTheMessageBack(t *testing.T) {
	a := newAgent(canNone)
	a.meta = object{"steering": object{"supported": true}}
	a.steers = []object{{"outcome": "injected"}, {"outcome": "promptRequired", "reason": "noRunningTurn"}, {"outcome": "startedNewTurn"}, {"outcome": "failed"}}
	s := opened(t, a, Options{Steer: SessionSteering("Synthetic")})
	send(t, s, "t1")
	steer := func() error {
		return s.Send(timeout(t, patience), chattransport.Turn{ID: "t2", Text: "also"}, chattransport.Delivery{Steer: "t1"})
	}
	if err := steer(); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, a.params(t, "_session/steering"), `{"sessionId":"new-session","prompt":[{"type":"text","text":"also"}],"_meta":{"steering":{"idleBehavior":"promptRequired"}}}`)
	refused(t, steer(), chattransport.ErrNotRunning)
	// The agent has the message, so it must not count as never sent.
	if err := steer(); !errors.Is(err, ErrStartedTurn) || errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("a new turn: %v", err)
	}
	if err := steer(); err == nil || errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("a failure: %v", err)
	}
}

type synthMeta struct {
	Own struct{ Tool, Parent string } `json:"own"`
}

func synthTool(meta json.RawMessage) string {
	var in synthMeta
	_ = json.Unmarshal(meta, &in)
	return in.Own.Tool
}

func synthParent(meta json.RawMessage) string {
	var in synthMeta
	_ = json.Unmarshal(meta, &in)
	return in.Own.Parent
}

func TestToolNameFromMeta(t *testing.T) {
	a := newAgent(canNone)
	s := opened(t, a, Options{ToolName: synthTool})
	expect(t, s, " session")
	send(t, s, "t1")
	p := a.current()
	p.update(object{"sessionUpdate": "tool_call", "toolCallId": "c1", "title": "Run", "kind": "execute", "_meta": object{"own": object{"tool": "Bash"}}})
	if o := next(t, s); o.Event == nil || o.Event.ToolName != "Bash" {
		t.Fatalf("%+v", o.Event)
	}
	// A request can leave out what the call has already said.
	p.ask(object{"toolCallId": "c1", "rawInput": object{"command": "make"}}, onceOptions)
	if o := next(t, s); o.Ask == nil || o.Ask.ToolName != "Bash" {
		t.Fatalf("%+v", o.Ask)
	}
	// And one can be the first to name it.
	p.ask(object{"toolCallId": "c2", "kind": "other", "_meta": object{"own": object{"tool": "mcp__marshal1__plan"}}}, onceOptions)
	next(t, s)
	if o := next(t, s); o.Ask == nil || o.Ask.ToolName != "mcp__marshal1__plan" {
		t.Fatalf("%+v", o.Ask)
	}
}

// until reads on to the first observation that fits.
func until(t *testing.T, s *Session, fits func(chattransport.Observation) bool) chattransport.Observation {
	t.Helper()
	for {
		if o := next(t, s); fits(o) {
			return o
		}
	}
}

func TestHelperKnownByItsCall(t *testing.T) {
	a := newAgent(canNone)
	s := opened(t, a, Options{Helpers: &Helpers{Parent: synthParent}, ToolName: synthTool})
	send(t, s, "t1")
	p := a.current()
	mark := func(parent string) object { return object{"own": object{"parent": parent, "tool": "Read"}} }
	helperIs := func(state chattransport.HelperState, name string) {
		t.Helper()
		o := until(t, s, func(o chattransport.Observation) bool {
			return o.Facts != nil && len(o.Facts.Helpers) == 1 && o.Facts.Helpers[0].State == state
		})
		if h := o.Facts.Helpers[0]; h.Call != "task" || h.Name != name {
			t.Fatalf("%+v", h)
		}
	}
	p.update(object{"sessionUpdate": "tool_call", "toolCallId": "task", "title": "Look around"})
	p.update(object{"sessionUpdate": "tool_call", "toolCallId": "r1", "title": "Read a file", "_meta": mark("task")})
	helperIs(chattransport.HelperRunning, "Look around")
	step := func(o chattransport.Observation) bool { return o.Call == "r1" }
	if o := until(t, s, step); o.Parent != "task" || o.Event.ToolName != "Read" {
		t.Fatalf("the step of a helper: %+v", o)
	}
	p.ask(object{"toolCallId": "r1", "_meta": mark("task")}, onceOptions)
	if o := until(t, s, func(o chattransport.Observation) bool { return o.Ask != nil }); o.Parent != "task" {
		t.Fatalf("the request of a helper: %+v", o)
	}
	text := a.chunk("found it")
	text["_meta"] = object{"own": object{"parent": "task"}}
	p.update(text)
	p.update(object{"sessionUpdate": "tool_call_update", "toolCallId": "task", "status": "completed"})
	if o := until(t, s, func(o chattransport.Observation) bool {
		return o.Event != nil && o.Event.Kind == chattransport.EventText
	}); o.Parent != "task" {
		t.Fatalf("the words of a helper: %+v", o)
	}
	helperIs(chattransport.HelperDone, "Look around")
}

func TestHelperEndsWithAnInterruptedTurn(t *testing.T) {
	a := newAgent(canNone)
	s := opened(t, a, Options{Helpers: &Helpers{Parent: synthParent}})
	send(t, s, "t1")
	p := a.current()
	p.update(object{"sessionUpdate": "tool_call", "toolCallId": "r1", "title": "Read", "_meta": object{"own": object{"parent": "task"}}})
	p.finish(object{"stopReason": "cancelled"})
	until(t, s, func(o chattransport.Observation) bool {
		return o.Facts != nil && len(o.Facts.Helpers) == 1 && o.Facts.Helpers[0].State == chattransport.HelperFailed
	})
}

// withQuota is an agent that reports limits and leaves the first question open.
func withQuota() *scriptedAgent {
	a := newAgent(object{"quota": object{}, "sessionCapabilities": object{"resume": object{}}})
	a.silent["quota/status"] = true
	return a
}

func quotaOf(t *testing.T, s *Session) usage.Quota {
	t.Helper()
	q, err := s.Limits(timeout(t, patience))
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestLimitsOfBothShapes(t *testing.T) {
	reset := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	at := reset.Format(time.RFC3339)
	for _, c := range []struct {
		name, provider, main string
		pools                []object
		want                 []string
	}{
		{"named windows", "claude", "plan", []object{
			{"poolId": "plan", "label": "Plan usage", "state": "available", "meters": []object{
				{"meterId": "five_hour", "label": "5-hour limit", "usedPercent": 41.5, "window": "PT5H", "resetsAt": at, "status": "ok"},
				{"meterId": "seven_day", "label": "Weekly limit", "usedPercent": 98, "window": "P7D", "resetsAt": at, "status": "exceeded"}}},
			{"poolId": "seven_day_opus", "label": "Opus weekly", "meters": []object{{"meterId": "seven_day", "usedPercent": 10, "window": "P7D", "resetsAt": at}}},
			{"poolId": "extra_usage", "label": "Extra usage", "meters": []object{{"meterId": "monthly_cap", "unit": "USD", "used": 3, "limit": 10}}},
		}, []string{"5h  58.5", "wk  0", "wk seven_day_opus 90"}},
		{"places", "codex", "codex", []object{
			{"poolId": "codex", "label": "Codex", "meters": []object{
				{"meterId": "primary", "label": "5h limit", "usedPercent": 100, "window": "PT5H", "resetsAt": at, "status": "exceeded"},
				{"meterId": "secondary", "usedPercent": 7, "window": "PT10080M", "resetsAt": at},
				{"meterId": "third", "usedPercent": 7}, {"meterId": 4}}},
			{"poolId": "credits", "label": "Credits", "meters": []object{{"meterId": "balance", "unit": "credits", "remaining": 0, "status": "exceeded"}}},
		}, []string{"5h  0", "wk  93"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := withQuota()
			told := make(chan usage.Quota, 8)
			s := opened(t, a, Options{Provider: c.provider, Limits: &Limits{Main: c.main, From: "its adapter", Changed: func(q usage.Quota) { told <- q }}})
			if !s.Capabilities().Limits {
				t.Fatal("the agent offers its limits")
			}
			if q := quotaOf(t, s); q.Known || q.Provider != c.provider || q.Reason == "" {
				t.Fatalf("before the first report: %+v", q)
			}
			a.current().write(object{"method": "quota/status_update", "params": object{"pools": c.pools}})
			q := <-told
			var got []string
			for _, w := range q.Windows {
				got = append(got, fmt.Sprintf("%s %s %v", w.Label, w.LimitID, w.LeftPercent))
				if !w.ResetsAt.Equal(reset) || w.Duration == 0 || w.From != "its adapter" {
					t.Errorf("%+v", w)
				}
			}
			if !q.Known || !slices.Equal(got, c.want) {
				t.Fatalf("%q", got)
			}
			if held := quotaOf(t, s); len(held.Windows) != len(c.want) {
				t.Fatalf("%+v", held)
			}
			// The main limit is found for any model.
			if windows, matched := q.ModelWindows("some-model"); !matched || len(windows) != 2 {
				t.Fatalf("%v %+v", matched, windows)
			}
			// A report is the whole: another account has nothing of this one.
			a.current().write(object{"method": "quota/status_update", "params": object{"pools": []object{}}})
			if q := <-told; q.Known || len(q.Windows) > 0 {
				t.Fatalf("%+v", q)
			}
		})
	}
}

// Marshal asks once by itself, and nobody waits for the reply.
func TestLimitsAreAskedForWithoutWaiting(t *testing.T) {
	a := withQuota()
	told := make(chan usage.Quota, 1)
	s := opened(t, a, Options{Limits: &Limits{Main: "p", Changed: func(q usage.Quota) { told <- q }}})
	eventually(t, "nobody asked for the limits", func() bool { return slices.Contains(a.methods(), "quota/status") })
	quotaOf(t, s)
	quotaOf(t, s)
	a.mu.Lock()
	asked := slices.DeleteFunc(slices.Clone(a.wire), func(m message) bool { return m.Method != "quota/status" })
	a.mu.Unlock()
	if len(asked) != 1 || string(asked[0].Params) != "{}" {
		t.Fatalf("%+v", asked)
	}
	reset := time.Now().Add(time.Hour).Format(time.RFC3339)
	a.current().write(object{"id": asked[0].ID, "result": object{"pools": []object{{"poolId": "p", "meters": []object{{"meterId": "m", "usedPercent": 1, "resetsAt": reset}}}}}})
	if q := <-told; !q.Known || q.Windows[0].Label != "m" {
		t.Fatalf("%+v", q)
	}
}

func TestLimitsNeedTheAgentAndTheProvider(t *testing.T) {
	a := withQuota()
	s := opened(t, a, Options{}) // the provider's file does not read them
	_, err := s.Limits(timeout(t, patience))
	refused(t, err, chattransport.ErrUnsupported)
	b := newAgent(canNone)
	s = opened(t, b, Options{Limits: &Limits{}})
	_, err = s.Limits(timeout(t, patience))
	refused(t, err, chattransport.ErrUnsupported)
	if slices.Contains(a.methods(), "quota/status") || slices.Contains(b.methods(), "quota/status") {
		t.Fatal("an agent was asked for limits that nobody reads")
	}
}

func TestRefusalByLimit(t *testing.T) {
	reset := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	run := func(data string) (chattransport.Observation, usage.Quota, *scriptedAgent, *Session) {
		a := withQuota()
		a.options = synthOptions("m1", "low", "ask")
		a.refuse["session/prompt"] = &rpcError{Code: codeQuota, Message: "Quota exceeded", Data: json.RawMessage(data)}
		s := opened(t, a, Options{Provider: "synthetic", Limits: &Limits{Main: "plan"}})
		send(t, s, "t1")
		o := until(t, s, func(o chattransport.Observation) bool {
			return o.Event != nil && o.Event.Kind == chattransport.EventResult
		})
		return o, quotaOf(t, s), a, s
	}
	o, q, a, s := run(`{"poolId":"plan","meterId":"five_hour","resetsAt":"` + reset.Format(time.RFC3339) + `"}`)
	// The host tells a limit from another failure by these words.
	if !o.Event.IsError || !strings.HasPrefix(o.Event.Text, "usage limit reached: Quota exceeded") {
		t.Fatalf("%+v", o.Event)
	}
	if len(q.Windows) != 1 || !q.Known || q.Windows[0].LeftPercent != 0 || q.Windows[0].LimitID != "" || !q.Windows[0].ResetsAt.Equal(reset) {
		t.Fatalf("%+v", q)
	}
	// An older report does not take the proof away. An answer does.
	a.mu.Lock()
	delete(a.refuse, "session/prompt")
	a.mu.Unlock()
	send(t, s, "t2")
	a.Finish()
	until(t, s, func(o chattransport.Observation) bool {
		return o.Turn == "t2" && o.Event != nil && o.Event.Kind == chattransport.EventResult
	})
	if q := quotaOf(t, s); q.Known {
		t.Fatalf("%+v", q)
	}
	// The limit of one model counts for the model that was refused.
	_, q, _, _ = run(`{"poolId":"weekly_m1","meterId":"w","resetsAt":"` + reset.Format(time.RFC3339) + `"}`)
	if windows, _ := q.ModelWindows("m1"); len(windows) != 1 || windows[0].LimitID != "weekly_m1" {
		t.Fatalf("%+v", q)
	}
	if windows, _ := q.ModelWindows("m2"); len(windows) != 0 {
		t.Fatalf("%+v", windows)
	}
	// Without a reset nothing is made up.
	for _, data := range []string{`{"poolId":"plan"}`, `null`, `"text"`} {
		if o, q, _, _ := run(data); q.Known || !strings.HasPrefix(o.Event.Text, "usage limit reached") {
			t.Fatalf("%s: %+v %+v", data, q, o.Event)
		}
	}
}

func TestAccountOfTheAgent(t *testing.T) {
	a := newAgent(canNone)
	s := opened(t, a, Options{Provider: "claude", ReadsAccount: true})
	expect(t, s, " session")
	p := a.current()
	told := func(method string, params object) chattransport.Facts {
		t.Helper()
		p.write(object{"method": method, "params": params})
		o := until(t, s, func(o chattransport.Observation) bool { return o.Facts != nil })
		return *o.Facts
	}
	f := told("_auth/status_update", object{"authStatus": object{"kind": "account", "label": "Claude Max", "account": object{"email": "someone@example.com", "plan": "claude_max"}}})
	if f.SignIn != chattransport.SignedIn || f.Plan != "Max" || f.Account != usage.MaskEmail("someone@example.com") || strings.Contains(f.Account, "someone@") {
		t.Fatalf("%+v", f)
	}
	// The end of a turn says nothing about the account, so it stays known.
	send(t, s, "t1")
	a.Finish()
	until(t, s, func(o chattransport.Observation) bool {
		return o.Event != nil && o.Event.Kind == chattransport.EventResult
	})
	s.mu.Lock()
	now := s.cur.known.facts
	s.mu.Unlock()
	if now.SignIn != chattransport.SignedIn || now.Plan != "Max" {
		t.Fatalf("after a turn: %+v", now)
	}
	if f = told("auth/status_update", object{"state": "unauthenticated"}); f.SignIn != chattransport.SignedOut || f.Account != "" || f.Plan != "" {
		t.Fatalf("%+v", f)
	}
	if f = told("auth/status_update", object{"state": "authenticated", "accounts": []object{{"label": "Key of a@b.example", "active": true}}}); f.SignIn != chattransport.SignedIn || f.Account != "" {
		t.Fatalf("%+v", f)
	}
	if f = told("auth/status_update", object{"state": "not_required"}); f.SignIn != chattransport.SignInUnknown {
		t.Fatalf("%+v", f)
	}
	// The protocol's own words come before the older ones.
	told("auth/status_update", object{"state": "authenticated", "accounts": []object{{"label": "Local key", "active": true}}})
	if f = told("_auth/status_update", object{"authStatus": object{"kind": "none", "label": "Not logged in"}}); f.SignIn != chattransport.SignedIn {
		t.Fatalf("%+v", f)
	}
}
