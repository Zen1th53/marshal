package engines

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines/adapters"
	"github.com/Zen1th53/marshal/internal/engines/session"
)

type object = map[string]any

// fake is an adapter in this process. It speaks the protocol over pipes, in the
// forms of the two real adapters.
type fake struct {
	engine string
	play   func(f *fake, stop <-chan struct{}) object // one turn; returns its reply

	in     *io.PipeReader // what Marshal writes
	toFake *io.PipeWriter
	out    *io.PipeReader // what Marshal reads
	say    *io.PipeWriter
	env    []string
	told   []string // the text of every message, in order
	chosen []string // every option that Marshal set, as id=value

	protocol     int
	beforeStatus object
	afterChoice  string
	silent       string            // a method that gets no reply
	reached      chan struct{}     // closed when silent was called
	refuse       map[string]object // errors instead of replies, by method
	instead      string            // the mode that it takes whatever is chosen
	who          object            // the answer to auth/status; nil when it has none
	steers       string            // what comes of a message to a running answer
	pools        []object          // instead of the usual limits
	methods      []string          // every method that Marshal called, in order
	models       []object          // instead of the usual ones
	level        string            // the effort, which it carries over to another model
	byItself     bool              // it also has the effort "default", which is its own choice
	manual       string            // a model that takes it out of the mode "auto"
	legacyOpts   bool              // report modes/models instead of configOptions for mode/model

	mu      sync.Mutex
	model   string
	mode    string
	cancel  chan struct{}
	asked   int
	answers map[string]chan json.RawMessage
	opened  object
	stops   atomic.Int32
}

func (f *fake) Input() io.WriteCloser { return f.toFake }
func (f *fake) Output() io.ReadCloser { return f.out }
func (f *fake) Stop() error {
	f.stops.Add(1)
	_ = f.toFake.Close()
	_ = f.say.Close()
	return nil
}

func (f *fake) write(message object) {
	message["jsonrpc"] = "2.0"
	line, _ := json.Marshal(message)
	_, _ = f.say.Write(append(line, '\n'))
}

func (f *fake) update(kind string, fields object) {
	fields["sessionUpdate"] = kind
	f.write(object{"method": "session/update", "params": object{"sessionId": "s1", "update": fields}})
}

func (f *fake) text(kind, id, text string) {
	f.update(kind, object{"messageId": id, "content": object{"type": "text", "text": text}})
}

func (f *fake) ask(method string, params object) object {
	f.mu.Lock()
	f.asked++
	id := fmt.Sprintf("ask-%d", f.asked)
	got := make(chan json.RawMessage, 1)
	f.answers[id] = got
	f.mu.Unlock()
	params["sessionId"] = "s1"
	f.write(object{"id": id, "method": method, "params": params})
	var answer object
	_ = json.Unmarshal(<-got, &answer)
	return answer
}

// modes are those of the three engines, in their order.
func (f *fake) modes() []Mode {
	switch f.engine {
	case "codex":
		return []Mode{{"read-only", "Read-only", "Requires approval to edit files and access the internet."},
			{"workspace-write", "Workspace access", "Edit workspace files; ask before writing outside the workspace or accessing the network."},
			{"agent", "Auto review", "Only ask for actions detected as potentially unsafe"},
			{"agent-full-access", "Full access", "Unrestricted access to the internet and any file on your computer"},
			{"permission-profile:mine", "mine", "Use the mine Codex permission profile."}}
	case "antigravity":
		return []Mode{{"default", "Default", "One."}, {"accept-edits", "Accept edits", "Two."}, {"auto", "Auto", "Three."}, {"plan", "Plan", "Four."}}
	}
	all := []Mode{{"default", "Manual", "Always ask before making changes"}, {"acceptEdits", "Accept edits", "Automatically accept all file edits"},
		{"plan", "Plan", "Create a plan before making changes"}, {"auto", "Auto", "Claude handles permission decisions"},
		{"bypassPermissions", "Bypass permissions", "Accepts all permissions"}}
	if f.manual != "" && f.model == f.manual {
		return slices.DeleteFunc(all, func(m Mode) bool { return m.ID == "auto" })
	}
	return all
}

// choose takes a mode, or the one that the test wants instead. The caller holds f.mu.
func (f *fake) choose(mode string) bool {
	if !slices.ContainsFunc(f.modes(), func(m Mode) bool { return m.ID == mode }) {
		return false
	}
	if f.mode = mode; f.instead != "" {
		f.mode = f.instead
	}
	return true
}

func (f *fake) options() []object {
	models := []object{{"value": "opus", "name": "Opus"}, {"value": "haiku", "name": "Haiku"}, {"value": "fable", "name": "Fable"}}
	if f.engine == "antigravity" {
		models = []object{{"value": "gemini-pro", "name": "Gemini Pro"}, {"value": "gemini-flash", "name": "Gemini Flash"}}
	}
	if f.models != nil {
		models = f.models
	}
	modes := []object{}
	for _, m := range f.modes() {
		modes = append(modes, object{"value": m.ID, "name": m.Name, "description": m.About})
	}
	list := []object{}
	if !f.legacyOpts {
		list = append(list, object{"id": "model", "category": "model", "type": "select", "currentValue": f.model, "options": models})
	}
	levels := []object{{"value": "medium", "name": "Medium"}, {"value": "high", "name": "High"}}
	if f.byItself {
		levels = append(levels, object{"value": "default", "name": "Default"})
	}
	if f.model != "haiku" && f.model != "gemini-flash" {
		list = append(list, object{"id": "effort", "category": "thought_level", "type": "select", "currentValue": f.level, "options": levels})
	}
	if !f.legacyOpts {
		list = append(list, object{"id": "mode", "category": "mode", "type": "select", "currentValue": f.mode, "options": modes})
	}
	return list
}

func (f *fake) serve() {
	lines := bufio.NewScanner(f.in)
	for lines.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params object          `json:"params"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(lines.Bytes(), &m) != nil {
			continue
		}
		reply := func(result object) { f.write(object{"id": m.ID, "result": result}) }
		if m.Method != "" && m.Method == f.silent {
			close(f.reached)
			continue
		}
		f.mu.Lock()
		f.methods = append(f.methods, m.Method)
		if no := f.refuse[m.Method]; no != nil {
			f.write(object{"id": m.ID, "error": no})
			f.mu.Unlock()
			continue
		}
		switch m.Method {
		case "":
			var id string
			_ = json.Unmarshal(m.ID, &id)
			f.answers[id] <- m.Result
		case "initialize":
			caps := object{"close": object{}, "resume": object{}, "fork": object{}, "list": object{}}
			can := object{"auth": object{"status": object{}}, "quota": object{}, "promptCapabilities": object{"image": true, "embeddedContext": true}, "sessionCapabilities": caps}
			if f.engine == "antigravity" { // it has no limits to tell
				delete(can, "quota")
			}
			reply(object{"protocolVersion": f.protocol, "_meta": object{"steering": object{"supported": true}}, "authMethods": []object{{"id": "api-key"}, {"id": "chat-gpt"}},
				"agentCapabilities": can})
			if f.who == nil {
				f.write(object{"method": "auth/status_update", "params": object{"state": "authenticated"}})
			}
		case "auth/status":
			if f.beforeStatus != nil {
				f.write(object{"method": "auth/status_update", "params": f.beforeStatus})
			}
			if f.who == nil {
				reply(object{"state": "unknown"})
				f.write(object{"method": "auth/status_update", "params": object{"state": "authenticated"}})
				break
			}
			reply(f.who)
		case "authenticate":
			f.chosen = append(f.chosen, "sign-in="+m.Params["methodId"].(string))
			f.who = object{"state": "authenticated", "accounts": []object{{"label": "Plus", "email": "someone@example.org", "active": true}}}
			reply(object{})
		case "session/list":
			page := object{"sessions": []object{{"sessionId": "e1", "cwd": m.Params["cwd"], "title": "Fix the\ntest", "updatedAt": "2026-10-06T18:00:00Z"},
				{"sessionId": "e2", "cwd": "/elsewhere", "title": "Another"}}, "nextCursor": "2"}
			if m.Params["cursor"] != nil {
				page = object{"sessions": []object{{"sessionId": "e3", "cwd": m.Params["cwd"]}}}
			}
			reply(page)
		case "session/new", "session/resume", "session/fork":
			f.opened = m.Params
			res := object{"sessionId": "s1", "modes": object{"currentModeId": f.mode}, "configOptions": f.options()}
			if f.legacyOpts {
				var modes []object
				for _, m := range f.modes() {
					modes = append(modes, object{"id": m.ID, "name": m.Name, "description": m.About})
				}
				res["modes"] = object{"currentModeId": f.mode, "availableModes": modes}
				res["models"] = object{"currentModelId": f.model, "availableModels": []object{
					{"modelId": "gemini-pro", "name": "Gemini Pro"}, {"modelId": "gemini-flash", "name": "Gemini Flash"},
				}}
			}
			reply(res)
		case "session/set_mode":
			value := m.Params["modeId"].(string)
			f.chosen = append(f.chosen, "mode="+value)
			f.choose(value)
			if f.instead != "" {
				f.update("current_mode_update", object{"currentModeId": f.mode})
			}
			reply(object{})
		case "session/set_model":
			value := m.Params["modelId"].(string)
			f.chosen = append(f.chosen, "model="+value)
			f.model = value
			f.update("config_option_update", object{"configOptions": f.options()})
			reply(object{})
		case "session/set_config_option":
			value := m.Params["value"].(string)
			f.chosen = append(f.chosen, m.Params["configId"].(string)+"="+value)
			if m.Params["configId"] == "model" {
				if f.model = value; value == f.manual && f.mode == "auto" {
					f.mode = "default"
					f.update("current_mode_update", object{"currentModeId": f.mode})
				}
				if f.engine == "codex" && value == "haiku" {
					f.level = "medium" // it has no level to keep the one before
				}
			} else if m.Params["configId"] == "effort" {
				f.level = value
			} else if m.Params["configId"] == "mode" && !f.choose(value) {
				f.write(object{"id": m.ID, "error": object{"code": -32602, "message": "Invalid params"}})
				break
			}
			reply(object{"configOptions": f.options()})
			if f.afterChoice != "" {
				f.mode = f.afterChoice
				f.update("current_mode_update", object{"currentModeId": f.mode})
			}
		case "session/prompt":
			text, _ := m.Params["prompt"].([]any)[0].(object)["text"].(string)
			f.told = append(f.told, text)
			f.cancel = make(chan struct{})
			go func(stop chan struct{}) { reply(f.play(f, stop)) }(f.cancel)
		case "_session/steering":
			text, _ := m.Params["prompt"].([]any)[0].(object)["text"].(string)
			f.told = append(f.told, "added: "+text)
			reply(object{"outcome": f.steers})
		case "session/cancel":
			close(f.cancel)
		case "quota/status":
			if f.pools != nil {
				reply(object{"pools": f.pools})
				break
			}
			reply(object{"pools": []object{{"poolId": "plan", "label": "Plan", "meters": []object{
				{"meterId": "primary", "label": "5h limit", "usedPercent": 42, "window": "PT5H", "resetsAt": "2099-10-06T18:00:00Z"},
				{"meterId": "secondary", "usedPercent": 7.5, "window": "P7D"}, {"meterId": "balance"}}}}})
		case "session/close":
			reply(object{})
		}
		f.mu.Unlock()
	}
	_ = f.say.Close()
}

func newFake(engine string, play func(*fake, <-chan struct{}) object) *fake {
	f := &fake{protocol: 1, engine: engine, play: play, model: "fable", level: "medium", mode: "auto", answers: map[string]chan json.RawMessage{}}
	switch engine {
	case "codex":
		f.model, f.mode = "opus", "agent"
	case "antigravity":
		f.model, f.mode = "gemini-pro", "default"
	}
	f.in, f.toFake = io.Pipe()
	f.out, f.say = io.Pipe()
	return f
}

// anew gives every opening a fake of its own, which set prepares.
func anew(h *Head, engine string, set func(f *fake)) {
	h.reach.start = func(_ string, _ []string, _ string, env []string) (session.Process, error) {
		f := newFake(engine, nil)
		f.env = env
		set(f)
		go f.serve()
		return f, nil
	}
}

// headWith is a head whose adapters are fakes that play one turn.
func headWith(t *testing.T, engine string, play func(*fake, <-chan struct{}) object) (*Head, *fake) {
	t.Helper()
	home := t.TempDir() // and not the settings of whoever runs the test
	for _, name := range []string{"HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "XDG_CACHE_HOME"} {
		t.Setenv(name, home)
	}
	f := newFake(engine, play)
	h := New()
	h.reach = reach{
		prepare: func(context.Context, string, string, func(string)) (*adapters.Launch, error) {
			return &adapters.Launch{Version: "1.0.0", Program: "fake", Release: func() {}}, nil
		},
		worked: func(string, string) {},
		start: func(_ string, _ []string, _ string, env []string) (session.Process, error) {
			f.env = env
			go f.serve()
			return f, nil
		},
	}
	h.Connect(Needs{AdapterFolder: t.TempDir()})
	t.Cleanup(h.Stop)
	return h, f
}

// seen writes the events of a reply as short lines. answer chooses for each
// question the label of one choice.
func seen(t *testing.T, h *Head, s Session, reply <-chan Event, answer func(Question) string) (lines []string) {
	t.Helper()
	ends := 0
	for e := range reply {
		switch e.Kind {
		case KindText:
			lines = append(lines, "text "+e.Text)
		case KindThinking:
			lines = append(lines, fmt.Sprintf("thinking %v %s", e.Thinking.On, e.Thinking.Text))
		case KindActivity:
			lines = append(lines, fmt.Sprintf("activity %s %s", e.Activity.State, e.Activity.Title))
		case KindQuestion:
			var labels []string
			for _, c := range e.Question.Choices {
				labels = append(labels, c.Label)
			}
			lines = append(lines, "question "+e.Question.Text+" "+strings.Join(labels, "|"))
			i := slices.Index(labels, answer(e.Question))
			if i < 0 {
				t.Fatalf("no such choice in %q", labels)
			}
			if failed := h.Answer(s, e.Question.ID, e.Question.Choices[i].ID); failed != nil {
				t.Fatal(failed.Text)
			}
			if h.Answer(s, e.Question.ID, e.Question.Choices[i].ID) == nil {
				t.Error("a question took two answers")
			}
		case KindContext:
			lines = append(lines, fmt.Sprintf("context %d of %d", e.Context.Used, e.Context.Size))
		case KindFinished:
			ends++
			lines = append(lines, fmt.Sprintf("finished %s %s %d %d", e.Finished.Engine, e.Finished.Model, e.Finished.TokensIn, e.Finished.TokensOut))
		case KindFailed:
			ends++
			lines = append(lines, fmt.Sprintf("failed %v %s", e.Failed.Stopped, e.Failed.Text))
		}
	}
	if ends != 1 {
		t.Errorf("%d last events in %q", ends, lines)
	}
	for _, line := range lines {
		if strings.Contains(line, `{"`) {
			t.Errorf("raw data on the stream: %s", line)
		}
	}
	return lines
}

func same(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
