package acp

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
)

var (
	_ sessiontest.FactsControl    = (*scriptedAgent)(nil)
	_ sessiontest.UsageControl    = (*scriptedAgent)(nil)
	_ sessiontest.WithdrawControl = (*scriptedAgent)(nil)
)

func (a *scriptedAgent) Report(f chattransport.Facts) { a.current().report(f) }

func (a *scriptedAgent) LateFacts(f chattransport.Facts) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.facts = &f
}

func (a *scriptedAgent) FinishUsing(outputTokens, _ int64) {
	a.current().finish(object{"stopReason": "end_turn", "usage": object{"outputTokens": outputTokens, "totalTokens": outputTokens + 5}})
}

func (a *scriptedAgent) TakeBack() {
	p := a.current()
	p.mu.Lock()
	var ids []string
	for id := range p.asks {
		ids = append(ids, strings.Trim(id, `"`))
	}
	p.mu.Unlock()
	for _, id := range ids {
		p.write(object{"method": "$/cancel_request", "params": object{"requestId": id}})
	}
}

// report says the facts in the form of the protocol.
func (p *agentProcess) report(f chattransport.Facts) {
	models, levels := []object{}, []object{}
	for _, m := range f.Model.List {
		models = append(models, object{"value": m.ID, "name": m.Name})
	}
	for _, l := range f.Level.List {
		levels = append(levels, object{"value": l, "name": l})
	}
	options := []object{
		{"id": "model", "category": "model", "type": "select", "currentValue": f.Model.Current, "options": models},
		{"id": "effort", "category": "thought_level", "type": "select", "currentValue": f.Level.Current, "options": levels},
	}
	p.mu.Lock()
	p.options = copyOptions(options)
	p.mu.Unlock()
	p.update(object{"sessionUpdate": "config_option_update", "configOptions": options})
	if f.Context.Size != nil {
		p.update(object{"sessionUpdate": "usage_update", "used": f.Context.Used, "size": f.Context.Size})
	}
}

func synthOptions(model, level, mode string) []object {
	return []object{
		{"id": "fast", "category": "model_config", "type": "boolean", "currentValue": true},
		{"id": "model", "category": "model", "type": "select", "currentValue": model, "options": []object{
			{"group": "g", "name": "Group", "options": []object{{"value": "m1", "name": "One"}, {"value": "m2", "name": "Two"}}}, {"value": "m3", "name": "Three"}}},
		{"id": "effort", "category": "thought_level", "type": "select", "currentValue": level, "options": []object{{"value": "low"}, {"value": "high"}}},
		{"id": "mode", "category": "mode", "type": "select", "currentValue": mode, "options": []object{{"value": "ask", "name": "Ask", "description": "Asks\nfirst"}, {"value": "auto", "name": "Auto"}}},
	}
}

func facts(t *testing.T, s *Session, turn string) chattransport.Facts {
	t.Helper()
	return *expect(t, s, turn+" facts").Facts
}

func TestFactsOfASession(t *testing.T) {
	a := newAgent(canNone)
	a.info = object{"name": "Synthetic", "version": "9.8.7"}
	a.options = append(synthOptions("m1", "low", "ask"), object{"id": 7}, object{"id": "second", "category": "model", "currentValue": "m9"})
	a.extra = object{
		"_meta":  object{"plan": "Gold"},
		"models": object{"currentModelId": "m1-low", "availableModels": []object{{"modelId": "m1-low", "name": "One (low)"}}},
	}
	s := New(Options{Name: "synthetic", Plan: func(meta json.RawMessage) string {
		if string(meta) != `{"plan":"Gold"}` {
			t.Errorf("meta %s", meta)
		}
		return "Gold"
	}}, chattransport.DriverOptions{Runner: a})
	defer s.Close()
	if err := s.Start(timeout(t, patience), launch()); err != nil {
		t.Fatal(err)
	}
	if o := expect(t, s, " session"); o.Event.Model != "m1" {
		t.Fatalf("model %q", o.Event.Model)
	}
	want := chattransport.Facts{
		CLIVersion: "9.8.7", Plan: "Gold",
		Model: chattransport.ModelFacts{Current: "m1", List: []chattransport.ModelOption{{ID: "m1", Name: "One"}, {ID: "m2", Name: "Two"}, {ID: "m3", Name: "Three"}}},
		Level: chattransport.LevelFacts{Current: "low", List: []string{"low", "high"}},
		Mode:  chattransport.ModeFacts{Current: "ask", List: []chattransport.ModeOption{{ID: "ask", Name: "Ask", Meaning: "Asks first"}, {ID: "auto", Name: "Auto"}}},
	}
	check := func(got chattransport.Facts) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("\n got %+v\nwant %+v", got, want)
		}
	}
	check(facts(t, s, ""))

	p := a.current()
	p.update(object{"sessionUpdate": "available_commands_update", "availableCommands": []object{
		{"name": "compact", "description": "Shorten\nit"}, {"name": "/plan"}, {"name": "two words"}, {"name": ""}}})
	want.Commands = []chattransport.ProviderCommand{{Name: "compact", Description: "Shorten it"}, {Name: "plan"}}
	check(facts(t, s, ""))
	if !s.Capabilities().Compact {
		t.Fatal("the agent has a command to compact")
	}
	p.update(object{"sessionUpdate": "session_info_update", "title": "A title"})
	want.Title = "A title"
	check(facts(t, s, ""))
	p.update(object{"sessionUpdate": "session_info_update", "updatedAt": "now"}) // says nothing about the title
	p.update(object{"sessionUpdate": "plan", "entries": []object{{"content": "One", "status": "completed"}, {"content": "Two", "status": "in_progress"}, {"content": "Three", "status": "pending"}, {"content": "Four", "status": "odd"}}})
	want.Steps = []chattransport.Step{{Text: "One", State: chattransport.StepDone}, {Text: "Two", State: chattransport.StepRunning}, {Text: "Three", State: chattransport.StepPending}, {Text: "Four"}}
	check(facts(t, s, ""))
	p.update(object{"sessionUpdate": "current_mode_update", "currentModeId": "auto"})
	want.Mode.Current = "auto"
	check(facts(t, s, ""))
	p.update(object{"sessionUpdate": "session_info_update", "title": nil})
	want.Title = ""
	check(facts(t, s, ""))
	p.update(object{"sessionUpdate": "plan", "entries": []object{}})
	want.Steps = []chattransport.Step{}
	check(facts(t, s, ""))

	p.update(object{"sessionUpdate": "usage_update", "used": -1, "size": 0}) // no reading
	p.update(object{"sessionUpdate": "usage_update", "used": 0, "size": 100})
	got := facts(t, s, "")
	if got.Context.Used == nil || *got.Context.Used != 0 || *got.Context.Size != 100 || got.Context.At.IsZero() {
		t.Fatalf("context %+v", got.Context)
	}
	want.Context = got.Context

	// The whole set was replaced: this model has no levels.
	p.update(object{"sessionUpdate": "config_option_update", "configOptions": []object{synthOptions("m2", "", "")[1], synthOptions("", "", "ask")[3]}})
	want.Model.Current, want.Level, want.Mode.Current = "m2", chattransport.LevelFacts{}, "ask"
	check(facts(t, s, ""))
	p.update(object{"sessionUpdate": "config_option_update", "configOptions": 7}) // unreadable, nothing changes
	send(t, s, "t1")
	a.Finish()
	expect(t, s, "t1 result")
}

// Before options there were separate lists. They can be read, not chosen from.
func TestOldModelList(t *testing.T) {
	a := newAgent(canNone)
	a.extra = object{
		"models": object{"currentModelId": "m1", "availableModels": []object{{"modelId": "m1", "name": "One"}, {"modelId": "m2", "name": "Two"}}},
		"modes":  object{"currentModeId": "ask", "availableModes": []object{{"id": "ask", "name": "Ask", "description": "Asks"}}},
	}
	s := start(t, a)
	if o := expect(t, s, " session"); o.Event.Model != "m1" {
		t.Fatalf("model %q", o.Event.Model)
	}
	f := facts(t, s, "")
	if f.Model.Current != "m1" || len(f.Model.List) != 2 || f.Mode.Current != "ask" || len(f.Mode.List) != 1 {
		t.Fatalf("%+v", f)
	}
	refused(t, s.Configure(timeout(t, patience), chattransport.Choice{Option: chattransport.OptionModel, Value: "m2"}), chattransport.ErrUnsupported)
}

func TestLaunchChoices(t *testing.T) {
	choices := []chattransport.Choice{{Option: chattransport.OptionMode, Value: "auto"}, {Option: chattransport.OptionLevel, Value: "high"}, {Option: chattransport.OptionModel, Value: "m2"}}
	open := func(a *scriptedAgent, choices []chattransport.Choice) (*Session, error) {
		s := New(Options{Name: "synthetic", ResumeOnly: true, Choices: choices, Meta: map[string]any{"vendor": object{"append": "Be brief."}}}, chattransport.DriverOptions{Runner: a})
		t.Cleanup(func() { _ = s.Close() })
		return s, s.Start(timeout(t, patience), launch())
	}
	set := []string{"session/set_config_option", "session/set_config_option", "session/set_config_option"}

	a := newAgent(canBoth)
	a.options, a.plain = synthOptions("m1", "low", "ask"), "m3"
	s, err := open(a, choices)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.methods(); !slices.Equal(got, append([]string{"initialize", "session/new"}, set...)) {
		t.Fatalf("Marshal sent %q", got)
	}
	sameJSON(t, a.params(t, "session/new"), `{"cwd":"/project","mcpServers":[],"_meta":{"vendor":{"append":"Be brief."}}}`)
	sameJSON(t, a.params(t, "session/set_config_option"), `{"sessionId":"new-session","configId":"model","value":"m2"}`)
	chosen := func(model, level string) {
		t.Helper()
		if o := expect(t, s, " session"); o.Event.Model != model {
			t.Fatalf("handed over with model %q", o.Event.Model)
		}
		if f := facts(t, s, ""); f.Model.Current != model || f.Model.ChosenBy != chattransport.ChosenByOwner || f.Level.Current != level || f.Mode.Current != "auto" {
			t.Fatalf("%+v", f)
		}
	}
	chosen("m2", "high")

	// A new process starts with its own settings, so all are sent again. The
	// owner's later choice counts, not the first one, and its model has no level
	// to ask for.
	ctx := timeout(t, patience)
	if err := s.Configure(ctx, chattransport.Choice{Option: chattransport.OptionModel, Value: "m3"}); err != nil {
		t.Fatal(err)
	}
	if f := facts(t, s, ""); f.Model.Current != "m3" {
		t.Fatalf("%+v", f)
	}
	before := len(a.methods())
	if err := s.Resume(ctx, chattransport.SessionRef{ID: "saved"}); err != nil {
		t.Fatal(err)
	}
	if got := a.methods()[before:]; !slices.Equal(got, append([]string{"initialize", "session/resume"}, set[:2]...)) {
		t.Fatalf("Marshal sent %q", got)
	}
	sameJSON(t, a.params(t, "session/resume"), `{"sessionId":"saved","cwd":"/project","mcpServers":[]}`)
	expect(t, s, " exit synthetic exited: exit status 1 (error)")
	chosen("m3", "")

	// Nothing is handed over unless the agent confirms the choice.
	for name, c := range map[string]struct {
		change func(*scriptedAgent)
		reason error
	}{
		"keeps its own": {func(a *scriptedAgent) { a.stuck = true }, chattransport.ErrNotOffered},
		"refuses": {func(a *scriptedAgent) {
			a.refuse["session/set_config_option"] = &rpcError{Code: -32602, Message: "no such model"}
		}, chattransport.ErrRefused},
		"has no options": {func(a *scriptedAgent) { a.options = nil }, chattransport.ErrUnsupported},
	} {
		a := newAgent(canBoth)
		a.options = synthOptions("m1", "low", "ask")
		c.change(a)
		s, err := open(a, choices)
		if err == nil {
			t.Fatalf("%s: the session was handed over", name)
		}
		refused(t, err, c.reason)
		refused(t, s.Send(ctx, chattransport.Turn{ID: "t1", Text: "x"}, chattransport.Delivery{}), chattransport.ErrNotRunning)
		select {
		case o := <-s.Events():
			t.Fatalf("%s: %+v", name, o)
		case <-a.current().gone:
		}
	}
}

func TestChoiceThatTheAgentRefusesOrChanges(t *testing.T) {
	a := newAgent(canNone)
	a.options = synthOptions("m1", "low", "ask")
	s := start(t, a)
	expect(t, s, " session", " facts")
	ctx := timeout(t, patience)
	pick := chattransport.Choice{Option: chattransport.OptionModel, Value: "m2"}

	// It keeps its own model: the report says so, and it is nobody's choice.
	a.stuck = true
	if err := s.Configure(ctx, pick); err != nil {
		t.Fatal(err)
	}
	if f := facts(t, s, ""); f.Model.Current != "m1" || f.Model.ChosenBy != chattransport.ChosenUnknown {
		t.Fatalf("%+v", f.Model)
	}
	a.mu.Lock()
	a.refuse["session/set_config_option"] = &rpcError{Code: -32603, Message: "not now"}
	a.mu.Unlock()
	// The agent had the request, so this is no promise that nothing happened.
	if err := s.Configure(ctx, pick); err == nil || errors.Is(err, chattransport.ErrRefused) || !strings.Contains(err.Error(), "not now") {
		t.Fatalf("got %v", err)
	}
	a.current().end()
	expect(t, s, " exit synthetic exited: exit status 1 (error)")
	refused(t, s.Configure(ctx, pick), chattransport.ErrNotRunning)
}

func TestResumeOnlyNeverLoads(t *testing.T) {
	a := newAgent(canLoad)
	s := New(Options{Name: "synthetic", ResumeOnly: true}, chattransport.DriverOptions{Runner: a})
	defer s.Close()
	saved := launch()
	saved.SessionID = "saved"
	refused(t, s.Start(timeout(t, patience), saved), chattransport.ErrUnsupported)
	if err := s.Start(timeout(t, patience), launch()); err != nil {
		t.Fatal(err)
	}
	if s.Capabilities().Resume || slices.Contains(a.methods(), "session/load") {
		t.Fatalf("Marshal sent %q", a.methods())
	}
}

func TestVersionThatIsNotAccepted(t *testing.T) {
	a := newAgent(canNone)
	a.info = object{"version": "1.0.0"}
	old := errors.New("version 1.0.0 is too old")
	s := New(Options{Name: "synthetic", Accept: func(version string) error {
		if version != "1.0.0" {
			t.Errorf("version %q", version)
		}
		return old
	}}, chattransport.DriverOptions{Runner: a})
	defer s.Close()
	err := s.Start(timeout(t, patience), launch())
	refused(t, err, old)
	refused(t, err, chattransport.ErrUnqualified)
	if got := a.methods(); !slices.Equal(got, []string{"initialize"}) {
		t.Fatalf("Marshal sent %q", got)
	}
}

func TestThinkingAndCost(t *testing.T) {
	a := newAgent(canNone)
	s := start(t, a)
	send(t, s, "t1")
	p := a.current()
	think := func(text string) {
		p.update(object{"sessionUpdate": "agent_thought_chunk", "messageId": "m", "content": object{"type": "text", "text": text}})
	}
	think("Let me ")
	think("see.")
	p.update(object{"sessionUpdate": "agent_message_chunk", "messageId": "m", "content": object{"type": "text", "text": "Yes."}})
	think("") // ends the message without saying anything
	p.update(object{"sessionUpdate": "usage_update", "cost": object{"amount": 1.5, "currency": "EUR"}})
	p.update(object{"sessionUpdate": "usage_update", "cost": object{"amount": 0.25, "currency": "USD"}})
	p.finish(object{"stopReason": "end_turn", "usage": object{"outputTokens": 0}})
	o := expect(t, s, " session", "t1 thinking_delta m Let me ", "t1 thinking_delta m see.", "t1 thinking m Let me see.",
		"t1 text_delta m Yes.", "t1 text m Yes.", "t1 result")
	if o.Event.CostUSD == nil || *o.Event.CostUSD != 0.25 || o.Usage == nil || *o.Usage.OutputTokens != 0 || o.Usage.ModelMs != nil {
		t.Fatalf("%+v %+v", o.Event, o.Usage)
	}
	send(t, s, "t2")
	a.Finish()
	if o := expect(t, s, "t2 result"); o.Event.CostUSD != nil || o.Usage != nil {
		t.Fatalf("%+v %+v", o.Event, o.Usage)
	}
}

func TestAgyIsNotAvailableYet(t *testing.T) {
	d, err := NewAgy(AgyOptions{}, chattransport.DriverOptions{})
	if d != nil || !errors.Is(err, chattransport.ErrUnqualified) || !strings.Contains(err.Error(), "not available yet") {
		t.Fatalf("%v, %v", d, err)
	}
}

func TestPicturesAndFilesInAMessage(t *testing.T) {
	picture := chattransport.Attachment{Name: "a.png", MediaType: "image/png", Data: []byte{0xff, 0, 1}}
	file := chattransport.Attachment{Name: "docs/a b.md", MediaType: "text/markdown", Data: []byte("# Hi\n")}
	ctx := timeout(t, patience)
	deliver := func(s *Session, id string, attachments ...chattransport.Attachment) error {
		return s.Send(ctx, chattransport.Turn{ID: id, Text: "/plan look"}, chattransport.Delivery{Attachments: attachments})
	}

	a := newAgent(object{"promptCapabilities": object{"image": true, "embeddedContext": true}})
	s := start(t, a)
	if caps := s.Capabilities(); !caps.Pictures || !caps.EmbeddedFiles {
		t.Fatalf("%+v", caps)
	}
	refused(t, deliver(s, "t1", chattransport.Attachment{Name: "a.bin", Data: []byte{0xff}}), chattransport.ErrUnsupported)
	refused(t, deliver(s, "t1", chattransport.Attachment{MediaType: "image/png"}), chattransport.ErrRefused)
	if err := deliver(s, "t1", picture, file, chattransport.Attachment{Data: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, a.params(t, "session/prompt"), `{"sessionId":"new-session","prompt":[{"type":"text","text":"/plan look"},
		{"type":"image","mimeType":"image/png","data":"/wAB"},
		{"type":"resource","resource":{"uri":"file:///project/docs/a%20b.md","mimeType":"text/markdown","text":"# Hi\n"}},
		{"type":"resource","resource":{"uri":"file:///project/attachment-3","text":"x"}}]}`)

	// What the agent does not advertise holds back the whole message, and the
	// session stays free.
	a = newAgent(canNone)
	s = start(t, a)
	refused(t, deliver(s, "t1", picture), chattransport.ErrUnsupported)
	refused(t, deliver(s, "t1", file), chattransport.ErrUnsupported)
	send(t, s, "t2")
	if got := a.Received(); !slices.Equal(got, []string{"text of t2"}) {
		t.Fatalf("the agent received %q", got)
	}
}

// An update of the agent can change any of these answers. That switches off what
// they are for and nothing else.
func TestUnreadableAnswersDoNotHarmTheConversation(t *testing.T) {
	a := newAgent(object{"loadSession": true, "promptCapabilities": 7})
	a.info = object{"version": 7}
	a.extra = object{"models": 7, "modes": "x", "configOptions": "x", "_meta": 3}
	s := start(t, a)
	expect(t, s, " session")
	if caps := s.Capabilities(); caps.Pictures || caps.EmbeddedFiles || caps.Compact || !caps.Resume {
		t.Fatalf("%+v", caps)
	}
	ctx := timeout(t, patience)
	refused(t, s.Configure(ctx, chattransport.Choice{Option: chattransport.OptionModel, Value: "m1"}), chattransport.ErrNotOffered)
	refused(t, s.Send(ctx, chattransport.Turn{ID: "t1", Text: "x"}, chattransport.Delivery{Attachments: []chattransport.Attachment{{MediaType: "image/png", Data: []byte("x")}}}), chattransport.ErrUnsupported)
	send(t, s, "t1")
	p := a.current()
	for _, u := range []object{
		{"sessionUpdate": "usage_update", "used": "many", "size": 100},
		{"sessionUpdate": "plan", "entries": "later"},
		{"sessionUpdate": "plan", "plan": object{}},
		{"sessionUpdate": "available_commands_update", "availableCommands": []any{7}},
		{"sessionUpdate": "session_info_update", "title": 7},
		{"sessionUpdate": "current_mode_update", "currentModeId": 7},
		{"sessionUpdate": "config_option_update"},
		{"sessionUpdate": "agent_thought_chunk", "content": 7},
		{"sessionUpdate": "something_new"},
	} {
		p.update(u)
	}
	p.update(a.chunk("Still here."))
	p.finish(object{"stopReason": "end_turn", "usage": "none"})
	if o := expect(t, s, "t1 text_delta m1 Still here.", "t1 text m1 Still here.", "t1 result"); o.Usage != nil {
		t.Fatalf("%+v", o.Usage)
	}
}
