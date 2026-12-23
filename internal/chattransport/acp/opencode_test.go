package acp

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
)

// syntheticOpenCode answers as OpenCode's public protocol code does. No real
// session was recorded.
func syntheticOpenCode() *scriptedAgent {
	a := newAgent(object{
		"loadSession":         true,
		"promptCapabilities":  object{"image": true, "embeddedContext": true},
		"sessionCapabilities": object{"resume": object{}, "fork": object{}},
	})
	a.meta = object{"steering": object{"supported": true}}
	a.info = object{"name": "OpenCode", "version": "2.4.1"}
	a.options = []object{
		{"id": "model", "category": "model", "type": "select", "currentValue": "maker/small", "options": []object{{"value": "maker/small", "name": "Small"}, {"value": "maker/large", "name": "Large"}}},
		{"id": "effort", "category": "thought_level", "type": "select", "currentValue": "default", "options": []object{{"value": "default", "name": "Default"}, {"value": "high", "name": "High"}}},
		{"id": "mode", "category": "mode", "type": "select", "currentValue": "build", "options": []object{{"value": "build", "name": "build"}, {"value": "plan", "name": "plan"}}},
	}
	return a
}

func openCode(t *testing.T, a *scriptedAgent, o OpenCodeOptions) *Session {
	t.Helper()
	s := NewOpenCode(o, chattransport.DriverOptions{Runner: a}).(*Session)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// openCodeTurn is a session with a running turn, whose opening was read.
func openCodeTurn(t *testing.T, a *scriptedAgent) *Session {
	t.Helper()
	s := openCode(t, a, OpenCodeOptions{Version: "1.2.3"})
	if err := s.Start(timeout(t, patience), chattransport.Session{Binary: "opencode", Dir: "/project"}); err != nil {
		t.Fatal(err)
	}
	next(t, s) // the session
	next(t, s) // its facts
	send(t, s, "t1")
	return s
}

// skipFacts reads the next observation that is no report.
func skipFacts(t *testing.T, s *Session) chattransport.Observation {
	t.Helper()
	for {
		if o := next(t, s); o.Facts == nil {
			return o
		}
	}
}

func (a *scriptedAgent) additions() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.added)
}

func (p *agentProcess) child(id string, fields object) {
	params := object{"rootSessionId": p.id(), "childSessionId": id, "parentSessionId": p.id(), "depth": 1, "title": "Find the tests"}
	for k, v := range fields {
		params[k] = v
	}
	p.write(object{"method": "opencode/session/child_update", "params": params})
}

func (p *agentProcess) form(id string, properties string) {
	p.write(object{"id": id, "method": "elicitation/create", "params": object{
		"mode": "form", "sessionId": p.id(), "toolCallId": "q", "message": "Questions",
		"requestedSchema": object{"type": "object", "properties": json.RawMessage(properties)},
	}})
}

func (a *scriptedAgent) answered(t *testing.T, id string) string {
	t.Helper()
	var got string
	eventually(t, "the request got no answer", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, m := range a.wire {
			if string(m.ID) == `"`+id+`"` {
				got = string(m.Result)
				if m.Error != nil {
					got = m.Error.Message
				}
				return true
			}
		}
		return false
	})
	return got
}

func TestOpenCodeConforms(t *testing.T) {
	sessiontest.Run(t, func(t *testing.T, generation uint64) sessiontest.Subject {
		t.Cleanup(func() {
			if t.Skipped() {
				t.Error("a rule was not checked")
			}
		})
		a := syntheticOpenCode()
		a.info, a.options = nil, nil // the rules bring their own facts
		d := NewOpenCode(OpenCodeOptions{}, chattransport.DriverOptions{Runner: a, Generation: generation})
		return sessiontest.Subject{Driver: d, Session: launch(), Control: a}
	})
}

func TestOpenCodeCopiesAConversation(t *testing.T) {
	a := syntheticOpenCode()
	s := openCode(t, a, OpenCodeOptions{})
	if err := s.Start(timeout(t, patience), chattransport.Session{Binary: "opencode", Dir: "/project"}); err != nil {
		t.Fatal(err)
	}
	ref, err := s.Fork(timeout(t, patience), chattransport.SessionRef{ID: "new-session"})
	if err != nil || ref.ID != "copy-of-new-session" {
		t.Fatalf("%v %v", ref, err)
	}
	sameJSON(t, a.params(t, "session/fork"), `{"sessionId":"new-session","cwd":"/project","mcpServers":[]}`)
}

func TestOpenCodeGreeting(t *testing.T) {
	a := syntheticOpenCode()
	s := openCode(t, a, OpenCodeOptions{Version: "1.2.3", Choices: OpenCodeChoices("maker/large#high")})
	if c := s.Capabilities(); !c.Steer || !c.Resume || !c.Questions {
		t.Fatalf("before the start: %+v", c)
	}
	if err := s.Start(timeout(t, patience), chattransport.Session{Binary: "opencode", Dir: "/project"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.args[0], []string{"acp"}) {
		t.Fatalf("started with %q", a.args[0])
	}
	sameJSON(t, a.params(t, "initialize"), `{"protocolVersion":1,"clientInfo":{"name":"marshal","title":"Marshal","version":"1.2.3"},
		"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false,
			"elicitation":{"form":{}},"_meta":{"opencode/child-session-updates":true}}}`)
	if c := s.Capabilities(); !c.Steer || !c.Resume || !c.Questions || !c.Pictures || !c.EmbeddedFiles || !c.Fork || c.Limits || c.Compact {
		t.Fatalf("%+v", c)
	}
	next(t, s)
	f := next(t, s).Facts
	if f == nil || f.CLIVersion != "2.4.1" || f.Model.Current != "maker/large" || f.Model.ChosenBy != chattransport.ChosenByOwner ||
		f.Level.Current != "high" || f.Mode.Current != "build" || len(f.Mode.List) != 2 {
		t.Fatalf("%+v", f)
	}
	a.current().update(object{"sessionUpdate": "available_commands_update", "availableCommands": []object{{"name": "compact", "description": "Shorten"}, {"name": "review", "description": "Look"}}})
	if o := next(t, s); len(o.Facts.Commands) != 2 || !s.Capabilities().Compact {
		t.Fatalf("%+v", o.Facts)
	}
	if got := OpenCodeNotReported(*f); strings.Contains(got, "\n") || !strings.Contains(got, "limits of the account") {
		t.Fatal(got)
	}
}

func TestOpenCodeKeepsTheChosenModel(t *testing.T) {
	a := syntheticOpenCode()
	a.stuck = true
	s := openCode(t, a, OpenCodeOptions{Choices: OpenCodeChoices("maker/large")})
	refused(t, s.Start(timeout(t, patience), launch()), chattransport.ErrNotOffered)
	if got := a.Received(); len(got) != 0 {
		t.Fatalf("a message reached another model: %q", got)
	}
	for model, want := range map[string]int{" ": 0, "maker/large": 1, "maker/large#high": 2, "#high": 0} {
		if got := OpenCodeChoices(model); len(got) != want {
			t.Errorf("%q: %+v", model, got)
		}
	}
}

func TestOpenCodeNeedsSignIn(t *testing.T) {
	a := syntheticOpenCode()
	a.refuse["session/new"] = &rpcError{Code: codeSignIn, Message: "Authentication required"}
	s := openCode(t, a, OpenCodeOptions{})
	err := s.Start(timeout(t, patience), launch())
	refused(t, err, ErrSignIn)
	if !strings.Contains(err.Error(), "opencode auth login") {
		t.Fatal(err)
	}
	delete(a.refuse, "session/new")
	s = openCodeTurn(t, a)
	p := a.current()
	p.write(object{"id": p.takePrompt(), "error": object{"code": codeSignIn, "message": "Authentication required"}})
	if o := next(t, s); o.Facts == nil || o.Facts.SignIn != chattransport.SignedOut {
		t.Fatalf("%+v", o)
	}
	if o := next(t, s); !o.Event.IsError || !strings.Contains(o.Event.Text, "opencode auth login") {
		t.Fatalf("%+v", o.Event)
	}
}

func TestSteer(t *testing.T) {
	a := syntheticOpenCode()
	s := openCodeTurn(t, a)
	ctx := timeout(t, patience)
	add := func(text string, turn chattransport.TurnID, files ...chattransport.Attachment) error {
		return s.Send(ctx, chattransport.Turn{ID: "more", Text: text}, chattransport.Delivery{Steer: turn, Attachments: files})
	}
	if err := add("also this", "t1", chattransport.Attachment{MediaType: "image/png", Data: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, a.params(t, "_session/steering"), `{"sessionId":"new-session","prompt":[{"type":"text","text":"also this"},{"type":"image","mimeType":"image/png","data":"eA=="}]}`)
	refused(t, add("wrong turn", "t0"), chattransport.ErrNotRunning)

	a.current().update(object{"sessionUpdate": "available_commands_update", "availableCommands": []object{{"name": "review"}}})
	next(t, s)
	refused(t, add(" /review now", "t1"), chattransport.ErrRefused)
	if err := add("/reviewer is a word", "t1"); err != nil {
		t.Fatal(err)
	}

	a.mu.Lock()
	a.steers = []object{{"outcome": "promptRequired", "reason": "noRunningTurn"}, {"outcome": "new word"}}
	a.mu.Unlock()
	refused(t, add("too late", "t1"), chattransport.ErrNotRunning)
	if err := add("who knows", "t1"); err == nil || errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("an unknown reply was taken for certain: %v", err)
	}

	if err := s.Interrupt(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	refused(t, add("after the stop", "t1"), chattransport.ErrNotRunning)
	if got := a.additions(); !slices.Equal(got, []string{"also this", "/reviewer is a word", "too late", "who knows"}) {
		t.Fatalf("%q", got)
	}
	a.current().finish(object{"stopReason": "cancelled"})
	expect(t, s, "t1 result interrupted (error)")
	refused(t, add("after the end", "t1"), chattransport.ErrNotRunning)

	b := syntheticOpenCode()
	b.meta = nil
	s = openCodeTurn(t, b)
	refused(t, add("no way", "t1"), chattransport.ErrUnsupported)
	if s.Capabilities().Steer || len(b.additions()) != 0 {
		t.Fatal("steering without an offer")
	}
}

const twoQuestions = `{
	"q1":{"type":"string","title":"Colour","description":"Which colour?","oneOf":[{"const":"r","title":"Red","description":"warm"},{"const":"b","title":"Blue"}]},
	"q1_custom":{"type":"string","title":"Colour (other)","description":"Type your own answer"},
	"q0":{"type":"array","title":"Parts","description":"Which parts?","items":{"anyOf":[{"const":"web","title":"Web"},{"const":"cli","title":"CLI"}]}},
	"q0_custom":{"type":"string","title":"Parts (other)"}}`

func TestQuestions(t *testing.T) {
	a := syntheticOpenCode()
	s := openCodeTurn(t, a)
	ctx := timeout(t, patience)
	p := a.current()
	ask := func(id, properties string) chattransport.Observation {
		t.Helper()
		p.form(id, properties)
		o := next(t, s)
		if o.Ask == nil || len(o.Questions) == 0 || o.Turn != "t1" || o.Call != "q" {
			t.Fatalf("%+v", o)
		}
		return o
	}

	o := ask("f1", twoQuestions)
	if len(o.Questions) != 2 {
		t.Fatalf("%+v", o.Questions)
	}
	first, second := o.Questions[0], o.Questions[1] // the order of the form
	if first.ID != "q1" || first.Header != "Colour" || first.Text != "Which colour?" || first.Multiple || !first.FreeText ||
		!slices.Equal(first.Options, []chattransport.QuestionOption{{Label: "Red", Description: "warm"}, {Label: "Blue"}}) {
		t.Fatalf("%+v", first)
	}
	if second.ID != "q0" || !second.Multiple || !second.FreeText || len(second.Options) != 2 {
		t.Fatalf("%+v", second)
	}
	refused(t, s.Decide(ctx, *o.Ask, chattransport.Decision{Allow: true}), chattransport.ErrBadAnswer)
	refused(t, s.Answer(ctx, *o.Ask, []chattransport.Answer{{Question: "q1", Values: []string{"Red"}}}), chattransport.ErrBadAnswer)
	answers := []chattransport.Answer{{Question: "q0", Values: []string{"Web", "docs"}}, {Question: "q1", Values: []string{"Red"}}}
	if err := s.Answer(ctx, *o.Ask, answers); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, a.answered(t, "f1"), `{"action":"accept","content":{"q1":"r","q0":["web"],"q0_custom":"docs"}}`)
	refused(t, s.Answer(ctx, *o.Ask, answers), chattransport.ErrNotPending)

	o = ask("f2", twoQuestions)
	if err := s.Answer(ctx, *o.Ask, []chattransport.Answer{{Question: "q1", Values: []string{" green "}}, {Question: "q0", Values: []string{"CLI"}}}); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, a.answered(t, "f2"), `{"action":"accept","content":{"q1_custom":"green","q0":["cli"]}}`)

	o = ask("f3", `{"sure":{"type":"boolean","title":"Sure?"},"n":{"type":"integer","minimum":1,"maximum":9},"x":{"type":"number"},"name":{"type":"string","minLength":2,"pattern":"^[a-z]+$"},
		"pick":{"type":"array","items":{"enum":["a","b","c"]},"minItems":2}}`)
	give := func(n, x, name string, pick ...string) error {
		return s.Answer(ctx, *o.Ask, []chattransport.Answer{{Question: "sure", Values: []string{"No"}}, {Question: "n", Values: []string{n}}, {Question: "x", Values: []string{x}},
			{Question: "name", Values: []string{name}}, {Question: "pick", Values: pick}})
	}
	for _, bad := range []error{
		give("0", "1", "ab", "a", "b"), give("1.5", "1", "ab", "a", "b"), give("3", "NaN", "ab", "a", "b"),
		give("3", "1", "a", "a", "b"), give("3", "1", "AB", "a", "b"), give("3", "1", "ab", "a", "a"),
	} {
		refused(t, bad, chattransport.ErrBadAnswer) // and it still waits
	}
	if err := give(" 3 ", "1.5", "ab", "a", "b"); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, a.answered(t, "f3"), `{"action":"accept","content":{"sure":false,"n":3,"x":1.5,"name":"ab","pick":["a","b"]}}`)

	// OpenCode settles a question elsewhere, and the owner stops a turn.
	o = ask("f4", twoQuestions)
	p.write(object{"method": "$/cancel_request", "params": object{"requestId": "f4"}})
	if w := next(t, s); w.Withdrawn != o.Ask.ID {
		t.Fatalf("%+v", w)
	}
	sameJSON(t, a.answered(t, "f4"), `{"action":"cancel"}`)
	ask("f5", twoQuestions)
	if err := s.Interrupt(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, a.answered(t, "f5"), `{"action":"cancel"}`)
}

func TestQuestionTurnedDown(t *testing.T) {
	a := syntheticOpenCode()
	s := openCodeTurn(t, a)
	a.current().form("f1", twoQuestions)
	o := next(t, s)
	if err := s.Decide(timeout(t, patience), *o.Ask, chattransport.Decision{}); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, a.answered(t, "f1"), `{"action":"decline"}`)
	a.current().finish(object{"stopReason": "cancelled"})
	expect(t, s, "t1 result You refused; the turn ended. (error)")
}

func TestFormsThatCannotBeShown(t *testing.T) {
	a := syntheticOpenCode()
	s := openCodeTurn(t, a)
	for id, properties := range map[string]string{
		"none": `{}`, "list": `[]`, "type": `{"a":{"type":"object"}}`, "words": `{"a":{"type":"array","items":{"type":"string"}}}`,
		"twice": `{"a":{"type":"string"},"a":{"type":"string"}}`, "blank": `{"a":{"type":"string","oneOf":[{"const":""}]}}`,
	} {
		a.current().form(id, properties)
		if got := a.answered(t, id); !strings.Contains(got, "form") && !strings.Contains(got, "of a field") && !strings.Contains(got, "no field") && !strings.Contains(got, "list") {
			t.Errorf("%s: %s", id, got)
		}
	}
	a.current().write(object{"id": "url", "method": "elicitation/create", "params": object{"mode": "url", "sessionId": "new-session", "url": "https://example.test"}})
	if got := a.answered(t, "url"); !strings.Contains(got, "only a form") {
		t.Error(got)
	}
	a.current().finish(object{"stopReason": "end_turn"})
	expect(t, s, "t1 result") // and none of them reached the owner
}

func TestOtherAgentsAskNoQuestions(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	expect(t, s, " session")
	a.current().form("f1", twoQuestions)
	if got := a.answered(t, "f1"); !strings.Contains(got, "unsupported method") {
		t.Fatal(got)
	}
	refused(t, s.Answer(timeout(t, patience), chattransport.PermissionAsk{ID: "x"}, nil), chattransport.ErrUnsupported)
	if c := s.Capabilities(); c.Questions || c.Steer {
		t.Fatalf("%+v", c)
	}
}

func TestOpenCodeRefusedPermission(t *testing.T) {
	a := syntheticOpenCode()
	s := openCodeTurn(t, a)
	answer := a.Ask("call-1")
	expect(t, s, `t1 tool_use call-1 Bash make check`)
	o := next(t, s)
	if err := s.Decide(timeout(t, patience), *o.Ask, chattransport.Decision{}); err != nil {
		t.Fatal(err)
	}
	if d := <-answer; d.Allow {
		t.Fatal("a no became a yes")
	}
	a.current().finish(object{"stopReason": "cancelled"})
	expect(t, s, "t1 result You refused; the turn ended. (error)")
}

func words(text string) object {
	return object{"sessionUpdate": "agent_message_chunk", "messageId": "c-" + text, "content": object{"type": "text", "text": text}}
}

func TestHelpers(t *testing.T) {
	a := syntheticOpenCode()
	s := openCodeTurn(t, a)
	p := a.current()
	helpers := func(state chattransport.HelperState, call string) {
		t.Helper()
		if o := next(t, s); o.Facts == nil || len(o.Facts.Helpers) != 1 || o.Facts.Helpers[0] != (chattransport.Helper{Name: "Find the tests", State: state, Call: call, Kind: chattransport.HelperAgent}) {
			t.Fatalf("%+v, want %s %q", o, state, call)
		}
	}
	p.update(object{"sessionUpdate": "tool_call", "toolCallId": "call-1", "name": "subagent", "kind": "think", "status": "in_progress", "rawInput": object{"agent": "explore"}})
	if o := next(t, s); o.Call != "call-1" || o.Event.ToolName != "subagent" {
		t.Fatalf("%+v", o)
	}
	p.child("child", object{"type": "status", "status": "created"})
	helpers("", "")
	helpers(chattransport.HelperRunning, "")
	// It speaks before OpenCode names the call that made it.
	p.child("child", object{"type": "update", "update": words("early")})
	p.child("child", object{"type": "update", "update": thought})
	p.update(object{"sessionUpdate": "tool_call_update", "toolCallId": "call-1", "status": "completed", "rawOutput": object{"metadata": object{"sessionID": "child", "status": "running"}}})
	expect(t, s, "t1 tool_result call-1")
	if o := expect(t, s, "t1 text c-early early"); o.Parent != "call-1" {
		t.Fatalf("%+v", o)
	}
	helpers(chattransport.HelperRunning, "call-1")

	// Both speak at the same time, and neither ends the other's text.
	p.update(words("own"))
	expect(t, s, "t1 text_delta c-own own")
	p.child("child", object{"type": "update", "update": words("its")})
	if o := next(t, s); o.Event.Kind != chattransport.EventThinking || o.Parent != "call-1" {
		t.Fatalf("%+v", o.Event)
	}
	if o := expect(t, s, "t1 text_delta c-its its"); o.Parent != "call-1" {
		t.Fatalf("%+v", o)
	}
	// What it says about itself is not about the conversation.
	p.child("child", object{"type": "update", "update": object{"sessionUpdate": "session_info_update", "title": "not this"}})
	p.child("child", object{"type": "update", "update": object{"sessionUpdate": "tool_call", "toolCallId": "child:call-9", "name": "read", "rawInput": object{"filePath": "a"}}})
	if o := expect(t, s, "t1 text c-its its"); o.Parent != "call-1" {
		t.Fatalf("%+v", o)
	}
	if o := next(t, s); o.Event.Kind != chattransport.EventToolUse || o.Call != "child:call-9" || o.Parent != "call-1" {
		t.Fatalf("%+v", o)
	}
	answer := p.ask(object{"toolCallId": "child:call-9", "_meta": object{"opencode/child-session": object{"id": "child", "title": "Find the tests"}}}, onceOptions)
	o := next(t, s)
	if o.Ask == nil || o.Parent != "call-1" || o.Call != "child:call-9" {
		t.Fatalf("%+v", o)
	}
	if err := s.Decide(timeout(t, patience), *o.Ask, chattransport.Decision{}); err != nil || (<-answer).Allow {
		t.Fatal(err)
	}
	p.finish(object{"stopReason": "end_turn"})
	// A no to a helper is not the end of the turn, so no line is added.
	if o := expect(t, s, "t1 text c-own own"); o.Parent != "" {
		t.Fatalf("%+v", o)
	}
	expect(t, s, "t1 result")

	// It goes on in the background after the turn.
	p.child("child", object{"type": "update", "update": words("late")})
	if o := expect(t, s, " text_delta c-late late"); o.Parent != "call-1" {
		t.Fatalf("%+v", o)
	}
	p.child("child", object{"type": "status", "status": "interrupted"})
	expect(t, s, " text c-late late")
	helpers(chattransport.HelperFailed, "call-1")

	// The owner's next message goes on with it in another call.
	send(t, s, "t2")
	p.update(object{"sessionUpdate": "tool_call", "toolCallId": "call-2", "name": "subagent", "rawInput": object{"sessionID": "child"}})
	skipFacts(t, s)
	helpers(chattransport.HelperFailed, "call-2")
	for _, bad := range []object{{"rootSessionId": "other"}, {"childSessionId": ""}, {"childSessionId": "new-session"}} {
		bad["type"], bad["status"] = "status", "running"
		p.child("child", bad)
	}
	p.finish(object{"stopReason": "end_turn"})
	expect(t, s, "t2 result")
}

// TestMarkedHelpers reads the form that OpenCode uses when it does not know the
// request for more: marked updates of the conversation.
func TestMarkedHelpers(t *testing.T) {
	a := syntheticOpenCode()
	s := New(Options{Name: "OpenCode", Helpers: &Helpers{Mark: openCodeChild, Made: openCodeMade}}, chattransport.DriverOptions{Runner: a})
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Start(timeout(t, patience), launch()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(a.params(t, "initialize"), "_meta") {
		t.Fatal("it asked for more")
	}
	next(t, s)
	next(t, s)
	send(t, s, "t1")
	p := a.current()
	p.update(object{"sessionUpdate": "tool_call", "toolCallId": "call-1", "name": "subagent"})
	said := words("found")
	said["_meta"] = object{"opencode/child-session": object{"id": "child", "parentID": "new-session", "depth": 1}}
	p.update(said)
	p.update(object{"sessionUpdate": "tool_call_update", "toolCallId": "call-1", "status": "completed", "rawOutput": object{"metadata": object{"sessionID": "child"}}})
	p.update(words("done"))
	p.end()
	var its, own string
	for {
		o := next(t, s)
		if o.Event.Kind == chattransport.EventText && o.Parent == "call-1" {
			its += o.Event.Text
		} else if o.Event.Kind == chattransport.EventText {
			own += o.Event.Text
		}
		if o.Event.Kind == chattransport.EventExit {
			break
		}
	}
	if its != "found" || own != "done" {
		t.Fatalf("its %q, own %q", its, own)
	}
}

func TestFormFormats(t *testing.T) {
	a := syntheticOpenCode()
	s := openCodeTurn(t, a)
	for i, c := range []struct{ format, bad, good string }{
		{"email", "Somebody <a@example.com>", "a@example.com"},
		{"uri", "example.com", "https://example.com/x"},
		{"date", "31.1.2026", "2026-01-31"},
		{"date-time", "2026-01-31", "2026-01-31T09:30:00Z"},
		{"something-new", "", "anything"},
	} {
		id := fmt.Sprintf("f%d", i)
		a.current().form(id, fmt.Sprintf(`{"x":{"type":"string","format":%q}}`, c.format))
		o := next(t, s)
		give := func(v string) error {
			return s.Answer(timeout(t, patience), *o.Ask, []chattransport.Answer{{Question: "x", Values: []string{v}}})
		}
		if c.bad != "" {
			refused(t, give(c.bad), chattransport.ErrBadAnswer) // and it still waits
		}
		if err := give(c.good); err != nil {
			t.Fatalf("%s: %v", c.format, err)
		}
		sameJSON(t, a.answered(t, id), fmt.Sprintf(`{"action":"accept","content":{"x":%q}}`, c.good))
	}
}

func TestOpenCodeSaysThatItShortened(t *testing.T) {
	a := syntheticOpenCode()
	s := openCodeTurn(t, a)
	mark := func(fields object) {
		a.current().update(object{"sessionUpdate": "session_info_update", "_meta": object{"opencode/compaction": fields}})
	}
	mark(object{"status": "started", "messageId": "m", "reason": "auto"})
	mark(object{"status": "completed", "messageId": "m", "reason": "auto"})
	if o := next(t, s); o.Turn != "t1" || o.Event.Text != "OpenCode shortened the conversation" || o.Event.Note != chattransport.NoteCompacted || o.Event.IsError {
		t.Fatalf("%+v", o.Event)
	}
	mark(object{"status": "failed", "messageId": "m", "reason": "auto", "error": object{"type": "x", "message": "no room"}})
	if o := next(t, s); o.Event.Text != "OpenCode could not shorten the conversation: no room" || o.Event.Note != chattransport.NoteWarning {
		t.Fatalf("%+v", o.Event)
	}
}
