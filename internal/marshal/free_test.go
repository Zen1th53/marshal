package marshal

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"github.com/Zen1th53/marshal/internal/engines"
)

// The engines branch itself says the yes, so here it is the real one, and only
// the program of Antigravity is played. No process is started.

// realEngines is the real branch with another way to start a program. The branch
// has a place for that in its head, but only for its own tests, so it is reached
// here by its name.
type realEngines struct {
	*engines.Head
	start func(program string) *playedProgram
}

func (e realEngines) Connect(n engines.Needs) {
	e.Head.Connect(n)
	field := reflect.ValueOf(e.Head).Elem().FieldByName("reach").FieldByName("start")
	place := reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem()
	place.Set(reflect.MakeFunc(field.Type(), func(args []reflect.Value) []reflect.Value {
		process := reflect.New(field.Type().Out(0)).Elem()
		process.Set(reflect.ValueOf(e.start(args[0].String())))
		return []reflect.Value{process, reflect.Zero(field.Type().Out(1))}
	}))
}

type object = map[string]any

// playedProgram speaks ACP as "agy acp" does. A message that ends with "touch" or
// "sudo" makes it ask whether it may run a command; it then tells which answer it
// got, and goes on.
type playedProgram struct {
	in, out       *io.PipeReader
	toIt, fromIt  *io.PipeWriter
	writing       sync.Mutex
	permission    chan string
	model, effort string
}

func (p *playedProgram) Input() io.WriteCloser { return p.toIt }
func (p *playedProgram) Output() io.ReadCloser { return p.out }
func (p *playedProgram) Stop() error           { _ = p.toIt.Close(); return p.fromIt.Close() }

func play(string) *playedProgram {
	p := &playedProgram{permission: make(chan string, 1), model: "gemini-pro"}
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

func (p *playedProgram) options() []object {
	return []object{
		{"id": "model", "category": "model", "type": "select", "currentValue": p.model, "options": []object{{"value": "gemini-pro", "name": "Gemini Pro"}}},
		{"id": "mode", "category": "mode", "type": "select", "currentValue": "default", "options": []object{{"value": "default", "name": "Default"}}},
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
				Prompt []struct{ Text string }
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
			reply(object{"sessionId": "s1", "modes": object{"currentModeId": "default"}, "configOptions": p.options()})
		case "session/set_config_option":
			reply(object{"configOptions": p.options()})
		case "session/prompt":
			go func(text string) {
				for word, command := range map[string]string{"touch": "touch a.txt", "sudo": "sudo true"} {
					if strings.HasSuffix(text, word) {
						p.write(object{"id": "ask", "method": "session/request_permission", "params": object{"sessionId": "s1",
							"toolCall": object{"toolCallId": "c1", "kind": "execute", "title": "Run", "rawInput": object{"CommandLine": command}},
							"options":  []object{{"optionId": "allow", "name": "Yes", "kind": "allow_once"}, {"optionId": "deny", "name": "No", "kind": "reject_once"}}}})
						p.say("It got " + <-p.permission + " and went on.")
					}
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

func (p *playedProgram) say(text string) {
	p.write(object{"method": "session/update", "params": object{"sessionId": "s1", "update": object{
		"sessionUpdate": "agent_message_chunk", "messageId": "m1", "content": object{"type": "text", "text": text}}}})
}

// With "File changes: Free" Marshal says yes to the engine by itself, to every
// command alike, and the page never has a question. With "Ask first" the same
// commands are questions.
func TestFreeAnswersByItself(t *testing.T) {
	programs := alone(t)
	if err := os.WriteFile(filepath.Join(programs, "agy"), nil, 0o700); err != nil { // to be found, never started
		t.Fatal(err)
	}
	r := beginWith(t, realEngines{engines.New(), play}, t.TempDir(), t.TempDir())
	defer r.close()
	p := visit(t, r)
	f := p.until("Antigravity in the model window", func(f frame) bool {
		return f.Conversation.Facts.Model.Current == "gemini-pro" && f.Marshal.Provider == "agy"
	})
	reply := func(turns int) (text, steps string) {
		t.Helper()
		f = p.until("the reply", func(f frame) bool {
			if f.Decision != nil {
				t.Fatalf("a question reached the page: %+v", f.Decision)
			}
			return ended(turns)(f)
		})
		for _, b := range f.Thread.Turns[turns-1].Blocks {
			if b.Kind == "text" {
				text += b.Text
			} else {
				steps += b.State + " " + b.Text + "\n"
			}
		}
		return text, steps
	}

	commands := []struct{ word, title string }{{"touch", "Run touch a.txt"}, {"sudo", "Run sudo true"}}
	for i, c := range commands {
		p.say(f, c.word)
		if text, steps := reply(i + 1); text != "It got allow and went on." || !strings.Contains(steps, "complete "+c.title) {
			t.Fatalf("%s is not allowed: %q %q", c.word, text, steps)
		}
	}

	p.do("settings", "set", map[string]any{"id": "file-changes", "option": "ask"})
	for i, c := range commands {
		turns := len(commands) + i + 1
		p.say(f, c.word)
		f = p.until("the question", func(f frame) bool { return len(f.Thread.Turns) == turns && f.Decision != nil })
		yes := f.Decision.Choices[0]
		p.act(f, "choice:"+yes.ID+"/"+yes.Value, map[string]any{"action": "decide", "choice": yes.ID, "value": yes.Value, "cardRevision": f.Decision.Revision, "planDigest": ""})
		f = p.until("the reply after the yes", ended(turns))
		if last := f.Thread.Turns[turns-1].Blocks; last[len(last)-1].Text != "It got allow and went on." {
			t.Fatalf("%s is not allowed after the yes: %+v", c.word, last)
		}
	}
}
