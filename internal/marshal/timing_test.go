package marshal

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
)

// How long things take from the press on Send to the page, measured with a program of
// Antigravity that is played: it writes down when it sent each thing, which the played
// engine of MARSHAL_PLAYED_ENGINE cannot tell. All branches are the real ones.

// soon is how long anything may take from the engine to the page's stream.
const soon = 250 * time.Millisecond

// slowAgy speaks ACP over pipes, with the pauses of a real program.
type slowAgy struct {
	in, out      *io.PipeReader
	toIt, fromIt *io.PipeWriter
	mu           sync.Mutex
	st           *stage
	n            int
	model, level string
	open         time.Time // its session
}

type stage struct {
	mu                  sync.Mutex
	hello, news, option time.Duration
	list                chan struct{} // when it is there, the models are told only after it is closed
	folder              string
	starts              int // of the program, for whatever
	sessions            int // that were opened in the project
	sent                map[string]time.Time
	prompts             []arrival
}

type arrival struct{ at, open time.Time } // when it came, and since when its session was open

func (p *slowAgy) Input() io.WriteCloser { return p.toIt }

func (p *slowAgy) Output() io.ReadCloser { return p.out }

func (p *slowAgy) Stop() error { p.toIt.Close(); return p.fromIt.Close() }

func (p *slowAgy) write(m object) {
	p.mu.Lock()
	defer p.mu.Unlock()
	m["jsonrpc"] = "2.0"
	b, _ := json.Marshal(m)
	p.fromIt.Write(append(b, '\n'))
}

func (p *slowAgy) opts() []object {
	return []object{
		{"id": "model", "category": "model", "type": "select", "currentValue": p.model, "options": []object{{"value": "neon", "name": "Neon"}, {"value": "hydrogen", "name": "Hydrogen"}}},
		{"id": "thought_level", "category": "thought_level", "type": "select", "currentValue": p.level, "options": []object{{"value": "low", "name": "Low"}, {"value": "medium", "name": "Medium"}}},
	}
}

// tell sends an update, and notes the moment under a name.
func (p *slowAgy) tell(name string, update object) {
	p.st.mu.Lock()
	p.st.sent[name] = time.Now()
	p.st.mu.Unlock()
	p.write(object{"method": "session/update", "params": object{"sessionId": "s1", "update": update}})
}

func (p *slowAgy) chunk(text string) {
	p.tell(text, object{"sessionUpdate": "agent_message_chunk", "messageId": "m", "content": object{"type": "text", "text": text}})
}

func (p *slowAgy) serve() {
	defer p.fromIt.Close()
	lines := bufio.NewScanner(p.in)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var m struct {
			ID     json.RawMessage
			Method string
			Params struct {
				Cwd, ConfigID, Value, SessionID string
				McpServers                      []any
				Prompt                          []struct{ Text string }
			}
		}
		if json.Unmarshal(lines.Bytes(), &m) != nil {
			continue
		}
		reply := func(o object) { p.write(object{"id": m.ID, "result": o}) }
		switch m.Method {
		case "initialize":
			time.Sleep(p.st.hello)
			reply(object{"protocolVersion": 1, "agentCapabilities": object{"sessionCapabilities": object{"close": object{}, "resume": object{}, "systemPrompt": object{}}}})
		case "session/new", "session/resume":
			if m.Params.Cwd == p.st.folder {
				p.st.mu.Lock()
				p.st.sessions++
				p.st.sent["session"] = time.Now()
				p.st.mu.Unlock()
				time.Sleep(p.st.news)
			} else if p.st.list != nil {
				select {
				case <-p.st.list:
				case <-time.After(patience):
				}
			}
			p.open = time.Now()
			reply(object{"sessionId": "s1", "configOptions": p.opts()})
		case "session/set_config_option":
			time.Sleep(p.st.option)
			if m.Params.ConfigID == "model" {
				p.model = m.Params.Value
			} else {
				p.level = m.Params.Value
			}
			reply(object{"configOptions": p.opts()})
		case "session/close":
			reply(object{})
		case "session/prompt":
			text := m.Params.Prompt[0].Text
			p.st.mu.Lock()
			p.st.prompts = append(p.st.prompts, arrival{time.Now(), p.open})
			p.st.mu.Unlock()
			go func() {
				switch {
				case strings.HasSuffix(text, "long"):
					for i := range 20 {
						time.Sleep(150 * time.Millisecond)
						p.chunk(fmt.Sprintf("piece%02d ", i))
					}
				case strings.HasSuffix(text, "slowly"):
					time.Sleep(800 * time.Millisecond)
					p.tell("thought", object{"sessionUpdate": "agent_thought_chunk", "messageId": "t", "content": object{"type": "text", "text": "First the tests"}})
					time.Sleep(600 * time.Millisecond)
					p.tell("step", object{"sessionUpdate": "tool_call", "toolCallId": "c1", "kind": "execute", "title": "Run", "status": "in_progress", "rawInput": object{"CommandLine": "ls notes"}})
					time.Sleep(600 * time.Millisecond)
					p.tell("step done", object{"sessionUpdate": "tool_call_update", "toolCallId": "c1", "status": "completed"})
					time.Sleep(400 * time.Millisecond)
					p.chunk("Here it is.")
				default:
					time.Sleep(300 * time.Millisecond)
					p.chunk("short ")
				}
				reply(object{"stopReason": "end_turn"})
			}()
		default:
			if len(m.ID) > 0 {
				reply(object{})
			}
		}
	}
}

func timed(t *testing.T, st *stage) (*root, *page) {
	t.Helper()
	r := timedRoot(t, st)
	return r, visit(t, r)
}

func timedRoot(t *testing.T, st *stage) *root {
	t.Helper()
	programs := alone(t)
	if err := os.WriteFile(filepath.Join(programs, "agy"), nil, 0o700); err != nil { // to be found, never started
		t.Fatal(err)
	}
	st.sent = map[string]time.Time{}
	head := engines.New()
	head.StartWith(func(string, []string, string, []string) (engines.Process, error) {
		p := &slowAgy{st: st, model: "neon", level: "medium"}
		st.mu.Lock()
		st.starts++
		p.n = st.starts
		st.mu.Unlock()
		p.in, p.toIt = io.Pipe()
		p.out, p.fromIt = io.Pipe()
		go p.serve()
		return p, nil
	})
	folder := t.TempDir()
	folder, _ = filepath.EvalSymlinks(folder)
	st.folder = folder
	r := beginWith(t, head, folder, t.TempDir())
	if st.folder != r.opened.Folder { // the program reads it already
		t.Fatalf("the project is in %q", r.opened.Folder)
	}
	return r
}

func usesNeon(f frame) bool { return f.Conversation.Facts.Model.Current == "neon" }

// opened is how many sessions were opened in the project; the lists of models are asked elsewhere.
func (s *stage) opened() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions
}

func (s *stage) when(name string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sent[name]
}

// taken waits until the n-th message has reached the engine. That it needed no start is told by the
// time since when its session was open, and not by the time that it took: it is saved before, and on
// a busy disk that can take a second.
func (s *stage) taken(t *testing.T, n int) arrival {
	t.Helper()
	for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		s.mu.Lock()
		if len(s.prompts) > n {
			defer s.mu.Unlock()
			return s.prompts[n]
		}
		s.mu.Unlock()
	}
	t.Fatalf("message %d never reached the engine", n)
	return arrival{}
}

// ready waits until the engine that was opened early waits for a message.
func (s *stage) ready(t *testing.T, r *root, sessions int) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if s.opened() >= sessions {
			time.Sleep(s.news + 300*time.Millisecond) // the rest of its start
			return
		}
	}
	t.Fatalf("no engine was opened early: %d", s.opened())
}

// Every single piece is in the page's stream soon after the engine sent it.
func TestPiecesReachThePageInTime(t *testing.T) {
	st := &stage{}
	r, p := timed(t, st)
	defer r.close()
	p.say(p.until("the models", usesNeon), "long")
	came := map[string]time.Time{}
	p.until("the reply", func(f frame) bool {
		if len(f.Thread.Turns) == 1 {
			for _, piece := range strings.Fields(said(f)) {
				if came[piece].IsZero() {
					came[piece] = f.at
				}
			}
		}
		return ended(1)(f)
	})
	var latest time.Duration
	for i := range 20 {
		piece := fmt.Sprintf("piece%02d", i)
		if came[piece].IsZero() {
			t.Fatalf("%s never came", piece)
		}
		late := came[piece].Sub(st.when(piece + " "))
		if latest = max(latest, late); late > soon {
			t.Errorf("%s was %v late", piece, late)
		}
	}
	t.Logf("the latest piece came after %v", latest)
}

// From the press on, the page says what really happens: that the engine starts, that its first
// word is waited for, and that it thinks only once it does.
func TestTrueWordsFromTheInstantOfSend(t *testing.T) {
	st := &stage{news: time.Second}
	r, p := timed(t, st)
	defer r.close()
	f := p.until("the models", usesNeon)
	began := time.Now()
	p.say(f, "slowly")
	type word struct {
		does string
		at   time.Time
	}
	var words []word
	var step, text time.Time
	p.until("the reply", func(f frame) bool {
		if len(f.Thread.Turns) == 1 && !ended(1)(f) {
			if now := f.Thread.Turns[0].Does; len(words) == 0 || words[len(words)-1].does != now {
				words = append(words, word{now, f.at})
			}
		}
		if step.IsZero() && strings.Contains(f.raw, "ls notes") {
			step = f.at
		}
		if text.IsZero() && strings.Contains(f.raw, "Here it is.") {
			text = f.at
		}
		return ended(1)(f)
	})
	first := func(begins string) time.Time {
		t.Helper()
		for _, w := range words {
			if strings.HasPrefix(w.does, begins) {
				return w.at
			}
		}
		t.Fatalf("it never said %q: %+v", begins, words)
		return time.Time{}
	}
	sent := st.taken(t, 0).at
	for _, c := range []struct {
		what       string
		came, from time.Time
	}{
		{"anything", words[0].at, began},
		// Not since Send: the message is saved first, and on a busy disk that can take a second.
		{"the start of the engine", first("Starting Antigravity"), st.when("session")},
		{"the wait for the first word", first("Waiting for the first word of Antigravity"), sent},
		{"that it thinks", first("Thinking"), st.when("thought")},
		{"the step", step, st.when("step")},
		{"that it is waited for again", first("Waiting for Antigravity to go on"), st.when("step done")},
		{"the text", text, st.when("Here it is.")},
	} {
		if late := c.came.Sub(c.from); late > soon {
			t.Errorf("%s came after %v", c.what, late)
		}
	}
	t.Logf("told %v after Send and %v after the engine was asked", first("Starting Antigravity").Sub(began), first("Starting Antigravity").Sub(st.when("session")))
	for _, w := range words {
		if w.does == "" || strings.HasPrefix(w.does, "Thinking") && w.at.Before(st.when("thought")) {
			t.Errorf("not true at that moment: %q in %+v", w.does, words)
		}
	}
}

// A first message that leaves before the engine has told its models does not cost the second
// one a new start of the engine.
func TestSecondMessageNeedsNoNewStart(t *testing.T) {
	st := &stage{list: make(chan struct{}), news: time.Second}
	r, p := timed(t, st)
	defer r.close()
	f := p.until("the engine", func(f frame) bool { return f.Marshal.Provider == "agy" && f.Conversation.Facts.Model.Current == "" })
	p.say(f, "one")
	close(st.list) // the page was seen without the models, however slow this computer is
	if f = p.until("the first reply", ended(1)); !usesNeon(f) {
		f = p.until("the models", usesNeon)
	}
	had, began := st.opened(), time.Now()
	p.say(f, "two")
	if open := st.taken(t, 1).open; !open.Before(began) {
		t.Errorf("the second message waited for a session that was opened %v after it", open.Sub(began))
	}
	p.until("the second reply", ended(2))
	if now := st.opened(); now != had || had != 1 {
		t.Errorf("%d sessions, and %d before the second message", now, had)
	}
}

// The engine of a new conversation is open before its first message: when Marshal starts, after
// a change of a setting, and for the next conversation too.
func TestFirstMessageNeedsNoStart(t *testing.T) {
	st := &stage{news: time.Second}
	r, p := timed(t, st)
	r.beside.Go(r.openEarly) // as in root.show
	f := p.until("the models", usesNeon)
	st.ready(t, r, 1)
	if err := r.settings.Set(t.Context(), "appearance", "dark"); err != nil {
		t.Fatal(err)
	}
	st.ready(t, r, 2)
	for turn, text := range []string{"one", "another matter"} {
		began := time.Now()
		p.say(f, text)
		if open := st.taken(t, turn).open; !open.Before(began) {
			t.Errorf("%q waited for a session that was opened %v after it", text, open.Sub(began))
		}
		f = p.until("the reply", ended(1))
		if strings.Contains(f.raw, "Starting Antigravity") {
			t.Error("it says that the engine starts")
		}
		st.ready(t, r, 3+turn) // the one for the next new conversation
		if now := st.opened(); now != 3+turn {
			t.Errorf("%d sessions were opened after %q", now, text)
		}
		if turn > 0 {
			break
		}
		p.conversation(f, "new", "")
		f = p.until("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 && usesNeon(f) })
	}
	began := time.Now()
	if r.close(); time.Since(began) > 5*time.Second {
		t.Errorf("Marshal took %v to close", time.Since(began))
	}
}

// The permission mode that is chosen before the first message holds in the engine that was
// opened before the choice.
func TestModeIsChosenAfterTheEarlyStart(t *testing.T) {
	r, p, heard := withProgram(t)
	defer r.close()
	r.beside.Go(r.openEarly)
	f := p.until("the modes", inMode("careful", 0))
	for end := time.Now().Add(5 * time.Second); len(r.talks.all()) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("nothing was opened early")
		}
	}
	p.pickMode(f, "quick")
	p.say(p.until("the chosen mode", inMode("quick", 0)), "Begin")
	if m := next(t, heard); m.mode != "quick" {
		t.Fatalf("it works in %q", m.mode)
	}
}

// A browser has six connections to one address, and each page keeps one. With seven pages open
// a message still goes out, because pages that nobody sees give theirs back.
func TestSeventhPageCanSend(t *testing.T) {
	st := &stage{}
	r := timedRoot(t, st)
	defer r.close()
	link, err := r.window.Link()
	if err != nil {
		t.Fatal(err)
	}
	browser := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 6}}
	defer browser.CloseIdleConnections()
	seen := visitWith(t, link, browser)
	f := seen.until("the models", usesNeon)
	for i := range 6 { // the others are behind it
		opening, stop := context.WithTimeout(t.Context(), 3*time.Second)
		q, _ := http.NewRequestWithContext(opening, "GET", seen.base+"/api/events", nil)
		q.Header.Set("Authorization", "Bearer "+seen.bearer)
		stream, err := browser.Do(q)
		if err != nil {
			stop()
			t.Fatalf("page %d does not open: %v", i+2, err)
		}
		go func() {
			defer stop()
			defer stream.Body.Close()
			lines := bufio.NewScanner(stream.Body)
			lines.Buffer(nil, 1<<20)
			for lines.Scan() {
				if lines.Text() == "event: rest" {
					return // as the page does when nobody sees it
				}
			}
		}()
	}
	began := time.Now()
	seen.say(f, "one")
	if took := time.Since(began); took > time.Second {
		t.Errorf("Send waited %v for a connection", took)
	}
	seen.until("the reply on the page that is seen", ended(1))
}
