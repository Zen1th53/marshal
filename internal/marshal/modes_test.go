package marshal

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
)

// The permission modes of an engine, from its program to the Web page and back. All
// branches are the real ones, and only the program of Antigravity is played. No
// process is started.

type object = map[string]any

// playedProgram speaks ACP as "agy acp" does, with three permission modes of its own.
// A message that ends with "touch" or "sudo" makes it ask whether it may run a
// command; it then tells which answer it got, and goes on. One that ends with "over"
// makes it go over to its third mode by itself.
type playedProgram struct {
	in, out      *io.PipeReader
	toIt, fromIt *io.PipeWriter
	writing      sync.Mutex
	permission   chan string
	heard        chan<- prompt
	folder       string
	setting      sync.Mutex
	mode         string
}

// prompt is a message as the program got it.
type prompt struct {
	program            *playedProgram // one for each session
	folder, mode, text string
}

var threeModes = []object{
	{"value": "careful", "name": "Careful Hands", "description": "Asks before everything"},
	{"value": "quick", "name": "Quick Hands", "description": "Edits files by itself"},
	{"value": "alone", "name": "Hands Off", "description": "Asks nothing"},
}

func (p *playedProgram) Input() io.WriteCloser { return p.toIt }
func (p *playedProgram) Output() io.ReadCloser { return p.out }
func (p *playedProgram) Stop() error           { _ = p.toIt.Close(); return p.fromIt.Close() }

func play(heard chan<- prompt) *playedProgram {
	p := &playedProgram{permission: make(chan string, 1), heard: heard, mode: "careful"}
	p.in, p.toIt = io.Pipe()
	p.out, p.fromIt = io.Pipe()
	go p.serve()
	return p
}

func (p *playedProgram) write(m object) {
	p.writing.Lock()
	defer p.writing.Unlock()
	m["jsonrpc"] = "2.0"
	line, _ := json.Marshal(m)
	_, _ = p.fromIt.Write(append(line, '\n'))
}

func (p *playedProgram) now() string {
	p.setting.Lock()
	defer p.setting.Unlock()
	return p.mode
}

func (p *playedProgram) goTo(mode string) {
	p.setting.Lock()
	defer p.setting.Unlock()
	p.mode = mode
}

func (p *playedProgram) options() []object {
	return []object{
		{"id": "model", "category": "model", "type": "select", "currentValue": "gemini-pro", "options": []object{{"value": "gemini-pro", "name": "Gemini Pro"}}},
		{"id": "mode", "category": "mode", "type": "select", "currentValue": p.now(), "options": threeModes},
	}
}

func (p *playedProgram) serve() {
	defer p.fromIt.Close()
	lines := bufio.NewScanner(p.in)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var m struct {
			ID     json.RawMessage
			Method string
			Params struct {
				Cwd, ConfigID, Value string
				Prompt               []struct{ Text string }
			}
			Result struct {
				Outcome struct{ OptionID string }
			}
		}
		if json.Unmarshal(lines.Bytes(), &m) != nil {
			continue
		}
		reply := func(result object) { p.write(object{"id": m.ID, "result": result}) }
		switch m.Method {
		case "": // the answer to the only thing it asks
			p.permission <- m.Result.Outcome.OptionID
		case "initialize":
			reply(object{"protocolVersion": 1, "agentCapabilities": object{"sessionCapabilities": object{"close": object{}, "systemPrompt": object{}}}})
		case "session/new":
			p.folder = m.Params.Cwd
			reply(object{"sessionId": "s1", "configOptions": p.options()})
		case "session/set_config_option":
			if m.Params.ConfigID == "mode" {
				p.goTo(m.Params.Value)
			}
			reply(object{"configOptions": p.options()})
		case "session/prompt":
			p.heard <- prompt{p, p.folder, p.now(), m.Params.Prompt[0].Text}
			go func(text string) {
				for word, command := range map[string]string{"touch": "touch a.txt", "sudo": "sudo true"} {
					if strings.HasSuffix(text, word) {
						p.write(object{"id": "ask", "method": "session/request_permission", "params": object{"sessionId": "s1",
							"toolCall": object{"toolCallId": "c1", "kind": "execute", "title": "Run", "rawInput": object{"CommandLine": command}},
							"options":  []object{{"optionId": "allow", "name": "Yes", "kind": "allow_once"}, {"optionId": "deny", "name": "No", "kind": "reject_once"}}}})
						p.say("It got " + <-p.permission + " and went on.")
					}
				}
				if strings.HasSuffix(text, "over") {
					p.goTo("alone")
					p.update(object{"sessionUpdate": "config_option_update", "configOptions": p.options()})
				}
				reply(object{"stopReason": "end_turn"})
			}(m.Params.Prompt[0].Text)
		default:
			if len(m.ID) > 0 {
				reply(object{})
			}
		}
	}
}

func (p *playedProgram) update(what object) {
	p.write(object{"method": "session/update", "params": object{"sessionId": "s1", "update": what}})
}

func (p *playedProgram) say(text string) {
	p.update(object{"sessionUpdate": "agent_message_chunk", "messageId": "m1", "content": object{"type": "text", "text": text}})
}

// withProgram opens Marshal and a page with the played program as the only engine.
func withProgram(t *testing.T) (*root, *page, <-chan prompt) {
	t.Helper()
	programs := alone(t)
	if err := os.WriteFile(filepath.Join(programs, "agy"), nil, 0o700); err != nil { // to be found, never started
		t.Fatal(err)
	}
	heard := make(chan prompt, 9)
	head := engines.New()
	head.StartWith(func(string, []string, string, []string) (engines.Process, error) { return play(heard), nil })
	r := beginWith(t, head, t.TempDir(), t.TempDir())
	return r, visit(t, r), heard
}

// inMode is a page whose permission menu stands on that mode after so many turns.
func inMode(mode string, turns int) func(frame) bool {
	return func(f frame) bool {
		return f.Conversation.Facts.Model.Current == "gemini-pro" && f.Conversation.Facts.Mode.Current == mode &&
			len(f.Thread.Turns) == turns && (turns == 0 || ended(turns)(f))
	}
}

func (p *page) pickMode(f frame, mode string) {
	p.t.Helper()
	p.post("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "request": "mode" + mode, "action": "mode", "provider": f.Marshal.Provider, "value": mode})
}

// The menu has the engine's modes and nothing else. The chosen one is there before
// the first message, a change reaches the open session, and what the engine changes
// itself stays.
func TestPermissionModes(t *testing.T) {
	r, p, heard := withProgram(t)
	defer r.close()
	f := p.until("the start mode of the engine", inMode("careful", 0))
	var menu []string
	for _, o := range f.Conversation.Facts.Mode.Options {
		menu = append(menu, o.ID+": "+o.Name+": "+o.Meaning)
	}
	if want := []string{"careful: Careful Hands: Asks before everything", "quick: Quick Hands: Edits files by itself", "alone: Hands Off: Asks nothing"}; !slices.Equal(menu, want) {
		t.Fatalf("not the engine's modes: %q", menu)
	}

	p.pickMode(f, "quick")
	p.say(p.until("the pick", inMode("quick", 0)), "Begin")
	first := next(t, heard)
	if first.mode != "quick" || first.folder != r.opened.Folder {
		t.Fatalf("not opened in the chosen mode: %+v", first)
	}
	f = p.until("the first reply", inMode("quick", 1))
	p.pickMode(f, "alone")
	p.say(p.until("the second pick", inMode("alone", 1)), "Go on")
	if m := next(t, heard); m.mode != "alone" || m.program != first.program {
		t.Fatalf("the open session did not get the change: %+v", m)
	}
	f = p.until("the second reply", inMode("alone", 2))
	p.pickMode(f, "careful")
	p.say(p.until("the third pick", inMode("careful", 2)), "Go over")
	if m := next(t, heard); m.mode != "careful" || m.program != first.program {
		t.Fatalf("the open session did not get the third mode: %+v", m)
	}
	p.say(p.until("what the engine changed itself", inMode("alone", 3)), "Go on")
	if m := next(t, heard); m.mode != "alone" || m.program != first.program {
		t.Fatalf("the engine was put back: %+v", m)
	}
	p.until("the last reply", inMode("alone", 4))
}

// What the engine changes between two replies is on both windows, and the next message
// follows it.
func TestModeMovesBetweenReplies(t *testing.T) {
	r, p, heard := withProgram(t)
	defer r.close()
	news := r.needsOfTerminal(nil).News(t.Context())
	p.say(p.until("the start mode of the engine", inMode("careful", 0)), "Begin")
	first := next(t, heard)
	p.until("the reply", inMode("careful", 1))
	first.program.goTo("alone")
	first.program.update(object{"sessionUpdate": "config_option_update", "configOptions": first.program.options()})
	f := p.until("the change on the page", inMode("alone", 1))
	for n := next(t, news); n.Kind != terminal.PermissionMoved; n = next(t, news) {
	}
	p.say(f, "Go on")
	if m := next(t, heard); m.mode != "alone" || m.program != first.program {
		t.Fatalf("the next message does not follow: %+v", m)
	}
	p.until("the second reply", inMode("alone", 2))
}

// Marshal gives no answer of its own: with nothing chosen anywhere, each command that
// the engine asks about is a question on the page, and the answer is the user's.
func TestMarshalAnswersNothing(t *testing.T) {
	r, p, _ := withProgram(t)
	defer r.close()
	f := p.until("the engine", inMode("careful", 0))
	for i, c := range []struct {
		word   string
		choice int
		got    string
	}{{"touch", 0, "allow"}, {"sudo", 0, "allow"}, {"sudo", 1, "deny"}} {
		p.say(f, c.word)
		f = p.until("the question", func(f frame) bool { return len(f.Thread.Turns) == i+1 && f.Decision != nil })
		for _, b := range f.Thread.Turns[i].Blocks {
			if strings.HasPrefix(b.Text, "It got ") {
				t.Fatalf("%s was answered before the click: %+v", c.word, b)
			}
		}
		one := f.Decision.Choices[c.choice]
		p.act(f, "choice:"+one.ID+"/"+one.Value, map[string]any{"action": "decide", "choice": one.ID, "value": one.Value, "cardRevision": f.Decision.Revision, "planDigest": ""})
		f = p.until("the reply after the click", ended(i+1))
		if last := f.Thread.Turns[i].Blocks; last[len(last)-1].Text != "It got "+c.got+" and went on." {
			t.Fatalf("%s: not the answer of the user: %+v", c.word, last)
		}
	}
}

// Settings offers the same modes, and a new conversation shows the one chosen there
// and is opened in it. The conversation that is open already stays as it is.
func TestStartModeOfSettings(t *testing.T) {
	r, p, heard := withProgram(t)
	defer r.close()
	p.say(p.until("the start mode of the engine", inMode("careful", 0)), "Begin")
	if m := next(t, heard); m.mode != "careful" {
		t.Fatalf("not the engine's own start mode: %+v", m)
	}
	p.until("the reply", inMode("careful", 1))
	p.do("settings", "reload", map[string]any{}) // as the page does when Settings opens
	f := p.until("the engine's modes in Settings", func(f frame) bool {
		return inMode("careful", 1)(f) && f.has("permissions", "Quick Hands")
	})
	option := f.option(t, "permissions", "Quick Hands")
	for _, g := range f.Places.Settings.Groups {
		for _, s := range g.Settings {
			if s.ID == "permissions" && (len(s.Parts) != 1 || s.Parts[0].Title != "Antigravity" || len(s.Parts[0].Options) != 3 ||
				!s.Parts[0].Options[0].Chosen || s.Parts[0].About[option] != "Edits files by itself") {
				t.Fatalf("not the engine's modes in Settings: %+v", s)
			}
		}
	}
	p.do("settings", "set", map[string]any{"id": "permissions", "option": option})
	p.say(f, "Go on")
	if m := next(t, heard); m.mode != "careful" {
		t.Fatalf("the setting changed an open conversation: %+v", m)
	}
	f = p.until("the second reply", inMode("careful", 2))
	p.conversation(f, "new", "")
	p.say(p.until("the new conversation in the mode of Settings", inMode("quick", 0)), "Another matter")
	if m := next(t, heard); m.mode != "quick" {
		t.Fatalf("not opened in the mode of Settings: %+v", m)
	}
	list, _, err := r.needsOfTerminal(nil).Engines(t.Context())
	if err != nil || len(list) != 1 || list[0].UsualPermission != "quick" || len(list[0].Permissions) != 3 || list[0].Permissions[2].About != "Asks nothing" {
		t.Fatalf("not in the terminal window: %+v %v", list, err)
	}
	// Without the choice of the page the root gives the same one.
	for e := range r.needsOfTerminal(nil).Send(t.Context(), terminal.Message{Text: "From the terminal"}) {
		if e.Kind == terminal.Failed {
			t.Fatal(e.Text)
		}
	}
	for m := next(t, heard); ; m = next(t, heard) {
		if strings.HasSuffix(m.text, "From the terminal") {
			if m.mode != "quick" {
				t.Fatalf("not opened in the mode of Settings: %+v", m)
			}
			break
		}
	}
}

// Nothing follows the end of a reply. What the engine changes after it is told first
// in the next one.
func TestModeAfterTheEnd(t *testing.T) {
	r, engine := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	engine.mode.Store("asks")
	one := r.newTalk()
	one.session = "session-1"
	one.knows("asks")
	in := make(chan engines.Event)
	out := r.withModes(one, in)
	in <- engines.Event{Kind: engines.KindFinished}
	if e := next(t, out); e.Kind != conversation.Finished {
		t.Fatalf("not the end: %+v", e)
	}
	engine.mode.Store("plans")
	one.wake(engines.Modes{})
	select {
	case e := <-out:
		t.Fatalf("this follows the end: %+v", e)
	case <-time.After(100 * time.Millisecond):
	}
	close(in)
	if e, more := <-out; more {
		t.Fatalf("this follows the end: %+v", e)
	}
	in = make(chan engines.Event)
	defer close(in)
	if e := next(t, r.withModes(one, in)); e.Kind != conversation.ModeChanged || e.PermissionMode != "plans" {
		t.Fatalf("the change is lost: %+v", e)
	}
}
