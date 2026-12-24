//go:build governed

package codexrpc_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/codexrpc"
)

func add(path string) object {
	return object{"path": path, "kind": object{"type": "add"}, "diff": "+x"}
}

// nextAsk skips to the next request.
func nextAsk(t *testing.T, d *codexrpc.Session) chattransport.Observation {
	t.Helper()
	for {
		if o := observe(t, d); o.Ask != nil {
			return o
		}
	}
}

func reply(t *testing.T, answer <-chan json.RawMessage) string {
	t.Helper()
	select {
	case raw := <-answer:
		return string(raw)
	case <-time.After(patience):
		t.Fatal("Codex got no answer")
	}
	return ""
}

func unanswered(t *testing.T, answer <-chan json.RawMessage) {
	t.Helper()
	select {
	case raw := <-answer:
		t.Fatalf("Codex got an answer nobody gave: %s", raw)
	case <-time.After(50 * time.Millisecond):
	}
}

func fieldsOf(t *testing.T, ask *chattransport.PermissionAsk) object {
	t.Helper()
	var fields object
	if err := json.Unmarshal(ask.Input, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

// What each request says on its card, and the exact answers: always for this
// one time only.
func TestApprovalCards(t *testing.T) {
	const accept, decline = `{"decision":"accept"}`, `{"decision":"decline"}`
	profile := object{"network": object{"enabled": true}}
	for name, tc := range map[string]struct {
		before        []object // item/started
		method        string
		params        object
		tool, summary string
		field, value  string // a field that Input must have; "-" for one it must not
		yes, no       string
	}{
		"command": {nil, askCommand, object{"itemId": "i", "command": "make check"},
			"shell", "make check", "command", "make check", accept, decline},
		"command named only by its item": {[]object{{"type": "commandExecution", "id": "i", "command": "make check"}}, askCommand, object{"itemId": "i", "command": nil},
			"shell", "make check", "command", "make check", accept, decline},
		"command without a name": {nil, askCommand, object{"itemId": "i"},
			"unnamed command", "a command that Codex did not name", "command", "-", accept, decline},
		// Neither may pass for the plain command.
		"network": {nil, askCommand, object{"itemId": "i", "command": "curl x", "networkApprovalContext": object{"host": "example.org", "protocol": "https"}},
			"network access", "connect to example.org (https) for: curl x", "command", "-", accept, decline},
		"command with more permissions": {nil, askCommand, object{"itemId": "i", "command": "make check", "additionalPermissions": profile},
			"command with more permissions", `with more permissions {"network":{"enabled":true}}: make check`, "command", "-", accept, decline},
		"terminal input": {nil, askCommand, object{"itemId": "i", "command": "sudo x", "kind": "writeStdin"},
			"terminal input", "type into a running command: sudo x", "command", "-", accept, decline},
		"unknown kind": {nil, askCommand, object{"itemId": "i", "command": "x", "kind": "humanCommand"},
			"codex humanCommand", "x", "command", "-", accept, decline},
		"one file": {[]object{{"type": "fileChange", "id": "i", "changes": []object{add("/project/a.go")}}}, askFiles, object{"itemId": "i"},
			"apply_patch", "add /project/a.go", "file_path", "/project/a.go", accept, decline},
		"moved file": {[]object{{"type": "fileChange", "id": "i", "changes": []object{{"path": "a", "kind": object{"type": "update", "move_path": "/etc/b"}}}}}, askFiles, object{"itemId": "i"},
			"apply_patch", "update a and move it to /etc/b", "file_path", "-", accept, decline},
		"two files": {[]object{{"type": "fileChange", "id": "i", "changes": []object{add("a"), add("/etc/b")}}}, askFiles, object{"itemId": "i"},
			"apply_patch", "2 files: add a, add /etc/b", "file_path", "-", accept, decline},
		"whole folder": {[]object{{"type": "fileChange", "id": "i", "changes": []object{add("a")}}}, askFiles, object{"itemId": "i", "grantRoot": "/data"},
			"apply_patch", "write anywhere under /data until the session ends; add a", "file_path", "-", accept, decline},
		"unknown files": {nil, askFiles, object{"itemId": "i"},
			"apply_patch", "file changes that Codex did not list", "description", "file changes that Codex did not list", accept, decline},
		"permissions": {nil, askPermissions, object{"itemId": "i", "permissions": profile},
			"more permissions", `until this turn ends: {"network":{"enabled":true}}`, "command", "-",
			`{"permissions":{"network":{"enabled":true}},"scope":"turn"}`, `{"permissions":{},"scope":"turn"}`},
		"tool server": {nil, askServer, object{"serverName": "files", "mode": "form", "message": "Allow it?", "requestedSchema": object{"type": "object", "properties": object{}}},
			"tool server files", "Allow it?", "description", "Allow it?",
			`{"action":"accept","content":{}}`, `{"action":"decline"}`},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCodex()
			d := startTurn(t, c)
			p := c.current()
			for _, allow := range []bool{true, false} {
				for _, item := range tc.before {
					p.event("item/started", object{"item": item})
				}
				answer := p.ask(tc.method, tc.params)
				o := nextAsk(t, d)
				if o.Turn != "one" || o.Ask.Provider != "codex" || o.Ask.ToolName != tc.tool || o.Ask.Summary != tc.summary {
					t.Fatalf("got %+v %+v", o, o.Ask)
				}
				if call, _ := tc.params["itemId"].(string); o.Call != call {
					t.Fatalf("call %q", o.Call)
				}
				fields := fieldsOf(t, o.Ask)
				switch value, ok := fields[tc.field].(string); {
				case tc.value == "-" && ok, tc.value != "-" && value != tc.value:
					t.Fatalf("%s is %q in %s", tc.field, value, o.Ask.Input)
				}
				if whole, ok := fields["request"].(object); !ok || whole["threadId"] != "new-thread" {
					t.Fatalf("the card does not have the whole request: %s", o.Ask.Input)
				}
				unanswered(t, answer)
				if err := d.Decide(testContext(t), *o.Ask, chattransport.Decision{Allow: allow, Message: "because"}); err != nil {
					t.Fatal(err)
				}
				want := tc.no
				if allow {
					want = tc.yes
				}
				if got := reply(t, answer); got != want {
					t.Fatalf("allow=%v: Codex got %s, want %s", allow, got, want)
				}
			}
		})
	}
}

// The request itself names no file. The card has what Codex announced last,
// also when everything comes in one go.
func TestApprovalListsTheLatestChanges(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	p := c.current()
	p.event("item/started", object{"item": object{"type": "fileChange", "id": "f", "changes": []object{add("a")}}})
	p.event("item/fileChange/patchUpdated", object{"itemId": "f", "changes": []object{add("a"), add("b")}})
	p.ask(askFiles, object{"itemId": "f"})
	expect(t, d, "one tool_use | f | apply_patch | add a", "one ask f [apply_patch] 2 files: add a, add b")
}

// A sub-agent is no part of the conversation, but Codex waits for the owner's
// answer to it, and the card has to say what it wants.
func TestApprovalOfASubAgent(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	p := c.current()
	p.event("item/started", object{"item": object{"type": "fileChange", "id": "f", "changes": []object{add("mine")}}})
	p.event("item/started", object{"threadId": "sub", "turnId": "s", "item": object{"type": "fileChange", "id": "f", "changes": []object{add("theirs")}}})
	answer := p.ask(askFiles, object{"threadId": "sub", "turnId": "s", "itemId": "f"})
	expect(t, d, "one tool_use | f | apply_patch | add mine")
	o := observe(t, d)
	if show(o) != "one ask f [apply_patch] add theirs" {
		t.Fatalf("got %s", show(o))
	}
	p.complete("completed", nil) // it outlives the turn
	expect(t, d, "one result | new-thread")
	if err := d.Decide(testContext(t), *o.Ask, chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if got := reply(t, answer); got != `{"decision":"accept"}` {
		t.Fatalf("got %s", got)
	}
}

// A question that needs more than a yes is not put as one.
func TestApprovalThatNeedsAForm(t *testing.T) {
	for name, params := range map[string]object{
		"form": {"mode": "form", "requestedSchema": object{"type": "object", "properties": object{"token": object{"type": "object"}}}},
		"link": {"mode": "url", "url": "https://example.org"},
		"new":  {"mode": "openai/form", "requestedSchema": object{}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCodex()
			d := startTurn(t, c)
			params["serverName"], params["message"] = "files", "Your token?"
			answer := c.current().ask(askServer, params)
			expect(t, d, "one error | The tool server files asked a question that Marshal cannot show, so it got no answer: Your token? | error")
			if got := reply(t, answer); got != `{"action":"cancel"}` {
				t.Fatalf("got %s", got)
			}
		})
	}
}

// A form of a tool server is asked like any other question.
func TestFormOfAToolServer(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	answer := c.current().ask(askServer, object{"serverName": "files", "message": "Where to?", "mode": "form", "requestedSchema": object{
		"type": "object", "required": []string{"mail"}, "properties": object{
			"mail":  object{"type": "string", "format": "email", "title": "Address"},
			"place": object{"type": "string", "enum": []string{"a", "b"}, "enumNames": []string{"Here", "There"}},
		}}})
	expect(t, d) // nothing but facts before it
	o := observe(t, d)
	for o.Ask == nil {
		o = observe(t, d)
	}
	if o.Ask.ToolName != "tool server files" || o.Ask.Summary != "Where to?" || len(o.Questions) != 2 || o.Questions[1].Options[0].Label != "Here" {
		t.Fatalf("%+v %+v", o.Ask, o.Questions)
	}
	give := func(mail string) error {
		return d.Answer(testContext(t), *o.Ask, []chattransport.Answer{{Question: "mail", Values: []string{mail}}, {Question: "place", Values: []string{"There"}}})
	}
	wantRefused(t, d.Decide(testContext(t), *o.Ask, chattransport.Decision{Allow: true}), chattransport.ErrBadAnswer)
	wantRefused(t, give("nobody"), chattransport.ErrBadAnswer) // and it still waits
	if err := give("a@example.com"); err != nil {
		t.Fatal(err)
	}
	if got := reply(t, answer); got != `{"action":"accept","content":{"mail":"a@example.com","place":"b"}}` {
		t.Fatalf("got %s", got)
	}
}

func ask(t *testing.T, p *codexProcess, questions ...object) <-chan json.RawMessage {
	t.Helper()
	return p.ask(askQuestions, object{"itemId": "q", "isBlocking": true, "questions": questions})
}

var (
	colour = object{"id": "colour", "header": "Colour", "question": "Which colour?", "isOther": true,
		"options": []object{{"label": "Red", "description": "warm"}, {"label": "Blue", "description": "cold"}}}
	token = object{"id": "token", "header": "Token", "question": "Your token?", "isSecret": true, "options": nil}
	fixed = object{"id": "fixed", "header": "", "question": "Go on?", "options": []object{{"label": "Yes"}}}
)

func TestQuestionIsAnswered(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	answer := ask(t, c.current(), colour, token, fixed)
	o := nextAsk(t, d)
	if show(o) != "one ask q [question] 3 questions: Which colour?" {
		t.Fatalf("got %s", show(o))
	}
	want := []chattransport.Question{
		{ID: "colour", Header: "Colour", Text: "Which colour?", FreeText: true, Options: []chattransport.QuestionOption{{Label: "Red", Description: "warm"}, {Label: "Blue", Description: "cold"}}},
		{ID: "token", Header: "Token", Text: "Your token?", FreeText: true, Secret: true},
		{ID: "fixed", Text: "Go on?", Options: []chattransport.QuestionOption{{Label: "Yes"}}},
	}
	if !reflect.DeepEqual(o.Questions, want) {
		t.Fatalf("got %+v", o.Questions)
	}
	fits := []chattransport.Answer{{Question: "fixed", Values: []string{"Yes"}}, {Question: "token", Values: []string{" abc "}}, {Question: "colour", Values: []string{"Blue"}}}
	bad := slices.Clone(fits)
	bad[0].Values = []string{"No"}
	// What does not answer the questions leaves them waiting.
	wantRefused(t, d.Decide(testContext(t), *o.Ask, chattransport.Decision{Allow: true}), chattransport.ErrBadAnswer)
	wantRefused(t, d.Answer(testContext(t), *o.Ask, bad), chattransport.ErrBadAnswer)
	unanswered(t, answer)
	if err := chattransport.AnswerQuestions(testContext(t), d, *o.Ask, fits); err != nil {
		t.Fatal(err)
	}
	if got := reply(t, answer); got != `{"answers":{"colour":{"answers":["Blue"]},"fixed":{"answers":["Yes"]},"token":{"answers":["user_note: abc"]}}}` {
		t.Fatalf("got %s", got)
	}
	wantRefused(t, d.Answer(testContext(t), *o.Ask, fits), chattransport.ErrNotPending)
}

func TestQuestionIsTurnedDown(t *testing.T) {
	const nothing = `{"answers":{}}`
	c := newCodex()
	d := startTurn(t, c)
	answer := ask(t, c.current(), colour)
	if err := d.Decide(testContext(t), *nextAsk(t, d).Ask, chattransport.Decision{}); err != nil {
		t.Fatal(err)
	}
	if got := reply(t, answer); got != nothing {
		t.Fatalf("got %s", got)
	}
	// The owner's interrupt turns it down too.
	answer = ask(t, c.current(), colour)
	open := *nextAsk(t, d).Ask
	if err := d.Interrupt(testContext(t), "one"); err != nil {
		t.Fatal(err)
	}
	if got := reply(t, answer); got != nothing {
		t.Fatalf("got %s", got)
	}
	wantRefused(t, d.Answer(testContext(t), open, []chattransport.Answer{{Question: "colour", Values: []string{"Red"}}}), chattransport.ErrNotPending)
}

func TestQuestionLeftOpen(t *testing.T) {
	red := []chattransport.Answer{{Question: "colour", Values: []string{"Red"}}}
	c := newCodex()
	d := startTurn(t, c)
	p := c.current()
	ask(t, p, colour)
	taken := *nextAsk(t, d).Ask
	p.write(object{"method": "serverRequest/resolved", "params": object{"threadId": "new-thread", "requestId": "ask-1"}})
	expect(t, d, "one ask_withdrawn")
	wantRefused(t, d.Answer(testContext(t), taken, red), chattransport.ErrNotPending)
	ask(t, p, colour)
	open := *nextAsk(t, d).Ask
	p.end()
	expect(t, d, "one exit | Codex exited before completing message one: exit status 1 | error")
	if err := d.Answer(testContext(t), open, red); !errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("got %v", err)
	}
}

func TestQuestionThatCannotBeRead(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	for name, questions := range map[string][]object{
		"none": {}, "no name": {{"question": "What?"}}, "no text": {{"id": "a", "question": " "}}, "twice": {fixed, fixed},
	} {
		answer := ask(t, c.current(), questions...)
		expect(t, d, " error | Codex asked a question that Marshal cannot read, so it got no answer | error")
		if got := reply(t, answer); !strings.Contains(got, "-32602") {
			t.Fatalf("%s: got %s", name, got)
		}
	}
}

func TestApprovalThatCannotBeRead(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	for method, params := range map[string]object{
		askCommand:     {"itemId": 5},
		askFiles:       {},
		askPermissions: {"itemId": "i"},
	} {
		answer := c.current().ask(method, params)
		expect(t, d, " error | Codex asked for an approval that Marshal cannot read, so it was not given | error")
		if got := reply(t, answer); !strings.Contains(got, "-32602") {
			t.Fatalf("got %s", got)
		}
	}
}

// After the owner's interrupt nothing of the turn can be allowed any more.
func TestApprovalAfterTheInterrupt(t *testing.T) {
	c := newCodex()
	release := make(chan object)
	c.hold["turn/interrupt"] = release
	d := startTurn(t, c)
	p := c.current()
	first := p.ask(askCommand, object{"itemId": "i", "command": "make"})
	ask := *nextAsk(t, d).Ask
	done := make(chan error, 1)
	go func() { done <- d.Interrupt(testContext(t), "one") }()
	eventually(t, "turn/interrupt", func() bool { return len(c.sent("turn/interrupt")) == 1 })
	wantRefused(t, d.Decide(testContext(t), ask, chattransport.Decision{Allow: true}), chattransport.ErrNotPending)
	second := p.ask(askCommand, object{"itemId": "j", "command": "make"})
	if got := reply(t, second); got != `{"decision":"cancel"}` {
		t.Fatalf("got %s", got)
	}
	unanswered(t, first)
	release <- object{"result": object{}}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := reply(t, first); got != `{"decision":"cancel"}` {
		t.Fatalf("got %s", got)
	}
	p.complete("interrupted", nil)
	expect(t, d, "one ask_withdrawn", "one result | new-thread | interrupted | error")
}

// The same when both come at once: whatever wins, no yes follows the interrupt
// on the wire.
func TestApprovalRacesTheInterrupt(t *testing.T) {
	before, refused := 0, 0
	for range 300 {
		c := newCodex()
		d := startTurn(t, c)
		c.current().ask(askCommand, object{"itemId": "i", "command": "make"})
		ask := *nextAsk(t, d).Ask
		ctx := testContext(t)
		begin := make(chan struct{})
		decided, stopped := make(chan error, 1), make(chan error, 1)
		go func() { <-begin; decided <- d.Decide(ctx, ask, chattransport.Decision{Allow: true}) }()
		go func() { <-begin; stopped <- d.Interrupt(ctx, "one") }()
		close(begin)
		err := <-decided
		if stopErr := <-stopped; stopErr != nil {
			t.Fatal(stopErr)
		}
		interrupted, allowed := false, false
		c.mu.Lock()
		for _, m := range c.wire {
			if m.Method == "turn/interrupt" {
				interrupted = true
			}
			if string(m.Result) == `{"decision":"accept"}` {
				allowed = true
				if interrupted {
					t.Error("a yes followed the interrupt")
				}
			}
		}
		c.mu.Unlock()
		if allowed != (err == nil) {
			t.Fatalf("the yes was sent: %v, but Decide said %v", allowed, err)
		}
		if err == nil {
			before++
		} else {
			wantRefused(t, err, chattransport.ErrNotPending)
			refused++
		}
		_ = d.Close()
	}
	t.Logf("%d answers came first, %d were refused", before, refused)
}

// An answer that never left can be given again. It is not lost and not doubled.
func TestApprovalAnswerThatDidNotLeave(t *testing.T) {
	c := newCodex()
	c.block = make(chan struct{})
	d := startTurn(t, c)
	answer := c.current().ask(askCommand, object{"itemId": "i", "command": "make"})
	ask := *nextAsk(t, d).Ask
	ctx := testContext(t)
	steered := make(chan error, 1)
	go func() { steered <- d.Send(ctx, text("more"), chattransport.Delivery{Steer: "one"}) }()
	<-c.blocked // from here on Codex reads nothing
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	wantRefused(t, d.Decide(short, ask, chattransport.Decision{Allow: true}), context.DeadlineExceeded)
	close(c.block)
	if err := <-steered; err != nil {
		t.Fatal(err)
	}
	unanswered(t, answer)
	if err := d.Decide(ctx, ask, chattransport.Decision{}); err != nil {
		t.Fatal(err)
	}
	if got := reply(t, answer); got != `{"decision":"decline"}` {
		t.Fatalf("got %s", got)
	}
}

// Codex settles a request by itself, or ends the turn that asked.
func TestApprovalIsWithdrawn(t *testing.T) {
	c := newCodex()
	d := startTurn(t, c)
	p := c.current()
	p.ask(askCommand, object{"itemId": "i", "command": "make"}) // "ask-1"
	first := *nextAsk(t, d).Ask
	p.ask(askCommand, object{"itemId": "j", "command": "make"})
	second := *nextAsk(t, d).Ask
	p.write(object{"method": "serverRequest/resolved", "params": object{"threadId": "new-thread", "requestId": "ask-1"}})
	p.say("on")
	gone := observe(t, d)
	if show(gone) != "one ask_withdrawn" || gone.Withdrawn != first.ID {
		t.Fatalf("got %s of %q, want the end of %q", show(gone), gone.Withdrawn, first.ID)
	}
	expect(t, d, "one text_delta | codex-turn-1:message-1 | on")
	yes := chattransport.Decision{Allow: true}
	wantRefused(t, d.Decide(testContext(t), first, yes), chattransport.ErrNotPending)
	p.complete("completed", nil)
	expect(t, d, "one text | codex-turn-1:message-1 | on")
	if gone = observe(t, d); show(gone) != "one ask_withdrawn" || gone.Withdrawn != second.ID {
		t.Fatalf("got %s of %q, want the end of %q", show(gone), gone.Withdrawn, second.ID)
	}
	expect(t, d, "one result | new-thread")
	wantRefused(t, d.Decide(testContext(t), second, yes), chattransport.ErrNotPending)
}

// Questions this driver does not answer get an error, so Codex does not wait.
func TestOtherQuestionsAreRefused(t *testing.T) {
	c := newCodex()
	startTurn(t, c)
	for _, method := range []string{"item/tool/call", "account/chatgptAuthTokens/refresh", "execCommandApproval"} {
		if got := reply(t, c.current().ask(method, object{"itemId": "i"})); !strings.Contains(got, "-32601") {
			t.Fatalf("%s got %s", method, got)
		}
	}
}
