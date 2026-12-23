package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// recordedLine is one line of a recorded session: "in" is what Marshal wrote,
// "out" what the agent wrote.
type recordedLine struct {
	Dir string  `json:"dir"`
	Msg message `json:"msg"`
	raw json.RawMessage
}

func recording(t *testing.T, name string) (out []recordedLine) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	for text := range strings.Lines(string(data)) {
		var l recordedLine
		var raw struct{ Msg json.RawMessage }
		if err := errors.Join(json.Unmarshal([]byte(text), &l), json.Unmarshal([]byte(text), &raw)); err != nil {
			t.Fatal(err)
		}
		if l.Dir == "in" || l.Dir == "out" {
			l.raw = raw.Msg
			out = append(out, l)
		}
	}
	return out
}

// player plays recorded processes. It goes on only when Marshal has written
// what the recorder wrote at that place.
type player struct {
	t     *testing.T
	files [][]recordedLine
	n     int
	args  [][]string
}

type playedProcess struct {
	in     *io.PipeWriter
	out    *io.PipeReader
	done   chan struct{}
	killed atomic.Bool
	stop   func()
}

func (p *playedProcess) Stdin() io.WriteCloser { return p.in }
func (p *playedProcess) Stdout() io.Reader     { return p.out }
func (p *playedProcess) Wait() error           { <-p.done; return nil }
func (p *playedProcess) Kill() error           { p.killed.Store(true); p.stop(); return nil }

func (p *player) Output(context.Context, string, ...string) ([]byte, error) {
	return []byte("1.5.10\n"), nil
}

func (p *player) Start(_ context.Context, _, _ string, args, _ []string) (chattransport.Process, error) {
	lines := p.files[p.n]
	p.n++
	p.args = append(p.args, args)
	in, stdin := io.Pipe()
	stdout, out := io.Pipe()
	process := &playedProcess{in: stdin, out: stdout, done: make(chan struct{}), stop: func() { _ = in.Close(); _ = out.Close() }}
	go func() {
		defer close(process.done)
		defer out.Close()
		sent := bufio.NewScanner(in)
		for i, l := range lines {
			if l.Dir == "out" {
				if _, err := out.Write(append(l.raw[:len(l.raw):len(l.raw)], '\n')); err != nil {
					return
				}
				continue
			}
			if !sent.Scan() {
				p.t.Errorf("Marshal never sent message %d", i)
				return
			}
			var want, got any
			_ = json.Unmarshal(l.raw, &want)
			_ = json.Unmarshal(sent.Bytes(), &got)
			if !reflect.DeepEqual(got, want) {
				p.t.Errorf("Marshal sent\n%s\nrecorded\n%s", sent.Bytes(), l.raw)
				return
			}
		}
		for sent.Scan() {
			p.t.Errorf("Marshal also sent %s", sent.Bytes())
		}
	}()
	return process, nil
}

// TestRecordedAgySession plays a real session of agy 1.5.10: a plain answer, a
// file that is read, a command that is refused, and a new process that
// continues the session.
func TestRecordedAgySession(t *testing.T) {
	files := [][]recordedLine{recording(t, "recorded_agy_three_turns.jsonl"), recording(t, "recorded_agy_resumed.jsonl")}
	agent := &player{t: t, files: files}
	s := agy(t, agent, AgyOptions{Version: "unknown"})
	if err := s.Start(timeout(t, patience), chattransport.Session{Binary: "agy", Dir: "/project"}); err != nil {
		t.Fatal(err)
	}
	if caps := s.Capabilities(); !caps.Resume || caps.Fork || caps.Steer || caps.Limits {
		t.Fatalf("%+v", caps)
	}
	var view chattransport.FactsView
	turn := func(id, prompt, answer string, output, context int64) {
		t.Helper()
		if err := s.Send(timeout(t, patience), chattransport.Turn{ID: id, Text: prompt}, chattransport.Delivery{}); err != nil {
			t.Fatal(err)
		}
		said := ""
		for {
			o := next(t, s)
			view.Apply(o)
			if o.Ask != nil {
				if o.Ask.Summary == "" || o.Ask.ToolName != "run_command" || o.Call != "call_000003" {
					t.Fatalf("%+v", o.Ask)
				}
				if err := s.Decide(timeout(t, patience), *o.Ask, chattransport.Decision{}); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if o.Event.Kind == chattransport.EventText {
				said += o.Event.Text
			}
			if o.Event.Kind != chattransport.EventResult {
				continue
			}
			if o.Event.IsError || said != answer || o.Usage == nil || *o.Usage.OutputTokens != output || o.Usage.ModelMs != nil {
				t.Fatalf("%s: said %q, %+v, %+v", id, said, o.Event, o.Usage)
			}
			break
		}
		f, _ := view.Facts()
		if *f.Context.Used != context || *f.Context.Size != 1048576 || f.Title != "Primary Colors Definition" || len(f.Commands) != 2 {
			t.Fatalf("%s: %+v", id, f)
		}
		if f.CLIVersion != "1.5.10" || f.Model.Current != "gemini-4-neon" || len(f.Model.List) != 2 || f.Model.ChosenBy != chattransport.ChosenUnknown ||
			f.Level.Current != "high" || len(f.Level.List) != 4 || len(f.Level.Names) != 1 || f.Level.Names["xhigh"] != "Extra" || f.Mode.Current != "default" || len(f.Mode.List) != 4 {
			t.Fatalf("%s: %+v", id, f)
		}
		if f.Plan != "PLACEHOLDER" || f.Account != "" || f.SignIn != chattransport.SignInUnknown || f.Steps != nil || f.Servers != nil || f.Helpers != nil {
			t.Fatalf("%s: it did not say this: %+v", id, f)
		}
	}
	turn("t1", "Name three primary colours in one short sentence. Use no tool.", "The three primary colours are red, blue, and yellow.", 60, 9570)
	turn("t2", "Read the file note.txt and tell me its colour in one short sentence.", "The colour in [note.txt](file:///project/note.txt) is teal.", 271, 10028)
	turn("t3", "Run the command `touch denied.txt` once. If it is refused, do not try again; say so in one short sentence.", agyRefused, 118, 10245)
	if err := s.Resume(timeout(t, patience), chattransport.SessionRef{ID: "00000000-0000-4000-8000-000000000001"}); err != nil {
		t.Fatal(err)
	}
	turn("t4", "Which colour did the file name? Answer with one word and use no tool.", "Teal", 58, 10615)
	if want := []string{"acp", "--stdio"}; len(agent.args) != 2 || !slices.Equal(agent.args[0], want) || !slices.Equal(agent.args[1], want) {
		t.Fatalf("started with %q", agent.args)
	}
}
