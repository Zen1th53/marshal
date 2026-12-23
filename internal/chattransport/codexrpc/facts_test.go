package codexrpc_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/codexrpc"
)

const (
	askModels   = "model/list"
	askAccount  = "account/read"
	askModes    = "collaborationMode/list"
	askSkills   = "skills/list"
	askServers  = "mcpServerStatus/list"
	setSettings = "thread/settings/update"
)

func always(reply object) func(object) object { return func(object) object { return reply } }

// unheardOf is the answer of a version that has no such request.
func unheardOf(method string) func(object) object {
	return always(object{"error": object{"code": -32600, "message": "Invalid request: unknown variant `" + method + "`"}})
}

func modelEntry(id string, levels ...string) object {
	var efforts []object
	for _, l := range levels {
		efforts = append(efforts, object{"reasoningEffort": l, "description": "d"})
	}
	return object{"id": "catalog-" + id, "model": id, "displayName": "Model " + id, "hidden": false,
		"supportedReasoningEfforts": efforts, "defaultReasoningEffort": levels[0]}
}

// Report and the other methods make the synthetic Codex able to play the
// common rules about facts, usage and withdrawal.
func (c *syntheticCodex) Report(f chattransport.Facts) {
	p := c.current()
	var entries []object
	for _, m := range f.Model.List {
		entry := modelEntry(m.ID, f.Level.List...)
		entry["displayName"] = m.Name
		entries = append(entries, entry)
	}
	p.tells(askModels, always(object{"data": entries}))
	p.tells(askAccount, unheardOf(askAccount))
	p.tells(askModes, unheardOf(askModes))
	p.tells(setSettings, p.set)
	if f.Context.Used != nil {
		p.event("thread/tokenUsage/updated", object{"tokenUsage": object{
			"total": object{}, "last": object{"totalTokens": *f.Context.Used}, "modelContextWindow": f.Context.Size}})
	}
}

func (c *syntheticCodex) LateFacts(f chattransport.Facts) {
	p := c.current()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = func() { p.settle(f.Model.Current, f.Level.Current, "default") }
}

func (c *syntheticCodex) FinishUsing(outputTokens, _ int64) {
	p := c.current()
	p.uses(outputTokens)
	p.complete("completed", nil)
}

func (c *syntheticCodex) TakeBack() {
	p := c.current()
	p.mu.Lock()
	ids := slices.Collect(maps.Keys(p.asks))
	p.mu.Unlock()
	for _, id := range ids {
		p.event("serverRequest/resolved", object{"requestId": json.RawMessage(id)})
	}
}

// uses counts one more call of the model.
func (p *codexProcess) uses(output int64) {
	p.mu.Lock()
	p.output += output
	total := p.output
	p.mu.Unlock()
	p.event("thread/tokenUsage/updated", object{"tokenUsage": object{
		"total": object{"totalTokens": 1000 + total, "outputTokens": total},
		"last":  object{"totalTokens": 100 + output, "outputTokens": output}, "modelContextWindow": 1000}})
}

// settle reports the settings for the messages after this one.
func (p *codexProcess) settle(model, level, mode string) {
	p.event("thread/settings/updated", object{"threadSettings": object{
		"model": model, "effort": level, "collaborationMode": object{"mode": mode, "settings": object{"model": model}}}})
}

// set takes a change of the settings, and tells of it before it replies.
func (p *codexProcess) set(params object) object {
	p.mu.Lock()
	if p.settings == nil {
		p.settings = map[string]string{"model": "model-a", "effort": "low", "mode": "default"}
	}
	for _, key := range []string{"model", "effort"} {
		if v, ok := params[key].(string); ok {
			p.settings[key] = v
		}
	}
	if mode, ok := params["collaborationMode"].(object); ok {
		p.settings["mode"] = mode["mode"].(string)
	}
	now := maps.Clone(p.settings)
	p.mu.Unlock()
	p.settle(now["model"], now["effort"], now["mode"])
	return object{}
}

// facts returns the next report.
func facts(t *testing.T, d *codexrpc.Session) chattransport.Facts {
	t.Helper()
	for {
		if o := observe(t, d); o.Facts != nil {
			return *o.Facts
		}
	}
}

func factsUntil(t *testing.T, d *codexrpc.Session, what string, match func(chattransport.Facts) bool) chattransport.Facts {
	t.Helper()
	var f chattransport.Facts
	for end := time.Now().Add(patience); time.Now().Before(end); {
		if f = facts(t, d); match(f) {
			return f
		}
	}
	t.Fatalf("no facts with %s, the last were %+v", what, f)
	return f
}

// told gives a session whose Codex answered every question about itself.
func told(t *testing.T, c *syntheticCodex) (*codexrpc.Session, *codexProcess, chattransport.Facts) {
	t.Helper()
	c.opened["model"], c.opened["reasoningEffort"] = "model-a", "low"
	d := start(t, c)
	p := c.current()
	p.tells(askSkills, always(object{"data": []object{{"cwd": "/project", "errors": []any{}, "skills": []object{
		{"name": "tidy", "description": "long", "interface": object{"shortDescription": "Tidy up"}, "path": "/skills/tidy/SKILL.md", "scope": "user", "enabled": true},
		{"name": "off", "description": "d", "path": "/skills/off/SKILL.md", "scope": "user", "enabled": false},
		{"name": "compact", "description": "not Codex's own", "path": "/skills/compact/SKILL.md", "scope": "repo", "enabled": true},
		{"name": "two words", "description": "d", "path": "/skills/two/SKILL.md", "scope": "user", "enabled": true},
	}}}}))
	p.tells(askServers, always(object{"data": []object{
		{"name": "files", "runtimeStatus": "connected", "tools": object{}},
		{"name": "mail", "runtimeStatus": "authenticationRequired"},
		{"name": "slow", "runtimeStatus": nil}, {"name": "unused", "runtimeStatus": "disabled"},
	}}))
	p.tells(askAccount, always(object{"account": object{"type": "chatgpt", "email": "somebody@example.org", "planType": "pro"}, "requiresOpenaiAuth": true}))
	p.tells(askModes, always(object{"data": []object{
		{"name": "Plan", "mode": "plan", "model": nil, "reasoning_effort": "medium"}, {"name": "Default", "mode": "default"}, {"name": "nameless", "mode": nil}}}))
	p.tells(setSettings, p.set)
	p.tells(askModels, always(object{"data": []object{modelEntry("model-a", "low", "high"), modelEntry("model-b", "medium", "high"), modelEntry("model-c", "small")}}))
	f := factsUntil(t, d, "every list", func(f chattransport.Facts) bool {
		return f.Model.List != nil && f.Mode.List != nil && f.Servers != nil && f.Commands != nil
	})
	return d, p, f
}

func TestFactsAtTheOpening(t *testing.T) {
	c := newCodex()
	c.agent = "marshal/0.177.4 (Mac OS; arm64) term (marshal; 1.2.3)"
	c.opened["thread"] = object{"id": "new-thread", "name": "My\ntalk", "cliVersion": "0.1.0"}
	_, _, f := told(t, c)
	want := chattransport.Facts{
		CLIVersion: "0.177.4", Account: "som…@example.org", Plan: "Pro", SignIn: chattransport.SignedIn, Title: "My talk",
		Model: chattransport.ModelFacts{Current: "model-a", ChosenBy: chattransport.ChosenByDefault, List: []chattransport.ModelOption{
			{ID: "model-a", Name: "Model model-a"}, {ID: "model-b", Name: "Model model-b"}, {ID: "model-c", Name: "Model model-c"}}},
		Level: chattransport.LevelFacts{Current: "low", List: []string{"low", "high"}},
		Mode: chattransport.ModeFacts{List: []chattransport.ModeOption{
			{ID: "plan", Name: "Plan", Meaning: "Codex asks questions and works out a plan first"},
			{ID: "default", Name: "Default", Meaning: "Codex works on the message directly"}}},
		Servers: []chattransport.ToolServer{{Name: "files", State: chattransport.ServerConnected}, {Name: "mail", State: chattransport.ServerFailed}, {Name: "slow"}},
	}
	var names []string
	for _, command := range f.Commands {
		names = append(names, string(command.Kind)+" "+command.Name)
	}
	if !slices.Equal(names, []string{"command compact", "command review", "skill tidy"}) || f.Commands[2].Description != "Tidy up" {
		t.Errorf("commands %+v", f.Commands)
	}
	f.Commands = nil
	if !reflect.DeepEqual(f, want) {
		t.Errorf("got\n%+v\nwant\n%+v", f, want)
	}
	if got := c.sent("initialize"); !strings.Contains(got[0], `"experimentalApi":true`) {
		t.Errorf("greeting %s", got)
	}
	if got := c.sent(askAccount); got[0] != `{}` {
		t.Errorf("reading the account must not renew its token: %s", got)
	}
}

// A version that does not know a question loses that function and no other.
func TestFactsFailAlone(t *testing.T) {
	broken := map[string]func(object) object{
		"refused": unheardOf("x"), "unreadable": always(object{"data": 5, "account": 5}), "empty": always(object{}),
	}
	parts := map[string]func(chattransport.Facts) bool{ // whether the part is known
		askModels:  func(f chattransport.Facts) bool { return f.Model.List != nil || f.Level.List != nil },
		askAccount: func(f chattransport.Facts) bool { return f.SignIn != "" || f.Account != "" },
		askModes:   func(f chattransport.Facts) bool { return f.Mode.List != nil },
		askSkills:  func(f chattransport.Facts) bool { return len(f.Commands) > 2 },
		askServers: func(f chattransport.Facts) bool { return f.Servers != nil },
	}
	for how, answer := range broken {
		for method := range parts {
			t.Run(method+" "+how, func(t *testing.T) {
				c := newCodex()
				c.preset = map[string]func(object) object{method: answer}
				d := start(t, c)
				p := c.current()
				for other, good := range map[string]object{
					askModels:  {"data": []object{modelEntry("synthetic-model", "low")}},
					askAccount: {"account": nil, "requiresOpenaiAuth": true},
					askModes:   {"data": []object{{"name": "Plan", "mode": "plan"}}},
					askSkills:  {"data": []object{{"skills": []object{{"name": "tidy", "path": "/s", "enabled": true}}}}},
					askServers: {"data": []object{{"name": "files", "runtimeStatus": "connected"}}},
				} {
					if other != method {
						p.tells(other, always(good))
					}
				}
				f := factsUntil(t, d, "the other parts", func(f chattransport.Facts) bool {
					for other, known := range parts {
						if other != method && !known(f) {
							return false
						}
					}
					return len(f.Commands) >= 2
				})
				if parts[method](f) {
					t.Fatalf("a part without an answer is known: %+v", f)
				}
				send(t, d, "one")
				p.complete("completed", nil)
				for o := observe(t, d); o.Event.Kind != chattransport.EventResult; o = observe(t, d) {
				}
			})
		}
	}
}

func TestModelListPages(t *testing.T) {
	pages := func(params object) object {
		switch params["cursor"] {
		case nil:
			return object{"data": []object{modelEntry("model-a", "low")}, "nextCursor": "2"}
		case "2":
			hidden := modelEntry("secret", "low")
			hidden["hidden"] = true
			return object{"data": []object{hidden, modelEntry("model-b", "high")}, "nextCursor": "3"}
		}
		return object{"data": []object{modelEntry("model-c", "high")}, "nextCursor": nil}
	}
	for name, tc := range map[string]struct {
		answer func(object) object
		want   int
	}{
		"whole": {pages, 3},
		"a page fails": {func(params object) object {
			if params["cursor"] == "3" {
				return object{"error": object{"code": -32603, "message": "no"}}
			}
			return pages(params)
		}, 0},
		"a page repeats": {always(object{"data": []object{modelEntry("model-a", "low")}, "nextCursor": "1"}), 0},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCodex()
			c.preset = map[string]func(object) object{askModels: tc.answer, askAccount: unheardOf("x"), askModes: unheardOf("x")}
			f := facts(t, start(t, c))
			if len(f.Model.List) != tc.want || (f.Model.List == nil) != (tc.want == 0) || f.Model.Current != "synthetic-model" {
				t.Fatalf("models %+v", f.Model)
			}
			if f.Level.List != nil {
				t.Fatalf("levels of a model that is not listed: %v", f.Level.List)
			}
		})
	}
}

func choose(d *codexrpc.Session, t *testing.T, option chattransport.Option, value string) error {
	return d.Configure(testContext(t), chattransport.Choice{Option: option, Value: value})
}

// The model decides which levels there are, and a mode keeps both.
func TestConfigure(t *testing.T) {
	c := newCodex()
	d, _, _ := told(t, c)
	for _, step := range []struct {
		option chattransport.Option
		value  string
		sent   string
		now    string
	}{
		{chattransport.OptionModel, "model-b", `{"effort":"medium","model":"model-b","threadId":"new-thread"}`, "model-b medium default owner"},
		{chattransport.OptionLevel, "high", `{"effort":"high","threadId":"new-thread"}`, "model-b high default owner"},
		{chattransport.OptionModel, "model-a", `{"model":"model-a","threadId":"new-thread"}`, "model-a high default owner"},
		{chattransport.OptionModel, "model-a", `{"model":"model-a","threadId":"new-thread"}`, "model-a high default owner"}, // the same again
		{chattransport.OptionMode, "plan", `{"collaborationMode":{"mode":"plan","settings":{"developer_instructions":null,"model":"model-a","reasoning_effort":"high"}},"threadId":"new-thread"}`, "model-a high plan owner"},
	} {
		if err := choose(d, t, step.option, step.value); err != nil {
			t.Fatal(err)
		}
		if got := c.sent(setSettings); got[len(got)-1] != step.sent {
			t.Fatalf("sent %s\nwant %s", got[len(got)-1], step.sent)
		}
		f := facts(t, d) // there is exactly one report of each choice
		if got := fmt.Sprintf("%s %s %s %s", f.Model.Current, f.Level.Current, f.Mode.Current, f.Model.ChosenBy); got != step.now {
			t.Fatalf("%s %s: got %q, want %q", step.option, step.value, got, step.now)
		}
	}
	before := len(c.sent(setSettings))
	wantRefused(t, choose(d, t, chattransport.OptionLevel, "medium"), chattransport.ErrNotOffered) // only model-b has it
	if got := len(c.sent(setSettings)); got != before {
		t.Fatal("a refused choice reached Codex")
	}
}

func TestConfigureRefusedByCodex(t *testing.T) {
	c := newCodex()
	d, p, before := told(t, c)
	p.tells(setSettings, always(object{"error": object{"code": -32600, "message": "not allowed here"}}))
	err := choose(d, t, chattransport.OptionModel, "model-b")
	if !errors.Is(err, chattransport.ErrRefused) || !strings.Contains(err.Error(), "not allowed here") {
		t.Fatalf("got %v", err)
	}
	p.event("thread/name/updated", object{"threadName": "next"})
	if f := facts(t, d); f.Title != "next" || !reflect.DeepEqual(f.Model, before.Model) {
		t.Fatalf("a refused choice changed the facts: %+v", f)
	}
	send(t, d, "one")
	if got := c.sent("turn/start")[0]; strings.Contains(got, "model-b") {
		t.Fatalf("a refused choice went with the message: %s", got)
	}
}

// Without the request for it, a choice goes with the next message, once.
func TestConfigureWithTheNextMessage(t *testing.T) {
	c := newCodex()
	d, p, _ := told(t, c)
	p.tells(setSettings, unheardOf(setSettings))
	for _, choice := range []chattransport.Choice{{Option: chattransport.OptionModel, Value: "model-b"}, {Option: chattransport.OptionMode, Value: "plan"}} {
		if err := d.Configure(testContext(t), choice); err != nil {
			t.Fatal(err)
		}
	}
	if f := factsUntil(t, d, "the mode", func(f chattransport.Facts) bool { return f.Mode.Current == "plan" }); f.Model.Current != "model-b" || f.Level.Current != "medium" {
		t.Fatalf("%+v %+v", f.Model, f.Level)
	}
	send(t, d, "one")
	p.complete("completed", nil)
	eventually(t, "a second message", func() bool { return d.Send(testContext(t), text("two"), chattransport.Delivery{}) == nil })
	want := []string{
		`{"clientUserMessageId":"one","collaborationMode":{"mode":"plan","settings":{"developer_instructions":null,"model":"model-b","reasoning_effort":"medium"}},"effort":"medium","input":[{"text":"text of one","type":"text"}],"model":"model-b","threadId":"new-thread"}`,
		`{"clientUserMessageId":"two","input":[{"text":"text of two","type":"text"}],"threadId":"new-thread"}`,
	}
	if got := c.sent("turn/start"); !slices.Equal(got, want) {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestModelDisappears(t *testing.T) {
	without := always(object{"data": []object{modelEntry("model-a", "low", "high")}})
	t.Run("chosen for the next message", func(t *testing.T) {
		c := newCodex()
		d, p, before := told(t, c)
		p.tells(setSettings, unheardOf(setSettings))
		if err := choose(d, t, chattransport.OptionModel, "model-b"); err != nil {
			t.Fatal(err)
		}
		facts(t, d)
		p.tells(askModels, without)
		p.event("account/updated", object{"authMode": "chatgpt", "reason": "workspaceRoutingReady"})
		expect(t, d, " error | Codex no longer offers the model model-b, so it is not used")
		if f := facts(t, d); f.Model.Current != "model-a" || f.Model.ChosenBy != before.Model.ChosenBy || f.Level.Current != "low" {
			t.Fatalf("%+v %+v", f.Model, f.Level)
		}
		send(t, d, "one")
		if got := c.sent("turn/start")[0]; strings.Contains(got, "model-b") {
			t.Fatalf("the message asks for a model that is gone: %s", got)
		}
	})
	t.Run("in use", func(t *testing.T) {
		c := newCodex()
		d, p, _ := told(t, c)
		if err := choose(d, t, chattransport.OptionModel, "model-b"); err != nil {
			t.Fatal(err)
		}
		p.tells(askModels, without)
		p.event("account/updated", object{"authMode": "chatgpt", "reason": "workspaceRoutingReady"})
		f := factsUntil(t, d, "one model", func(f chattransport.Facts) bool { return len(f.Model.List) == 1 })
		if f.Model.Current != "model-b" || f.Level.List != nil {
			t.Fatalf("Marshal changed the model by itself, or knows levels of it: %+v %+v", f.Model, f.Level)
		}
		wantRefused(t, choose(d, t, chattransport.OptionModel, "model-b"), chattransport.ErrNotOffered)
	})
}

func TestFactsOfAnotherAccount(t *testing.T) {
	c := newCodex()
	d, p, _ := told(t, c)
	p.tells(askAccount, always(object{"account": nil, "requiresOpenaiAuth": true}))
	p.event("account/updated", object{"authMode": nil, "planType": nil, "reason": nil})
	if f := facts(t, d); f.Account != "" || f.Plan != "" || f.SignIn != chattransport.SignInUnknown || f.Model.List != nil {
		t.Fatalf("facts of the account before: %+v", f)
	}
	f := factsUntil(t, d, "the sign-in and the models", func(f chattransport.Facts) bool { return f.SignIn != "" && f.Model.List != nil })
	if f.SignIn != chattransport.SignedOut || f.Account != "" {
		t.Fatalf("%+v", f)
	}
}

func TestFactsDuringTheConversation(t *testing.T) {
	c := newCodex()
	d, p, _ := told(t, c)
	send(t, d, "one")
	p.event("turn/plan/updated", object{"explanation": nil, "plan": []object{{"step": "look", "status": "completed"}, {"step": "write", "status": "inProgress"}, {"step": "test", "status": "pending"}, {"step": "?", "status": "new"}}})
	want := []chattransport.Step{{Text: "look", State: chattransport.StepDone}, {Text: "write", State: chattransport.StepRunning}, {Text: "test", State: chattransport.StepPending}, {Text: "?"}}
	if f := facts(t, d); !slices.Equal(f.Steps, want) {
		t.Fatalf("steps %+v", f.Steps)
	}
	p.event("mcpServer/startupStatus/updated", object{"name": "slow", "status": "failed", "error": "token abc"})
	if f := facts(t, d); !slices.Contains(f.Servers, chattransport.ToolServer{Name: "slow", State: chattransport.ServerFailed}) || len(f.Servers) != 3 {
		t.Fatalf("servers %+v", f.Servers)
	}
	p.event("mcpServer/startupStatus/updated", object{"threadId": "other", "name": "theirs", "status": "ready"})
	p.uses(20)
	f := facts(t, d)
	if len(f.Servers) != 3 || f.Context.Used == nil || *f.Context.Used != 120 || *f.Context.Size != 1000 || f.Context.At.IsZero() {
		t.Fatalf("servers %+v, context %+v", f.Servers, f.Context)
	}
	p.tells(askSkills, always(object{"data": []object{}}))
	p.event("skills/changed", object{"threadId": nil, "turnId": nil})
	if f := facts(t, d); len(f.Commands) != 2 {
		t.Fatalf("commands %+v", f.Commands)
	}
}

func TestHelpers(t *testing.T) {
	c := newCodex()
	d, p, _ := told(t, c)
	send(t, d, "one")
	state := func(want ...string) {
		t.Helper()
		var got []string
		for _, h := range facts(t, d).Helpers {
			got = append(got, fmt.Sprintf("%s %s %s", h.Call, h.Name, h.State))
		}
		if !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	spawn := object{"type": "collabAgentToolCall", "id": "call-1", "tool": "spawnAgent", "status": "completed", "prompt": "look around",
		"receiverThreadIds": []string{"sub"}, "agentsStates": object{"sub": object{"status": "running"}}}
	p.event("item/completed", object{"item": spawn})
	state("call-1 look around running")
	p.write(object{"method": "thread/started", "params": object{"thread": object{"id": "sub", "parentThreadId": "new-thread", "agentNickname": "Ada"}}})
	state("call-1 Ada running")
	p.write(object{"method": "thread/started", "params": object{"thread": object{"id": "copy", "parentThreadId": nil}}}) // no helper
	p.write(object{"method": "turn/completed", "params": object{"threadId": "sub", "turn": object{"id": "x", "status": "failed"}}})
	state("call-1 Ada failed")
	p.event("item/completed", object{"item": object{"type": "subAgentActivity", "id": "a", "kind": "started", "agentThreadId": "sub-2", "agentPath": "/root/tester"}})
	state("call-1 Ada failed", "a tester running")
	p.event("item/completed", object{"item": object{"type": "subAgentActivity", "id": "b", "kind": "completed", "agentThreadId": "sub-2", "agentPath": "/root/tester"}})
	state("call-1 Ada failed", "a tester done")
	// Helpers count their tokens apart, so nobody knows what this turn used.
	p.uses(5)
	p.complete("completed", nil)
	for {
		if o := observe(t, d); o.Event.Kind == chattransport.EventResult {
			if o.Usage != nil {
				t.Fatalf("used %+v", o.Usage)
			}
			return
		}
	}
}

// A helper can begin before Codex names the call that made it. Nothing it does
// may look like a step of the conversation.
func TestStepsOfAHelper(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	p := c.current()
	steps := func(want ...string) {
		t.Helper()
		for _, w := range want {
			o := observe(t, d)
			for o.Facts != nil {
				o = observe(t, d)
			}
			if got := o.Parent + ": " + show(o); got != w {
				t.Fatalf("got\n %s\nwant\n %s", got, w)
			}
		}
	}
	sub := func(method string, item object) {
		p.event(method, object{"threadId": "sub", "turnId": "s", "item": item})
	}
	run := object{"type": "commandExecution", "id": "c", "command": "ls", "status": "completed", "aggregatedOutput": "a.go"}
	p.write(object{"method": "thread/started", "params": object{"thread": object{"id": "sub", "parentThreadId": "new-thread"}}})
	sub("item/started", run)
	p.say("Meanwhile")
	made := object{"type": "subAgentActivity", "id": "call-1", "kind": "started", "agentThreadId": "sub", "agentPath": "/root/tester"}
	p.event("item/started", object{"item": made})
	p.event("item/completed", object{"item": made})
	sub("item/completed", run)
	sub("item/completed", object{"type": "reasoning", "id": "r", "summary": []string{"Hm"}})
	sub("item/completed", object{"type": "agentMessage", "id": "m", "text": "Found it"})
	p.event("item/completed", object{"threadId": "stranger", "turnId": "s", "item": object{"type": "agentMessage", "id": "m", "text": "Hello"}})
	p.ask(askCommand, object{"threadId": "sub", "turnId": "s", "itemId": "d", "command": "make"})
	steps(": one text_delta | codex-turn-1:message-1 | Meanwhile", ": one text | codex-turn-1:message-1 | Meanwhile",
		": one tool_use | call-1 | agent | tester", "call-1: one tool_use | c | shell | ls", ": one tool_result | call-1",
		"call-1: one tool_result | c | a.go", "call-1: one thinking | s:r | Hm", "call-1: one text | s:m | Found it",
		"call-1: one ask d [shell] make")
	p.uses(5)
	p.complete("completed", nil)
	for {
		if o := observe(t, d); o.Event != nil && o.Event.Kind == chattransport.EventResult {
			if o.Usage != nil {
				t.Fatalf("used %+v", o.Usage)
			}
			return
		}
	}
}

// The form of the message is that of request_user_input_async in the source of
// Codex; there is no recording of one.
func TestQuestionThatDoesNotWait(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	c.current().event("item/completed", object{"item": object{"type": "agentMessage", "id": "q", "text": "Which colour?\n- red\n- green", "delivery": "async",
		"questions": []object{{"title": "Which colour?", "options": []string{"red", "green"}}}}})
	var got []chattransport.Event
	for len(got) < 2 {
		if o := observe(t, d); o.Event != nil {
			got = append(got, *o.Event)
		}
	}
	if got[0].Kind != chattransport.EventText || got[1].Kind != chattransport.EventError || got[1].Note != chattransport.NoteQuestion || got[1].Text != "Codex asks this and goes on working meanwhile. Answer it with a message." || got[1].TurnID != got[0].TurnID {
		t.Fatalf("%+v", got)
	}
}

func TestPictures(t *testing.T) {
	c := newCodex()
	d, p, _ := told(t, c)
	blind := modelEntry("blind", "low")
	blind["inputModalities"] = []string{"text"}
	p.tells(askModels, always(object{"data": []object{modelEntry("model-a", "low"), blind}}))
	p.event("account/updated", object{"authMode": "chatgpt"})
	factsUntil(t, d, "the new list", func(f chattransport.Facts) bool { return len(f.Model.List) == 2 })
	picture := chattransport.Attachment{Name: "a.png", MediaType: "image/png", Data: []byte("png")}
	with := func(steer chattransport.TurnID, a ...chattransport.Attachment) chattransport.Delivery {
		return chattransport.Delivery{Steer: steer, Attachments: a}
	}
	refused := func(m chattransport.Turn, how chattransport.Delivery) {
		t.Helper()
		if err := d.Send(testContext(t), m, how); !errors.Is(err, chattransport.ErrRefused) {
			t.Fatalf("got %v", err)
		}
	}
	wantRefused(t, d.Send(testContext(t), text("file"), with("", picture, chattransport.Attachment{MediaType: "text/plain", Data: []byte("x")})), chattransport.ErrUnsupported)
	wantRefused(t, d.Send(testContext(t), text("svg"), with("", chattransport.Attachment{MediaType: "image/svg+xml", Data: []byte("x")})), chattransport.ErrUnsupported)
	wantRefused(t, d.Send(testContext(t), command("review", "/review"), with("", picture)), chattransport.ErrUnsupported)
	refused(text("empty"), with("", chattransport.Attachment{MediaType: "image/png"}))
	refused(text("large"), with("", picture, chattransport.Attachment{MediaType: "image/png", Data: make([]byte, 20<<20)}))
	if got := append(c.sent("turn/start"), c.sent("review/start")...); len(got) > 0 {
		t.Fatalf("Codex got %q", got)
	}
	if err := d.Send(testContext(t), text("one"), with("", picture)); err != nil {
		t.Fatal(err)
	}
	if err := d.Send(testContext(t), text("two"), with("one", picture)); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"turn/start", "turn/steer"} {
		got := c.sent(method)
		if len(got) != 1 || !strings.Contains(got[0], `{"type":"image","url":"data:image/png;base64,cG5n"}`) {
			t.Fatalf("%s got %q", method, got)
		}
	}
	p.complete("completed", nil)
	eventually(t, "the turn ends", func() bool {
		return observe(t, d).Event.Kind == chattransport.EventResult
	})
	if err := choose(d, t, chattransport.OptionModel, "blind"); err != nil {
		t.Fatal(err)
	}
	wantRefused(t, d.Send(testContext(t), text("three"), with("", picture)), chattransport.ErrUnsupported)
}

func TestThinkingText(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	p := c.current()
	for _, delta := range []object{{"delta": "First", "summaryIndex": 0}, {"delta": " thing", "summaryIndex": 0}, {"delta": "Second", "summaryIndex": 1}} {
		delta["itemId"] = "r"
		p.event("item/reasoning/summaryTextDelta", delta)
	}
	p.event("item/completed", object{"item": object{"type": "reasoning", "id": "r", "summary": []string{"First thing", "Second"}, "content": []string{"raw"}}})
	p.event("item/completed", object{"item": object{"type": "reasoning", "id": "s", "summary": []string{}, "content": []string{"raw"}}})
	p.event("item/completed", object{"item": object{"type": "reasoning", "id": "e", "summary": []string{}, "content": []string{}}})
	p.complete("completed", nil)
	expect(t, d,
		"one thinking_delta | codex-turn-1:r | First", "one thinking_delta | codex-turn-1:r |  thing", "one thinking_delta | codex-turn-1:r | \n\nSecond",
		"one thinking | codex-turn-1:r | First thing\n\nSecond", "one thinking | codex-turn-1:s | raw", "one result | new-thread")
}

func command(id, text string) chattransport.Turn {
	return chattransport.Turn{ID: id, Text: text, Owner: true}
}

func TestCommandsAreRequests(t *testing.T) {
	for text, want := range map[string][2]string{
		"/compact":              {"thread/compact/start", `{"threadId":"new-thread"}`},
		"/review":               {"review/start", `{"target":{"type":"uncommittedChanges"},"threadId":"new-thread"}`},
		" /review only\nthe UI": {"review/start", `{"target":{"instructions":"only\nthe UI","type":"custom"},"threadId":"new-thread"}`},
		"/tidy the docs":        {"turn/start", `{"clientUserMessageId":"one","input":[{"text":"$tidy the docs","type":"text"},{"name":"tidy","path":"/skills/tidy/SKILL.md","type":"skill"}],"threadId":"new-thread"}`},
		"/off now":              {"turn/start", `{"clientUserMessageId":"one","input":[{"text":"/off now","type":"text"}],"threadId":"new-thread"}`},
		"/compact/x is broken":  {"turn/start", `{"clientUserMessageId":"one","input":[{"text":"/compact/x is broken","type":"text"}],"threadId":"new-thread"}`},
	} {
		t.Run(text, func(t *testing.T) {
			c := newCodex()
			d, p, _ := told(t, c)
			if err := d.Send(testContext(t), command("one", text), chattransport.Delivery{}); err != nil {
				t.Fatal(err)
			}
			if got := c.sent(want[0]); len(got) != 1 || got[0] != want[1] {
				t.Fatalf("got %s\nwant %s", got, want)
			}
			p.complete("completed", nil)
			if o := observe(t, d); show(o) != "one result | new-thread" {
				t.Fatalf("got %s", show(o))
			}
		})
	}
	t.Run("not from the owner", func(t *testing.T) {
		c := newCodex()
		d := start(t, c)
		if err := d.Send(testContext(t), chattransport.Turn{ID: "one", Text: "/compact"}, chattransport.Delivery{}); err != nil {
			t.Fatal(err)
		}
		if len(c.sent("turn/start")) != 1 {
			t.Fatal("a message that is not the owner's ran a command")
		}
	})
	t.Run("not into a running turn", func(t *testing.T) {
		d := startTurn(t, newCodex())
		err := d.Send(testContext(t), command("two", "/compact"), chattransport.Delivery{Steer: "one"})
		if !errors.Is(err, chattransport.ErrRefused) {
			t.Fatalf("got %v", err)
		}
	})
}

// Codex takes a request to compact before it checks it, and then only says that
// it failed.
func TestCompactThatNeverBegins(t *testing.T) {
	c := newCodex()
	c.preset = map[string]func(object) object{"thread/compact/start": always(object{})}
	d := start(t, c)
	if err := d.Send(testContext(t), command("one", "/compact"), chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	c.current().event("error", object{"turnId": "never", "willRetry": false, "error": object{"message": "Cannot start /compact."}})
	expect(t, d, " session | new-thread | synthetic-model", "one result | new-thread | Codex turn failed: Cannot start /compact. | error")
	send(t, d, "two")
}

func TestCompactAndReviewAreShown(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	p := c.current()
	p.event("item/started", object{"item": object{"type": "contextCompaction", "id": "c"}})
	p.event("item/completed", object{"item": object{"type": "contextCompaction", "id": "c"}})
	p.event("item/completed", object{"item": object{"type": "enteredReviewMode", "id": "r", "review": "current changes"}})
	p.event("item/completed", object{"item": object{"type": "exitedReviewMode", "id": "x", "review": "All good."}})
	p.say("All good.")
	expect(t, d, "one tool_use | c | compact", "one tool_result | c", "one tool_use | r | review | current changes", "one tool_result | r",
		"one text_delta | codex-turn-1:message-1 | All good.")
}

func TestFork(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	p := c.current()
	fork := func(id string) (chattransport.SessionRef, error) {
		return d.Fork(testContext(t), chattransport.SessionRef{ID: id})
	}
	if _, err := fork("new-thread"); !errors.Is(err, chattransport.ErrTurnBusy) || !errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("copy during a turn: %v", err)
	}
	p.complete("completed", nil)
	expect(t, d, "one result | new-thread")
	ref, err := fork("new-thread")
	if err != nil || ref.ID != "copy-of-new-thread" {
		t.Fatalf("%v %v", ref, err)
	}
	if got := c.sent("thread/fork"); got[0] != `{"approvalsReviewer":"user","cwd":"/project","excludeTurns":true,"threadId":"new-thread"}` {
		t.Fatalf("sent %s", got)
	}
	if got := c.sent("thread/unsubscribe"); len(got) != 1 || got[0] != `{"threadId":"copy-of-new-thread"}` {
		t.Fatalf("the copy stays open: %s", got)
	}
	c.mu.Lock()
	c.refuse["thread/fork"] = object{"code": -32600, "message": "no such thread"}
	c.mu.Unlock()
	if _, err := fork("gone"); !errors.Is(err, chattransport.ErrRefused) || !strings.Contains(err.Error(), "no such thread") {
		t.Fatalf("got %v", err)
	}
}

func TestUsageOfATurn(t *testing.T) {
	for name, tc := range map[string]struct {
		saved  string // the thread that is continued
		replay bool   // Codex repeats the old figures first, as it does
		end    string
		want   int64
	}{
		"new thread":                {"", false, "completed", 30},
		"continued":                 {"saved", true, "completed", 30},
		"continued without figures": {"saved", false, "completed", -1},
		"interrupted":               {"", false, "interrupted", -1},
		"failed":                    {"", false, "failed", -1},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCodex()
			d := driver(c, 1)
			defer d.Close()
			s := session()
			s.SessionID = tc.saved
			if err := d.Start(testContext(t), s); err != nil {
				t.Fatal(err)
			}
			p := c.current()
			if tc.saved != "" {
				p.output = 500
			}
			if tc.replay {
				p.uses(0)
			}
			send(t, d, "one")
			p.uses(10)
			p.uses(20)
			p.complete(tc.end, nil)
			for {
				o := observe(t, d)
				if o.Event.Kind != chattransport.EventResult {
					continue
				}
				got := int64(-1)
				if o.Usage != nil {
					got = *o.Usage.OutputTokens
				}
				if got != tc.want || o.Usage != nil && o.Usage.ModelMs != nil {
					t.Fatalf("used %d (%+v), want %d", got, o.Usage, tc.want)
				}
				return
			}
		})
	}
}

// recordedCodex answers with what a real Codex said. Requests that were not
// recorded are refused, as by a version that does not know them.
type recordedCodex struct {
	*syntheticCodex
	lines []recordedLine
}

type recordedLine struct {
	Dir string
	Msg map[string]json.RawMessage
}

func recording(t *testing.T, name string) *recordedCodex {
	t.Helper()
	file, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	r := &recordedCodex{syntheticCodex: newCodex()}
	lines := bufio.NewScanner(file)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var line recordedLine
		if err := json.Unmarshal(lines.Bytes(), &line); err != nil {
			t.Fatal(err)
		}
		if line.Dir == "in" || line.Dir == "out" {
			r.lines = append(r.lines, line)
		}
	}
	if len(r.lines) == 0 || lines.Err() != nil {
		t.Fatalf("empty recording: %v", lines.Err())
	}
	r.play = r.next
	return r
}

// next continues the recording when Marshal sends what it sent then: it says
// everything up to the next message of Marshal. It holds the lock of play.
func (r *recordedCodex) next(p *codexProcess, m message) bool {
	if len(r.lines) == 0 {
		return false
	}
	var method string
	_ = json.Unmarshal(r.lines[0].Msg["method"], &method)
	if method != m.Method || r.lines[0].Dir != "in" {
		return false
	}
	recorded := string(r.lines[0].Msg["id"])
	r.lines = r.lines[1:]
	for len(r.lines) > 0 && r.lines[0].Dir == "out" {
		msg := r.lines[0].Msg
		if msg["method"] == nil && string(msg["id"]) == recorded {
			msg["id"] = m.ID
		}
		line, _ := json.Marshal(msg)
		p.raw(string(line) + "\n")
		r.lines = r.lines[1:]
	}
	return true
}

// A whole recorded conversation, and its continuation in a new process.
func TestRecordedSession(t *testing.T) {
	const thread = "00000000-0000-4000-8000-000000000002"
	for _, tc := range []struct {
		file, saved string
		used        []string // by turn; the last one is stopped
		context     int64
	}{
		{"recorded_codex_four_turns.jsonl", "", []string{"15", "55", "83", "unknown"}, 13817},
		{"recorded_codex_resumed.jsonl", thread, []string{"6"}, 14089},
	} {
		t.Run(tc.file, func(t *testing.T) {
			r := recording(t, tc.file)
			d := codexrpc.NewSession(codexrpc.Options{}, chattransport.DriverOptions{Runner: r})
			defer d.Close()
			s := session()
			s.SessionID = tc.saved
			s.Args = []string{"-s", "read-only", "-a", "on-request"}
			if err := d.Start(testContext(t), s); err != nil {
				t.Fatal(err)
			}
			var view chattransport.FactsView
			asked := 0
			for i, want := range tc.used {
				id := fmt.Sprintf("turn-%d", i)
				send(t, d, id)
				for done, stopped := false, false; !done; {
					o := observe(t, d)
					view.Apply(o)
					switch {
					case o.At.IsZero():
						t.Fatalf("no time: %s", show(o))
					case o.Ask != nil:
						asked++
						if err := d.Decide(testContext(t), *o.Ask, chattransport.Decision{}); err != nil {
							t.Fatal(err)
						}
					case want == "unknown" && !stopped && o.Event.Kind == chattransport.EventTextDelta:
						stopped = true
						if err := d.Interrupt(testContext(t), chattransport.TurnID(id)); err != nil {
							t.Fatal(err)
						}
					case o.Event.Kind == chattransport.EventResult:
						got := "unknown"
						if o.Usage != nil {
							got = fmt.Sprint(*o.Usage.OutputTokens)
						}
						if got != want || o.Turn != chattransport.TurnID(id) || o.Event.IsError != (want == "unknown") {
							t.Fatalf("%s used %s, want %s", show(o), got, want)
						}
						done = true
					}
				}
			}
			if asked != max(0, len(tc.used)-3) {
				t.Errorf("%d requests", asked)
			}
			// The first report waits for the refusals, which can come last.
			f, _ := view.Facts()
			for f.Context.Used == nil || *f.Context.Used != tc.context {
				view.Apply(observe(t, d))
				f, _ = view.Facts()
			}
			if f.CLIVersion != "0.177.4" || f.Model.Current != "gpt-6.1-sol" || f.Level.Current != "low" || f.Model.List != nil ||
				f.Context.Used == nil || *f.Context.Used != tc.context || *f.Context.Size != 475000 ||
				!slices.Equal(f.Servers, []chattransport.ToolServer{{Name: "codex_apps", State: chattransport.ServerConnected}}) {
				t.Errorf("facts %+v", f)
			}
		})
	}
}

// A helper can have helpers. They are listed, and what they do and ask names
// the call that made them.
func TestHelpersOfAHelper(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	p := c.current()
	made := func(thread, turn, call, sub, path string) {
		item := object{"type": "subAgentActivity", "id": call, "kind": "started", "agentThreadId": sub, "agentPath": path}
		p.event("item/completed", object{"threadId": thread, "turnId": turn, "item": item})
	}
	made("new-thread", "codex-turn-1", "call-1", "sub", "/root/tester")
	p.write(object{"method": "thread/started", "params": object{"thread": object{"id": "deep", "parentThreadId": "sub", "agentNickname": "Ada"}}})
	made("sub", "s", "call-2", "deep", "/root/tester/ada")
	p.event("item/completed", object{"threadId": "deep", "turnId": "x", "item": object{"type": "agentMessage", "id": "m", "text": "Found it"}})
	p.ask(askCommand, object{"threadId": "deep", "turnId": "x", "itemId": "e", "command": "make"})
	var said, asked bool
	for !said || !asked {
		o := observe(t, d)
		if o.Event != nil && o.Event.Text == "Found it" {
			if said = true; o.Parent != "call-2" {
				t.Fatalf("its step is of %q", o.Parent)
			}
		}
		if o.Ask != nil {
			if asked = true; o.Parent != "call-2" {
				t.Fatalf("its request is of %q", o.Parent)
			}
		}
	}
}
