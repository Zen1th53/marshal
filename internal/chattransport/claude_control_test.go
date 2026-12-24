//go:build governed

package chattransport_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/usage"
)

// Every line below that is not from a recorded_* file was written by hand.

const syntheticGreeting = `{"commands":[{"name":"compact","description":"Shorten the conversation"},{"name":"doctor","description":"Check"},{"name":"release-notes","description":"A skill"}],
 "models":[{"value":"default","resolvedModel":"model-large-9","displayName":"Default","supportedEffortLevels":["low","high"],"supportsAutoMode":true},
  {"value":"large","resolvedModel":"model-large-9","displayName":"Large 9","supportedEffortLevels":["low","high"],"supportsAutoMode":true},
  {"value":"small","resolvedModel":"model-small-9","displayName":"Small 9","supportsAutoMode":false}],
 "account":{"email":"somebody@example.com","organization":"Secret Org","subscriptionType":"Claude Team","tokenSource":"secret-source"},
 "claude_code_version":"2.1.354","current_permission_mode":"default"}`

func say(r *scriptedClaude, lines ...string) {
	p := r.current()
	go func() {
		for _, l := range lines {
			_, _ = io.WriteString(p.in, strings.ReplaceAll(l, "\n", " ")+"\n")
		}
	}()
}

// next reads the stream up to the first observation that matches.
func next(t *testing.T, r *scriptedClaude, match func(chattransport.Observation) bool) chattransport.Observation {
	t.Helper()
	for {
		if o := observe(t, r.driver); match(o) {
			return o
		}
	}
}

func isKind(k chattransport.EventKind) func(chattransport.Observation) bool {
	return func(o chattransport.Observation) bool { return o.Event != nil && o.Event.Kind == k }
}

func nextFacts(t *testing.T, r *scriptedClaude) chattransport.Facts {
	t.Helper()
	return *next(t, r, isKind(chattransport.EventFacts)).Facts
}

func send(t *testing.T, r *scriptedClaude, id string) {
	t.Helper()
	if err := r.driver.Send(context.Background(), turn(id), chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
}

func pick(r *scriptedClaude, o chattransport.Option, value string) error {
	return chattransport.Configure(context.Background(), r.driver, chattransport.Choice{Option: o, Value: value})
}

// greeted is a started session that knows the synthetic lists.
func greeted(t *testing.T) (*scriptedClaude, chattransport.Facts) {
	t.Helper()
	r := startScripted(t)
	r.request("initialize").answer(strings.ReplaceAll(syntheticGreeting, "\n", " "))
	return r, nextFacts(t, r)
}

func modes(f chattransport.Facts) (ids []string) {
	for _, m := range f.Mode.List {
		ids = append(ids, m.ID)
	}
	return ids
}

func TestClaudeSessionFacts(t *testing.T) {
	r, f := greeted(t)
	if f.CLIVersion != "2.1.354" || f.Plan != "Team" || f.SignIn != chattransport.SignedIn || !strings.HasSuffix(f.Account, "@example.com") {
		t.Fatalf("identity %+v", f)
	}
	if text := fmt.Sprintf("%+v", f); strings.Contains(text, "somebody") || strings.Contains(text, "Secret") || strings.Contains(text, "secret") {
		t.Fatalf("private data in %s", text)
	}
	// Claude has not said yet which are skills. "doctor" needs its own screen.
	if !slices.Equal(f.Commands, []chattransport.ProviderCommand{{Name: "compact", Description: "Shorten the conversation"}, {Name: "release-notes", Description: "A skill"}}) {
		t.Fatalf("commands before the first turn %+v", f.Commands)
	}
	if len(f.Model.List) != 3 || f.Model.Current != "" || f.Level.List != nil || f.Context.Used != nil {
		t.Fatalf("before the first turn %+v", f)
	}
	r.request("get_context_usage").answer(`{"totalTokens":0,"rawMaxTokens":1000}`)
	if f = nextFacts(t, r); f.Context.Used == nil || *f.Context.Used != 0 || *f.Context.Size != 1000 || f.Context.At.IsZero() {
		t.Fatalf("context %+v", f.Context)
	}
	say(r, `{"type":"system","subtype":"init","session_id":"s","model":"model-large-9","permissionMode":"plan","claude_code_version":"2.1.354",
	 "slash_commands":["compact","doctor","release-notes","__internal","fresh"],"terminal_slash_commands":["doctor"],"skills":["release-notes"],
	 "mcp_servers":[{"name":"a","status":"connected"},{"name":"b","status":"failed"},{"name":"c","status":"needs-auth"}]}`)
	f = nextFacts(t, r)
	want := []chattransport.ProviderCommand{
		{Name: "compact", Description: "Shorten the conversation", Kind: chattransport.CommandProvider},
		{Name: "release-notes", Description: "A skill", Kind: chattransport.CommandSkill},
		{Name: "fresh", Kind: chattransport.CommandProvider},
	}
	if !slices.Equal(f.Commands, want) {
		t.Fatalf("commands %+v", f.Commands)
	}
	if f.Model.Current != "large" || f.Model.ChosenBy != chattransport.ChosenByDefault || !slices.Equal(f.Level.List, []string{"low", "high"}) || f.Level.Current != "" {
		t.Fatalf("model %+v %+v", f.Model, f.Level)
	}
	if f.Mode.Current != "plan" || !slices.Equal(modes(f), []string{"default", "acceptEdits", "plan", "auto", "dontAsk"}) {
		t.Fatalf("mode %+v", f.Mode)
	}
	if !slices.Equal(f.Servers, []chattransport.ToolServer{{Name: "a", State: chattransport.ServerConnected}, {Name: "b", State: chattransport.ServerFailed}, {Name: "c"}}) {
		t.Fatalf("servers %+v", f.Servers)
	}
	if !r.driver.Capabilities().Compact {
		t.Fatal("compact is a command, but not a capability")
	}
}

func TestClaudeSessionSignedOut(t *testing.T) {
	r := startScripted(t)
	r.request("initialize").answer(`{"account":{"tokenSource":"none","apiProvider":"firstParty"},"claude_code_version":"2.1.354"}`)
	if f := nextFacts(t, r); f.SignIn != chattransport.SignedOut || f.Account != "" || f.Plan != "" {
		t.Fatalf("%+v", f)
	}
}

func TestClaudeSessionChoices(t *testing.T) {
	r, _ := greeted(t)
	var asked []scriptedRequest
	r.mu.Lock()
	r.answers = func(q scriptedRequest) (string, bool) {
		asked = append(asked, q)
		return map[string]string{"set_model": `{"model":"model-large-9"}`, "apply_flag_settings": "null", "set_permission_mode": `{"mode":"plan"}`}[q.Kind], q.Kind != "get_context_usage"
	}
	r.mu.Unlock()
	if err := pick(r, chattransport.OptionLevel, "high"); !errors.Is(err, chattransport.ErrNotOffered) {
		t.Fatalf("a level without a model: %v", err)
	}
	if err := pick(r, chattransport.OptionModel, "default"); err != nil {
		t.Fatal(err)
	}
	if f := nextFacts(t, r); f.Model.Current != "default" || f.Model.ChosenBy != chattransport.ChosenByOwner {
		t.Fatalf("the pick is not kept apart from its twin: %+v", f.Model)
	}
	if err := pick(r, chattransport.OptionLevel, "high"); err != nil {
		t.Fatal(err)
	}
	if f := nextFacts(t, r); f.Level.Current != "high" {
		t.Fatalf("level %+v", f.Level)
	}
	if err := pick(r, chattransport.OptionMode, "plan"); err != nil {
		t.Fatal(err)
	}
	if f := nextFacts(t, r); f.Mode.Current != "plan" {
		t.Fatalf("mode %+v", f.Mode)
	}
	r.mu.Lock()
	bodies := map[string]any{}
	for _, q := range asked {
		bodies[q.Kind] = q.Body
	}
	r.mu.Unlock()
	for kind, want := range map[string]map[string]any{
		"set_model":           {"subtype": "set_model", "model": "default"},
		"apply_flag_settings": {"subtype": "apply_flag_settings", "settings": map[string]any{"effortLevel": "high"}},
		"set_permission_mode": {"subtype": "set_permission_mode", "mode": "plan"},
	} {
		if !reflect.DeepEqual(bodies[kind], any(want)) {
			t.Fatalf("%s: %v", kind, bodies[kind])
		}
	}
	// Claude changes the model by itself: the pick is over, and so is a level
	// that the new model does not have.
	say(r, modelLine("model-small-9"))
	if f := nextFacts(t, r); f.Model.Current != "small" || f.Model.ChosenBy != chattransport.ChosenUnknown || f.Level.Current != "" || f.Level.List == nil || len(f.Level.List) != 0 {
		t.Fatalf("after the change %+v %+v", f.Model, f.Level)
	}
}

// A refusal, or a version that does not know a request, takes away one function
// and nothing else.
func TestClaudeSessionLosesOnlyTheUnknownFunction(t *testing.T) {
	r, _ := greeted(t)
	r.mu.Lock()
	r.answers = func(scriptedRequest) (string, bool) { return "", false }
	r.mu.Unlock()
	choose := func(o chattransport.Option, value, kind, answer string) error {
		done := make(chan error, 1)
		go func() { done <- pick(r, o, value) }()
		r.request(kind).refuse(answer)
		return <-done
	}
	err := choose(chattransport.OptionModel, "small", "set_model", "This model is not available")
	if !errors.Is(err, chattransport.ErrRefused) || errors.Is(err, chattransport.ErrUnsupported) {
		t.Fatalf("refused model: %v", err)
	}
	err = choose(chattransport.OptionMode, "plan", "set_permission_mode", "Unsupported control request subtype: set_permission_mode")
	if !errors.Is(err, chattransport.ErrRefused) || !errors.Is(err, chattransport.ErrUnsupported) {
		t.Fatalf("unknown request: %v", err)
	}
	if f := nextFacts(t, r); f.Mode.List != nil || f.Mode.Current != "default" || len(f.Model.List) != 3 || f.Model.ChosenBy != chattransport.ChosenUnknown {
		t.Fatalf("after the refusals %+v %+v", f.Mode, f.Model)
	}
	if err := pick(r, chattransport.OptionMode, "plan"); !errors.Is(err, chattransport.ErrNotOffered) {
		t.Fatalf("the unknown function is still offered: %v", err)
	}
	send(t, r, "turn-1")
	done := make(chan error, 1)
	go func() { done <- r.driver.Interrupt(context.Background(), "turn-1") }()
	r.request("interrupt").refuse("Unknown control request")
	if err := <-done; !errors.Is(err, chattransport.ErrUnsupported) || r.driver.Capabilities().Interrupt {
		t.Fatalf("interrupt: %v", err)
	}
	r.Say("still here")
	r.Finish()
	if o := next(t, r, isKind(chattransport.EventResult)); o.Event.IsError || o.Turn != "turn-1" {
		t.Fatalf("result %+v", o.Event)
	}
}

// A version that never answers keeps the conversation working.
func TestClaudeSessionWithoutAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newScriptedClaude(t, 1)
		defer r.driver.Close()
		r.answers = func(scriptedRequest) (string, bool) { return "", false }
		if err := r.driver.Start(context.Background(), launchSession()); err != nil {
			t.Fatal(err)
		}
		send(t, r, "turn-1")
		say(r, `{"type":"system","subtype":"init","session_id":"s","model":"m","permissionMode":"default","claude_code_version":"2.0.1"}`)
		if f := *nextWithin(t, r, time.Minute, isKind(chattransport.EventFacts)).Facts; f.Model.Current != "m" || f.Model.List != nil || f.Mode.Current != "default" || f.SignIn != chattransport.SignInUnknown {
			t.Fatalf("facts %+v", f)
		}
		if err := pick(r, chattransport.OptionMode, "plan"); err == nil || errors.Is(err, chattransport.ErrRefused) {
			t.Fatalf("an answer that never came: %v", err)
		}
		if f := *nextWithin(t, r, time.Minute, isKind(chattransport.EventFacts)).Facts; f.Mode.List != nil || f.Mode.Current != "default" {
			t.Fatalf("mode %+v", f.Mode)
		}
		say(r, r.line(lineResult, "done"))
		if o := nextWithin(t, r, time.Minute, isKind(chattransport.EventResult)); o.Turn != "turn-1" || o.Event.IsError {
			t.Fatalf("result %+v", o.Event)
		}
	})
}

func nextWithin(t *testing.T, r *scriptedClaude, limit time.Duration, match func(chattransport.Observation) bool) chattransport.Observation {
	t.Helper()
	late := time.After(limit)
	for {
		select {
		case o := <-r.driver.Events():
			if match(o) {
				return o
			}
		case <-late:
			t.Fatal("no observation")
		}
	}
}

const syntheticAborted = `{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools","errors":["[diagnostic] internal"],"session_id":"synthetic-session"}`

func TestClaudeSessionStopsATurn(t *testing.T) {
	r := startScripted(t)
	send(t, r, "turn-1")
	if err := r.driver.Interrupt(context.Background(), "turn-0"); !errors.Is(err, chattransport.ErrRefused) || !errors.Is(err, chattransport.ErrNotRunning) {
		t.Fatalf("another turn: %v", err)
	}
	answer := r.Ask("call-1")
	ask := next(t, r, func(o chattransport.Observation) bool { return o.Ask != nil })
	if err := r.driver.Interrupt(context.Background(), "turn-1"); err != nil {
		t.Fatal(err)
	}
	if o := next(t, r, isKind(chattransport.EventAskWithdrawn)); o.Withdrawn != ask.Ask.ID || o.Turn != "turn-1" {
		t.Fatalf("withdrawal %+v", o)
	}
	if err := r.driver.Decide(context.Background(), *ask.Ask, chattransport.Decision{Allow: true}); !errors.Is(err, chattransport.ErrNotPending) {
		t.Fatalf("a request of a stopped turn: %v", err)
	}
	if d := <-answer; d.Allow {
		t.Fatal("the stop allowed the request")
	}
	// A request that was already under way is not shown any more.
	if d := <-r.ask("call-2"); d.Allow {
		t.Fatal("a late request was allowed")
	}
	if err := r.driver.Send(context.Background(), turn("turn-2"), chattransport.Delivery{}); !errors.Is(err, chattransport.ErrTurnBusy) {
		t.Fatalf("Claude's answer to the stop is not the end of the turn: %v", err)
	}
	say(r, syntheticAborted)
	if o := next(t, r, func(o chattransport.Observation) bool { return o.Ask != nil || isKind(chattransport.EventResult)(o) }); o.Ask != nil || o.Turn != "turn-1" || !o.Event.IsError || o.Event.Text != "interrupted" {
		t.Fatalf("end %+v %+v", o, o.Event)
	}
	send(t, r, "turn-2")
	r.Finish()
	if o := next(t, r, isKind(chattransport.EventResult)); o.Turn != "turn-2" || o.Event.IsError {
		t.Fatalf("next turn %+v", o.Event)
	}
}

// The answer to a stop can come after the turn has ended by itself.
func TestClaudeSessionStopNeverHitsTheNextTurn(t *testing.T) {
	r := startScripted(t)
	r.mu.Lock()
	r.answers = func(scriptedRequest) (string, bool) { return "", false }
	r.mu.Unlock()
	stop := func(id chattransport.TurnID) (scriptedRequest, <-chan error) {
		done := make(chan error, 1)
		go func() { done <- r.driver.Interrupt(context.Background(), id) }()
		return r.request("interrupt"), done
	}
	send(t, r, "turn-1")
	request, done := stop("turn-1")
	r.Finish()
	if o := next(t, r, isKind(chattransport.EventResult)); o.Event.IsError {
		t.Fatalf("a turn that ended well: %+v", o.Event)
	}
	if err := r.driver.Send(context.Background(), turn("turn-2"), chattransport.Delivery{}); !errors.Is(err, chattransport.ErrRefused) || !errors.Is(err, chattransport.ErrTurnBusy) {
		t.Fatalf("a message during the stop: %v", err)
	}
	request.answer(`{"still_queued":[]}`)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	send(t, r, "turn-2")
	request, done = stop("turn-2")
	request.answer(`{"still_queued":["turn-2"]}`)
	if err := <-done; !errors.Is(err, chattransport.ErrRefused) {
		t.Fatalf("a message that still waits counts as stopped: %v", err)
	}
	r.Finish()
	if o := next(t, r, isKind(chattransport.EventResult)); o.Turn != "turn-2" || o.Event.IsError {
		t.Fatalf("result %+v", o)
	}
}

func lifecycle(id, state string) string {
	return fmt.Sprintf(`{"type":"command_lifecycle","command_uuid":%q,"state":%q}`, id, state)
}

func TestClaudeSessionAddsToTheRunningTurn(t *testing.T) {
	add := func(r *scriptedClaude, id string) error {
		return r.driver.Send(context.Background(), turn(id), chattransport.Delivery{Steer: "turn-1"})
	}
	begin := func(t *testing.T) *scriptedClaude {
		r := startScripted(t)
		send(t, r, "turn-1")
		if err := add(r, "add-0"); !errors.Is(err, chattransport.ErrUnsupported) || r.driver.Capabilities().Steer {
			t.Fatalf("before Claude named the message: %v", err)
		}
		say(r, lifecycle("turn-1", "queued"), lifecycle("turn-1", "started"), r.line(lineText, "one"))
		next(t, r, isKind(chattransport.EventText))
		if !r.driver.Capabilities().Steer {
			t.Fatal("not offered")
		}
		if err := add(r, "add-1"); err != nil {
			t.Fatal(err)
		}
		return r
	}
	t.Run("joins", func(t *testing.T) {
		r := begin(t)
		r.mu.Lock()
		line := r.inputs[len(r.inputs)-1]
		r.mu.Unlock()
		if !strings.Contains(line, `"priority":"next"`) || !strings.Contains(line, `"uuid":"add-1"`) {
			t.Fatalf("line %s", line)
		}
		say(r, lifecycle("add-1", "queued"), lifecycle("add-1", "started"), r.line(lineText, "both"), lifecycle("add-1", "completed"), r.line(lineResult, ""), lifecycle("turn-1", "completed"))
		if o := next(t, r, isKind(chattransport.EventText)); o.Turn != "turn-1" {
			t.Fatalf("text of turn %q", o.Turn)
		}
		if o := next(t, r, isKind(chattransport.EventResult)); o.Turn != "turn-1" {
			t.Fatalf("result of turn %q", o.Turn)
		}
		if err := add(r, "add-2"); !errors.Is(err, chattransport.ErrNotRunning) || !errors.Is(err, chattransport.ErrRefused) {
			t.Fatalf("addition to an ended turn: %v", err)
		}
		send(t, r, "turn-2")
	})
	t.Run("comes too late", func(t *testing.T) {
		r := begin(t)
		say(r, r.line(lineResult, ""))
		next(t, r, isKind(chattransport.EventResult))
		if err := r.driver.Send(context.Background(), turn("turn-2"), chattransport.Delivery{}); !errors.Is(err, chattransport.ErrTurnBusy) {
			t.Fatalf("the late message is forgotten: %v", err)
		}
		say(r, lifecycle("add-1", "started"), r.line(lineText, "late"), r.line(lineResult, ""))
		if o := next(t, r, isKind(chattransport.EventResult)); o.Turn != "add-1" || o.Event.IsError {
			t.Fatalf("late message %+v", o)
		}
		send(t, r, "turn-2")
	})
	t.Run("is dropped by a stop", func(t *testing.T) {
		r := begin(t)
		say(r, syntheticAborted, lifecycle("add-1", "cancelled"))
		next(t, r, isKind(chattransport.EventResult))
		if o := next(t, r, isKind(chattransport.EventResult)); o.Turn != "add-1" || !o.Event.IsError || o.Usage != nil {
			t.Fatalf("dropped message %+v %+v", o, o.Event)
		}
		send(t, r, "turn-2")
	})
	t.Run("is dropped before the end", func(t *testing.T) {
		r := begin(t)
		say(r, lifecycle("add-1", "cancelled"), r.line(lineResult, ""))
		if o := next(t, r, isKind(chattransport.EventError)); o.Turn != "add-1" {
			t.Fatalf("dropped message %+v", o)
		}
		if o := next(t, r, isKind(chattransport.EventResult)); o.Turn != "turn-1" {
			t.Fatalf("result %+v", o)
		}
		send(t, r, "turn-2")
	})
}

const syntheticQuestion = `{"questions":[{"question":"Which colour?","header":"Colour","multiSelect":false,"options":[{"label":"Red","description":"warm"},{"label":"Blue","description":"cold"}]},
 {"question":"Which extras?","header":"Extras","multiSelect":true,"options":[{"label":"A","description":""},{"label":"B","description":""}]}]}`

func TestClaudeSessionQuestion(t *testing.T) {
	r := startScripted(t)
	send(t, r, "turn-1")
	question := func(id string) (chattransport.Observation, <-chan json.RawMessage) {
		result := make(chan json.RawMessage, 1)
		go func() {
			input := json.RawMessage(syntheticQuestion)
			d, _ := r.driver.Asker(1).Ask(context.Background(), chattransport.PermissionAsk{ID: id, ToolName: "AskUserQuestion", Input: input})
			result <- chattransport.ClaudePermissionResult(input, d)
		}()
		return next(t, r, func(o chattransport.Observation) bool { return o.Ask != nil }), result
	}
	o, result := question("call-1")
	if len(o.Questions) != 2 || !o.Questions[1].Multiple || !o.Questions[0].FreeText || o.Questions[0].Options[1].Label != "Blue" || o.Ask.Summary != "Which colour? Which extras?" {
		t.Fatalf("question %+v %+v", o.Questions, o.Ask)
	}
	ctx := context.Background()
	if err := r.driver.Decide(ctx, *o.Ask, chattransport.Decision{Allow: true, Answers: map[string]string{"Which colour?": "Red"}}); !errors.Is(err, chattransport.ErrBadAnswer) {
		t.Fatalf("allowed without an answer: %v", err)
	}
	if err := r.driver.Answer(ctx, *o.Ask, []chattransport.Answer{{Question: "1", Values: []string{"Red"}}}); !errors.Is(err, chattransport.ErrBadAnswer) {
		t.Fatalf("half an answer: %v", err)
	}
	answers := []chattransport.Answer{{Question: "2", Values: []string{"A", "mine"}}, {Question: "1", Values: []string{"Blue"}}}
	if err := chattransport.AnswerQuestions(ctx, r.driver, *o.Ask, answers); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Behavior string
		Input    struct {
			Questions []any
			Answers   map[string]string
		} `json:"updatedInput"`
	}
	if err := json.Unmarshal(<-result, &got); err != nil || got.Behavior != "allow" || len(got.Input.Questions) != 2 ||
		got.Input.Answers["Which colour?"] != "Blue" || got.Input.Answers["Which extras?"] != "A, mine" {
		t.Fatalf("Claude gets %+v %v", got, err)
	}
	if err := r.driver.Answer(ctx, *o.Ask, answers); !errors.Is(err, chattransport.ErrNotPending) {
		t.Fatalf("second answer: %v", err)
	}
	o, result = question("call-2")
	if err := r.driver.Decide(ctx, *o.Ask, chattransport.Decision{Message: "not now"}); err != nil {
		t.Fatal(err)
	}
	if text := string(<-result); !strings.Contains(text, `"deny"`) || !strings.Contains(text, "not now") {
		t.Fatalf("Claude gets %s", text)
	}
}

// The text that comes with an ordinary permission never changes what runs.
func TestClaudePermissionKeepsItsInput(t *testing.T) {
	input := json.RawMessage(`{"command":"make"}`)
	got := string(chattransport.ClaudePermissionResult(input, chattransport.Decision{Allow: true, Answers: map[string]string{"x": "y"}}))
	if got != `{"behavior":"allow","updatedInput":{"command":"make"}}` {
		t.Fatal(got)
	}
}

func TestClaudeSessionSendsPictures(t *testing.T) {
	r := startScripted(t)
	picture := chattransport.Attachment{Name: "screen.png", MediaType: "image/png", Data: []byte("data")}
	for _, bad := range []chattransport.Attachment{{MediaType: "text/plain", Data: []byte("x")}, {MediaType: "image/bmp", Data: []byte("x")}, {MediaType: "image/png"}} {
		err := r.driver.Send(context.Background(), turn("turn-1"), chattransport.Delivery{Attachments: []chattransport.Attachment{picture, bad}})
		if !errors.Is(err, chattransport.ErrRefused) || len(r.Received()) != 0 {
			t.Fatalf("%s: %v", bad.MediaType, err)
		}
	}
	if err := r.driver.Send(context.Background(), turn("turn-1"), chattransport.Delivery{Attachments: []chattransport.Attachment{picture}}); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	line := r.inputs[len(r.inputs)-1]
	r.mu.Unlock()
	want := `"content":[{"type":"text","text":"Attached picture: screen.png"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"ZGF0YQ=="}},{"type":"text","text":"text of turn-1"}]`
	if !strings.Contains(line, want) {
		t.Fatalf("line %s", line)
	}
}

func call(parent, id, name, input string) string {
	return fmt.Sprintf(`{"type":"assistant","parent_tool_use_id":%s,"message":{"id":"m","content":[{"type":"tool_use","id":%q,"name":%q,"input":%s}]}}`, parent, id, name, input)
}

func result(id, detail string, failed bool) string {
	return fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":%q,"content":"ok","is_error":%v}]},"tool_use_result":%s}`, id, failed, detail)
}

func TestClaudeSessionHelpers(t *testing.T) {
	r, _ := greeted(t)
	send(t, r, "turn-1")
	helpers := func(want ...chattransport.Helper) {
		t.Helper()
		if f := nextFacts(t, r); !slices.Equal(f.Helpers, want) {
			t.Fatalf("helpers %+v, want %+v", f.Helpers, want)
		}
	}
	say(r, call("null", "h1", "Agent", `{"description":"Look around","subagent_type":"Explore"}`))
	helpers(chattransport.Helper{Name: "Look around", State: chattransport.HelperRunning, Call: "h1", Kind: chattransport.HelperAgent})
	// Its own steps and requests name it.
	say(r, call(`"h1"`, "read-1", "Read", `{"file_path":"/p/a"}`))
	if o := next(t, r, isKind(chattransport.EventToolUse)); o.Parent != "h1" || o.Call != "read-1" {
		t.Fatalf("step %+v", o)
	}
	r.ask("read-1")
	if o := next(t, r, func(o chattransport.Observation) bool { return o.Ask != nil }); o.Parent != "h1" || o.Call != "read-1" {
		t.Fatalf("request %+v", o)
	}
	say(r, result("h1", `{"status":"completed"}`, false))
	helpers(chattransport.Helper{Name: "Look around", State: chattransport.HelperDone, Call: "h1", Kind: chattransport.HelperAgent})
	// The result of a launch in the background is not the end of the helper.
	say(r, call("null", "h2", "Agent", `{"description":"Long work"}`),
		`{"type":"system","subtype":"task_started","task_id":"t2","tool_use_id":"h2","description":"Long work"}`,
		result("h2", `{"isAsync":true,"status":"async_launched"}`, false),
		`{"type":"system","subtype":"task_notification","task_id":"t2","status":"failed"}`)
	done := chattransport.Helper{Name: "Look around", State: chattransport.HelperDone, Call: "h1", Kind: chattransport.HelperAgent}
	helpers(done, chattransport.Helper{Name: "Long work", State: chattransport.HelperRunning, Call: "h2", Kind: chattransport.HelperAgent})
	helpers(done, chattransport.Helper{Name: "Long work", State: chattransport.HelperFailed, Call: "h2", Kind: chattransport.HelperAgent})
}

// A helper that works in the background reports after its call is over, and that
// report is in no result. One that Claude waited for says it in its result.
func TestClaudeBackgroundHelperReports(t *testing.T) {
	r, _ := greeted(t)
	send(t, r, "turn-1")
	ended := func(call, says string) string {
		return `{"type":"system","subtype":"task_notification","tool_use_id":"` + call + `","status":"completed","summary":"` + says + `"}`
	}
	say(r, call("null", "h1", "Agent", `{"description":"Look around"}`), ended("h1", "in the result"), result("h1", `{"status":"completed"}`, false),
		call("null", "h2", "Agent", `{"description":"Long work"}`), result("h2", `{"isAsync":true,"status":"async_launched"}`, false),
		`{"type":"result","subtype":"success","is_error":false,"session_id":"s"}`, ended("h2", "All good."), ended("h2", "again"))
	o := next(t, r, func(o chattransport.Observation) bool {
		return o.Event != nil && o.Event.Note == chattransport.NoteHelper
	})
	if o.Event.Text != "Report of Long work: All good." || o.Event.TurnID != "" || o.Turn != "" {
		t.Fatalf("%+v", o.Event)
	}
	select {
	case o := <-r.driver.Events():
		if o.Event != nil && o.Event.Note == chattransport.NoteHelper {
			t.Fatalf("reported twice: %+v", o.Event)
		}
	case <-time.After(100 * time.Millisecond):
	}
}

func TestClaudeSessionThinkingAndCommandOutput(t *testing.T) {
	r := startScripted(t)
	send(t, r, "turn-1")
	say(r, `{"type":"stream_event","event":{"type":"message_start","message":{"id":"m1"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"Let me"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":""}}}`,
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"thinking","thinking":"Let me see","signature":"s"}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Only here","session_id":"s"}`)
	for _, want := range []chattransport.Event{
		{Kind: chattransport.EventThinkingDelta, MessageID: "m1", Text: "Let me", TurnID: "turn-1"},
		{Kind: chattransport.EventThinking, MessageID: "m1", Text: "Let me see", TurnID: "turn-1"},
		{Kind: chattransport.EventText, Text: "Only here", TurnID: "turn-1"},
		{Kind: chattransport.EventResult, SessionID: "s", TurnID: "turn-1"},
	} {
		if o := observe(t, r.driver); o.Event == nil || *o.Event != want {
			t.Fatalf("got %+v, want %+v", o.Event, want)
		}
	}
}

// Nothing Claude asks this way is ever allowed, and it does not wait for ever.
func TestClaudeSessionAnswersAnUnknownRequest(t *testing.T) {
	r := startScripted(t)
	say(r, `{"type":"control_request","request_id":"q1","request":{"subtype":"hook_callback"}}`)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		r.mu.Lock()
		i := slices.IndexFunc(r.inputs, func(l string) bool { return strings.Contains(l, `"q1"`) })
		line := ""
		if i >= 0 {
			line = r.inputs[i]
		}
		r.mu.Unlock()
		if i >= 0 {
			if !strings.Contains(line, `"subtype":"error"`) || strings.Contains(line, "allow") {
				t.Fatalf("answer %s", line)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no answer")
		}
	}
}

// answerTo waits for the answer to a request of Claude.
func answerTo(t *testing.T, r *scriptedClaude, request string) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		r.mu.Lock()
		i := slices.IndexFunc(r.inputs, func(l string) bool { return strings.Contains(l, `"`+request+`"`) })
		line := ""
		if i >= 0 {
			line = r.inputs[i]
		}
		r.mu.Unlock()
		if i >= 0 {
			return line
		}
	}
	t.Fatalf("no answer to %s", request)
	return ""
}

func TestClaudeSessionPermissionOnThePipe(t *testing.T) {
	r := startScripted(t)
	if err := r.driver.Send(t.Context(), chattransport.Turn{ID: "turn-1", Text: "work", Owner: true}, chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
	request := func(id string) []string {
		return []string{
			`{"type":"assistant","message":{"id":"m-` + id + `","content":[{"type":"tool_use","id":"call-` + id + `","name":"Bash","input":{"command":"make"}}]}}`,
			`{"type":"control_request","request_id":"` + id + `","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make"},"tool_use_id":"call-` + id + `"}}`,
		}
	}
	isAsk := func(o chattransport.Observation) bool { return o.Ask != nil }
	other := func(id string) string {
		return `{"type":"control_request","request_id":"` + id + `","request":{"subtype":"hook_callback"}}`
	}

	say(r, request("yes")...)
	asked := next(t, r, isAsk)
	if asked.Turn != "turn-1" || asked.Call != "call-yes" || asked.Ask.ToolName != "Bash" {
		t.Errorf("%+v", asked)
	}
	if err := r.driver.Decide(t.Context(), *asked.Ask, chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if got := answerTo(t, r, "yes"); !strings.Contains(got, `"behavior":"allow","updatedInput":{"command":"make"}`) {
		t.Errorf("%s", got)
	}

	say(r, request("no")...)
	if err := r.driver.Decide(t.Context(), *next(t, r, isAsk).Ask, chattransport.Decision{Message: "not now"}); err != nil {
		t.Fatal(err)
	}
	if got := answerTo(t, r, "no"); !strings.Contains(got, `"deny"`) || !strings.Contains(got, "not now") {
		t.Errorf("%s", got)
	}

	// One that Claude takes back leaves the owner's list and gets no answer.
	say(r, request("gone")...)
	gone := next(t, r, isAsk).Ask
	say(r, `{"type":"control_cancel_request","request_id":"gone"}`)
	if o := next(t, r, isKind(chattransport.EventAskWithdrawn)); o.Withdrawn != gone.ID {
		t.Errorf("%+v", o)
	}
	if err := r.driver.Decide(t.Context(), *gone, chattransport.Decision{Allow: true}); !errors.Is(err, chattransport.ErrNotPending) {
		t.Errorf("%v", err)
	}

	// Taken back before its tool call appeared, so the owner never sees it.
	say(r, request("early")[1], `{"type":"control_cancel_request","request_id":"early"}`, other("after"))
	answerTo(t, r, "after")
	say(r, append(request("early")[:1], request("last")...)...)
	if o := next(t, r, isAsk); o.Call != "call-last" {
		t.Errorf("%+v", o)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, line := range r.inputs {
		if strings.Contains(line, `"gone"`) || strings.Contains(line, `"early"`) {
			t.Errorf("an answer nobody waits for: %s", line)
		}
	}
}

type recordedLine struct {
	Dir string
	Msg json.RawMessage
}

func recording(t *testing.T, name string) []recordedLine {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var out []recordedLine
	for line := range strings.Lines(string(data)) {
		var l recordedLine
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			t.Fatal(err)
		}
		out = append(out, l)
	}
	return out
}

// Real sessions of Claude Code, three turns and one after a restart. The turns
// come out whole, and the facts are there although the session was recorded
// without control requests.
func TestClaudeSessionPlaysARecording(t *testing.T) {
	home := t.TempDir() // the limits of a recording must not reach the real cache
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	r := startScripted(t)
	if q, err := r.driver.Limits(context.Background()); err != nil || q.Known {
		t.Fatalf("limits before the first report: %+v %v", q, err)
	}
	var view chattransport.FactsView
	var texts []string
	refused := 0
	play := func(name string) {
		r.request("initialize").answer(strings.ReplaceAll(syntheticGreeting, "\n", " "))
		for _, l := range recording(t, name) {
			switch l.Dir {
			case "in":
				var m struct{ UUID string }
				if err := json.Unmarshal(l.Msg, &m); err != nil {
					t.Fatal(err)
				}
				send(t, r, m.UUID)
			case "ask":
				var m struct {
					Params struct {
						Arguments struct {
							Tool  string          `json:"tool_name"`
							Input json.RawMessage `json:"input"`
							ID    string          `json:"tool_use_id"`
						}
					}
				}
				if err := json.Unmarshal(l.Msg, &m); err != nil {
					t.Fatal(err)
				}
				a := m.Params.Arguments
				go func() {
					_, _ = r.driver.Asker(1).Ask(context.Background(), chattransport.PermissionAsk{ID: a.ID, ToolName: a.Tool, Input: a.Input})
				}()
			case "out":
				_, _ = r.current().in.Write(append(slices.Clone(l.Msg), '\n'))
				if !strings.Contains(string(l.Msg), `"type":"result"`) && !(strings.HasPrefix(string(l.Msg), `{"type":"assistant"`) && strings.Contains(string(l.Msg), `"name":"Write"`)) {
					continue
				}
				isResult := strings.Contains(string(l.Msg), `"type":"result"`)
				for {
					o := observe(t, r.driver)
					view.Apply(o)
					if o.Ask != nil {
						refused++
						if o.Call == "" || o.Ask.ToolName != "Write" {
							t.Fatalf("request %+v", o)
						}
						if err := r.driver.Decide(context.Background(), *o.Ask, chattransport.Decision{Message: "no"}); err != nil {
							t.Fatal(err)
						}
						break
					}
					if o.Parent != "" {
						t.Fatalf("a helper in a session without one: %+v", o)
					}
					if o.Event.Kind == chattransport.EventText {
						texts = append(texts, o.Event.Text)
					}
					if o.Event.Kind == chattransport.EventResult {
						if o.Event.IsError || o.Turn == "" {
							t.Fatalf("result %+v", o)
						}
						break
					}
					if !isResult && o.Event.Kind == chattransport.EventExit {
						t.Fatal("exit")
					}
				}
			}
		}
	}
	play("recorded_claude_three_turns.jsonl")
	if len(texts) != 3 || refused != 1 {
		t.Fatalf("texts %q, %d refused", texts, refused)
	}
	f, _ := view.Facts()
	if f.CLIVersion != "2.1.354" || f.Mode.Current != "default" || f.Model.Current != "claude-haiku-5-5" || len(f.Servers) != 3 || f.Servers[0] != (chattransport.ToolServer{Name: "marshal", State: chattransport.ServerConnected}) {
		t.Fatalf("facts %+v", f)
	}
	if len(f.Commands) != 2 || f.Commands[0] != (chattransport.ProviderCommand{Name: "command-1", Description: "command-1", Kind: chattransport.CommandProvider}) {
		t.Fatalf("commands %+v", f.Commands)
	}
	if q, err := r.driver.Limits(context.Background()); err != nil || !q.Known || len(q.Windows) != 2 || q.Plan != "Team" {
		t.Fatalf("limits %+v %v", q, err)
	}
	if c := r.driver.Capabilities(); !c.Steer || c.Questions {
		t.Fatalf("this version names the messages it takes up, and this launch has no question tool: %+v", c)
	}
	if err := r.driver.Resume(context.Background(), chattransport.SessionRef{ID: recordedSession}); err != nil {
		t.Fatal(err)
	}
	if q, err := r.driver.Limits(context.Background()); err != nil || q.Known {
		t.Fatalf("a new process knows the limits of the old one: %+v %v", q, err)
	}
	play("recorded_claude_resumed.jsonl")
	if _, generation := view.Facts(); len(texts) != 4 || generation != 2 {
		t.Fatalf("texts %q, generation %d", texts, generation)
	}
}

// The weekly limit of one model has no window of its own, so Claude's refusal is
// the only proof of it and of its reset.
func TestClaudeSessionKeepsARefusalOfALimit(t *testing.T) {
	r, _ := greeted(t)
	send(t, r, "turn-1")
	reset := time.Now().Add(48 * time.Hour).Unix()
	limit := func(kind, status string) string {
		return fmt.Sprintf(`{"type":"rate_limit_event","rate_limit_info":{"status":%q,"rateLimitType":%q,"resetsAt":%d,"unifiedWindows":{"five_hour":{"utilization":0.2,"resetsAt":%d}}}}`, status, kind, reset, reset)
	}
	read := func(lines ...string) usage.Quota {
		t.Helper()
		say(r, append(lines, r.line(lineText, "read"))...)
		next(t, r, isKind(chattransport.EventText))
		q, err := r.driver.Limits(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	init := `{"type":"system","subtype":"init","session_id":"s","model":"model-large-9"}`
	if q := read(init, limit("seven_day_small", "rejected")); len(q.Windows) != 1 {
		t.Fatalf("the limit of another model counts: %+v", q.Windows)
	}
	q := read(limit("seven_day_large", "rejected"))
	wins, ok := q.ModelWindows("large")
	if !ok || len(wins) != 1 || wins[0].LeftPercent != 0 || wins[0].ResetsAt.Unix() != reset {
		t.Fatalf("windows of the model %+v in %+v", wins, q.Windows)
	}
	if wins, _ = q.ModelWindows("small"); len(wins) != 1 || wins[0].LeftPercent != 80 {
		t.Fatalf("windows of another model %+v", wins)
	}
	if q = read(limit("seven_day_large", "allowed")); len(q.Windows) != 1 {
		t.Fatalf("still used up: %+v", q.Windows)
	}
	if q = read(limit("seven_day", "rejected")); len(q.Windows) != 2 || q.Windows[1].LeftPercent != 0 {
		t.Fatalf("the weekly limit %+v", q.Windows)
	}
}

// Claude begins a turn by itself when work in the background ends. Its result
// is not the one of a message that waits behind it.
func TestClaudeSessionKeepsItsOwnTurnApart(t *testing.T) {
	r := startScripted(t)
	send(t, r, "turn-1")
	say(r, lifecycle("turn-1", "queued"), lifecycle("turn-1", "started"), r.line(lineResult, ""), lifecycle("turn-1", "completed"))
	next(t, r, isKind(chattransport.EventResult))
	send(t, r, "turn-2")
	say(r, lifecycle("turn-2", "queued"), r.line(lineText, "the helper is done"), r.line(lineResult, ""))
	if o := next(t, r, isKind(chattransport.EventText)); o.Turn != "" {
		t.Fatalf("Claude's own words belong to %q", o.Turn)
	}
	if o := next(t, r, isKind(chattransport.EventResult)); o.Turn != "" {
		t.Fatalf("Claude's own result ends %q", o.Turn)
	}
	say(r, lifecycle("turn-2", "started"), r.line(lineText, "answer"), r.line(lineResult, ""))
	if o := next(t, r, isKind(chattransport.EventResult)); o.Turn != "turn-2" {
		t.Fatalf("result of %q", o.Turn)
	}
}

func TestClaudeSessionWithdrawsRequestsOfAnEndedTurn(t *testing.T) {
	r := startScripted(t)
	send(t, r, "turn-1")
	asked := func(o chattransport.Observation) bool { return o.Ask != nil }
	helper := r.ask("call-h")
	say(r, `{"type":"assistant","parent_tool_use_id":"call-agent","message":{"id":"m","content":[{"type":"tool_use","id":"call-h","name":"Bash","input":{}}]}}`)
	kept := next(t, r, asked)
	own := r.Ask("call-1")
	gone := next(t, r, asked)
	r.Finish()
	if o := next(t, r, isKind(chattransport.EventAskWithdrawn)); o.Withdrawn != gone.Ask.ID || o.Turn != "turn-1" {
		t.Fatalf("withdrawal %+v", o)
	}
	if d := <-own; d.Allow {
		t.Fatal("the end of the turn allowed the request")
	}
	next(t, r, isKind(chattransport.EventResult))
	if err := r.driver.Decide(context.Background(), *gone.Ask, chattransport.Decision{Allow: true}); !errors.Is(err, chattransport.ErrNotPending) {
		t.Fatalf("a request of an ended turn: %v", err)
	}
	// A helper works on in the background and still waits.
	if err := r.driver.Decide(context.Background(), *kept.Ask, chattransport.Decision{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if d := <-helper; !d.Allow {
		t.Fatal("the helper got no answer")
	}
}

// The owner does not wait long for a choice, and a late answer still counts.
func TestClaudeSessionSlowChoice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newScriptedClaude(t, 1)
		defer r.driver.Close()
		r.answers = func(scriptedRequest) (string, bool) { return "", false }
		if err := r.driver.Start(context.Background(), launchSession()); err != nil {
			t.Fatal(err)
		}
		r.request("initialize").answer(strings.ReplaceAll(syntheticGreeting, "\n", " "))
		nextWithin(t, r, time.Minute, isKind(chattransport.EventFacts))
		begun := time.Now()
		if err := pick(r, chattransport.OptionMode, "plan"); err == nil || errors.Is(err, chattransport.ErrRefused) {
			t.Fatalf("an answer that never came: %v", err)
		}
		if waited := time.Since(begun); waited > 5*time.Second+100*time.Millisecond {
			t.Fatalf("waited %s", waited)
		}
		r.request("set_permission_mode").answer(`{"mode":"plan"}`)
		chosen := func(o chattransport.Observation) bool {
			return o.Facts != nil && o.Facts.Mode.Current == "plan" && len(o.Facts.Mode.List) > 0
		}
		nextWithin(t, r, time.Minute, chosen)
	})
}
