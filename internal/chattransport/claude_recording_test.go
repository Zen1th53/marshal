package chattransport_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/usage"
)

// recordedTurn is what the driver put on the stream for one owner turn.
type recordedTurn struct {
	texts   []string
	results map[string]string // of tool calls, by the name of the tool
	usage   *chattransport.Usage
}

// recordedPlay is what came out of one recording.
type recordedPlay struct {
	driver *chattransport.ClaudeSession
	turns  []recordedTurn
	// facts are the reports in order, with the number of turns begun so far.
	facts []recordedFacts
}

type recordedFacts struct {
	turns int
	chattransport.Facts
}

// playFunctions plays testdata/recorded_claude_functions.jsonl. The driver has
// to write every recorded line itself, in the same order. See the .md file.
func playFunctions(t *testing.T) recordedPlay {
	t.Helper()
	home := t.TempDir() // limits and speeds of a recording must not reach the real cache
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	r := newScriptedClaude(t, 1)
	t.Cleanup(func() { _ = r.driver.Close() })
	r.answers = func(scriptedRequest) (string, bool) { return "", false }
	ctx := t.Context()
	if err := r.driver.Start(ctx, launchSession()); err != nil {
		t.Fatal(err)
	}

	play := recordedPlay{driver: r.driver}
	asks, over := make(chan chattransport.Observation, 8), make(chan struct{})
	go func() {
		defer close(over)
		tools := map[string]string{}
		for o := range r.driver.Events() {
			if o.Ask != nil {
				asks <- o
				continue
			}
			var turn *recordedTurn
			if len(play.turns) > 0 {
				turn = &play.turns[len(play.turns)-1]
			}
			switch o.Event.Kind {
			case chattransport.EventSession:
				play.turns = append(play.turns, recordedTurn{results: map[string]string{}})
			case chattransport.EventFacts:
				play.facts = append(play.facts, recordedFacts{len(play.turns), *o.Facts})
			case chattransport.EventText:
				turn.texts = append(turn.texts, o.Event.Text)
			case chattransport.EventToolUse:
				tools[o.Event.ToolID] = o.Event.ToolName
			case chattransport.EventToolResult:
				turn.results[tools[o.Event.ToolID]] = o.Event.Text
			case chattransport.EventResult:
				turn.usage = o.Usage
			case chattransport.EventExit:
				return
			}
		}
	}()

	written := 0
	wrote := func(want json.RawMessage) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
			r.mu.Lock()
			line := ""
			if len(r.inputs) > written {
				line = r.inputs[written]
			}
			r.mu.Unlock()
			if line == "" {
				if time.Now().After(deadline) {
					t.Fatalf("the driver did not write %.300s", want)
				}
				continue
			}
			written++
			var a, b any
			if json.Unmarshal(want, &a) != nil || json.Unmarshal([]byte(line), &b) != nil || !reflect.DeepEqual(a, b) {
				t.Fatalf("recorded %.300s\ndriver   %.300s", want, line)
			}
			return
		}
	}
	calls := make(chan error, 16)
	sent := 0
	var waiting []chan json.RawMessage
	for _, l := range recording(t, "recorded_claude_functions.jsonl") {
		switch l.Dir {
		case "out":
			if _, err := r.current().in.Write(append(slices.Clone(l.Msg), '\n')); err != nil {
				t.Fatal(err)
			}
		case "in":
			var m struct {
				UUID    string
				Request struct{ Subtype, Mode string }
				Message struct {
					Content []struct {
						Text   string
						Source struct{ Data string }
					}
				}
			}
			if err := json.Unmarshal(l.Msg, &m); err != nil {
				t.Fatal(err)
			}
			switch {
			case m.UUID != "":
				content, how := m.Message.Content, chattransport.Delivery{}
				if len(content) == 3 {
					data, _ := base64.StdEncoding.DecodeString(content[1].Source.Data)
					how.Attachments = []chattransport.Attachment{{Name: strings.TrimPrefix(content[0].Text, "Attached picture: "), MediaType: "image/png", Data: data}}
				}
				sent++
				go func() {
					calls <- r.driver.Send(ctx, chattransport.Turn{ID: m.UUID, Text: content[len(content)-1].Text}, how)
				}()
			case m.Request.Subtype == "set_permission_mode":
				sent++
				go func() { calls <- pick(r, chattransport.OptionMode, m.Request.Mode) }()
			}
			wrote(l.Msg)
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
			a, got := m.Params.Arguments, make(chan json.RawMessage, 1)
			waiting = append(waiting, got)
			go func() {
				d, _ := r.driver.Asker(1).Ask(ctx, chattransport.PermissionAsk{ID: a.ID, ToolName: a.Tool, Input: a.Input})
				got <- chattransport.ClaudePermissionResult(a.Input, d)
			}()
		case "answer":
			var o chattransport.Observation
			select {
			case o = <-asks:
			case <-time.After(10 * time.Second):
				t.Fatal("the request did not reach the owner")
			}
			var err error
			if len(o.Questions) > 0 {
				err = chattransport.AnswerQuestions(ctx, r.driver, *o.Ask, []chattransport.Answer{{Question: "1", Values: []string{"Medium"}}})
			} else {
				err = r.driver.Decide(ctx, *o.Ask, chattransport.Decision{Allow: true})
			}
			if err != nil {
				t.Fatal(err)
			}
			var m struct {
				Result struct{ Content []struct{ Text string } }
			}
			var want, got any
			if json.Unmarshal(l.Msg, &m) != nil || len(m.Result.Content) != 1 || json.Unmarshal([]byte(m.Result.Content[0].Text), &want) != nil ||
				json.Unmarshal(<-waiting[0], &got) != nil || !reflect.DeepEqual(want, got) {
				t.Fatalf("answer %v, recorded %s", got, l.Msg)
			}
			waiting = waiting[1:]
		}
	}
	for range sent {
		if err := <-calls; err != nil {
			t.Fatal(err)
		}
	}
	r.current().end("") // the exit is the last thing on the stream
	select {
	case <-over:
	case <-time.After(10 * time.Second):
		t.Fatal("the stream did not end")
	}
	if len(play.turns) != 6 {
		t.Fatalf("%d turns", len(play.turns))
	}
	return play
}

// A real session with a picture, a change of the mode, a question, /context, a
// search for tools and a helper.
func TestClaudeSessionPlaysItsFunctions(t *testing.T) {
	play := playFunctions(t)

	t.Run("speed", func(t *testing.T) {
		// /context reports no model time. The reply after it is counted alone.
		for i, want := range [][2]int64{{6, 1147}, {312, 4012}, {159, 2401}, {}, {478, 5316}, {485, 6185}} {
			got := play.turns[i].usage
			if want[0] == 0 {
				if got != nil {
					t.Errorf("turn %d used %d tokens in %d ms, but no model", i+1, *got.OutputTokens, *got.ModelMs)
				}
				continue
			}
			wantUsage(t, "turn", got, want[0], want[1])
		}
		if rate, replies, ok := usage.ClaudeTurnRate(recordedSession); !ok || replies != 5 || math.Abs(rate-1440*1000/19061.0) > 0.001 {
			t.Errorf("the shown speed is %v over %d replies", rate, replies)
		}
	})
	t.Run("commands", func(t *testing.T) {
		reports := map[int]int{}
		for _, f := range play.facts {
			command, skill := chattransport.CommandProvider, chattransport.CommandSkill
			if f.turns == 0 {
				command, skill = "", "" // Claude has not said it yet
			}
			// "doctor" and "color" need Claude's own screen. A synced skill has
			// another name at the start of a turn than in the list.
			want := []chattransport.ProviderCommand{
				{Name: "compact", Description: "Description of compact", Kind: command},
				{Name: "plugin-1:skill-1", Description: "Description of plugin-1:skill-1", Kind: skill},
				{Name: "context", Description: "Description of context", Kind: command},
				{Name: "skill-2", Description: "Description of skill-2", Kind: skill},
			}
			if !slices.Equal(f.Commands, want) {
				t.Fatalf("after %d turns: %+v", f.turns, f.Commands)
			}
			reports[f.turns]++
		}
		if reports[0] == 0 || reports[1] == 0 || reports[2] == 0 {
			t.Fatalf("reports %v", reports)
		}
	})
	t.Run("results", func(t *testing.T) {
		if got := play.turns[5].results["Agent"]; got != "The file `note.txt` contains one line: ``` The colour of the day is teal. ```" {
			t.Errorf("the helper reported %q", got)
		}
		if got := play.turns[4].results["ToolSearch"]; got != "mcp__server_1__tool, mcp__server_1__tool, mcp__server_1__tool, CronList, ListMcpResourcesTool" {
			t.Errorf("the search found %q", got)
		}
	})
	t.Run("typed command", func(t *testing.T) {
		if got := play.turns[3].texts; len(got) != 1 || !strings.HasPrefix(got[0], "## Context Usage\n\n**Model:**") {
			t.Errorf("/context answered %q", got)
		}
	})
	t.Run("functions", func(t *testing.T) {
		if !play.driver.Capabilities().Questions {
			t.Error("this launch has the question tool")
		}
		last := play.facts[len(play.facts)-1]
		if last.Steps != nil {
			t.Errorf("a to-do list that Claude does not have: %+v", last.Steps)
		}
		if len(last.Helpers) != 1 || last.Helpers[0].Name != "Read the note" || last.Helpers[0].State != chattransport.HelperDone {
			t.Errorf("helpers %+v", last.Helpers)
		}
		if last.Mode.Current != "default" || !slices.ContainsFunc(play.facts, func(f recordedFacts) bool { return f.Mode.Current == "acceptEdits" }) {
			t.Errorf("mode %+v", last.Mode)
		}
	})
}

// Before Claude lists its tools, the launch says whether it can ask questions.
func TestClaudeSessionQuestionsFollowTheLaunch(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{
		{nil, true},
		{[]string{"--tools", "Read,Glob,Grep,Edit,Write"}, false},
		{[]string{"--tools=Read AskUserQuestion"}, true},
		{[]string{"--tools="}, false},
		{[]string{"--tools", "default"}, true},
	} {
		r := newScriptedClaude(t, 1)
		t.Cleanup(func() { _ = r.driver.Close() })
		session := launchSession()
		session.Args = c.args
		if err := r.driver.Start(context.Background(), session); err != nil {
			t.Fatal(err)
		}
		if got := r.driver.Capabilities().Questions; got != c.want {
			t.Errorf("%q: questions %v", c.args, got)
		}
	}
}

// A command that appears between two turns has no kind until the next one
// starts, and a short name that means another command is not used.
func TestClaudeSessionCommandsThatChange(t *testing.T) {
	r, _ := greeted(t)
	list := func(want ...chattransport.ProviderCommand) {
		t.Helper()
		if f := nextFacts(t, r); !slices.Equal(f.Commands, want) {
			t.Fatalf("commands %+v, want %+v", f.Commands, want)
		}
	}
	start := `{"type":"system","subtype":"init","session_id":"s","model":"m","slash_commands":["compact","far:notes","notes","own-screen"],"terminal_slash_commands":["own-screen"],"skills":["far:notes"]}`
	say(r, `{"type":"system","subtype":"commands_changed","commands":[{"name":"compact","description":"Shorten"},{"name":"notes","description":"Notes","aliases":["far:notes"]},{"name":"own-screen","description":"x"}]}`)
	list(chattransport.ProviderCommand{Name: "compact", Description: "Shorten"}, chattransport.ProviderCommand{Name: "notes", Description: "Notes"},
		chattransport.ProviderCommand{Name: "own-screen", Description: "x"})
	say(r, start)
	list(chattransport.ProviderCommand{Name: "compact", Description: "Shorten", Kind: chattransport.CommandProvider},
		chattransport.ProviderCommand{Name: "far:notes", Description: "Notes", Kind: chattransport.CommandSkill},
		chattransport.ProviderCommand{Name: "notes", Description: "Notes", Kind: chattransport.CommandProvider})
	say(r, `{"type":"system","subtype":"commands_changed","commands":[{"name":"compact","description":"Shorten"},{"name":"own-screen","description":"x"},{"name":"fresh","description":"New"}]}`)
	list(chattransport.ProviderCommand{Name: "compact", Description: "Shorten", Kind: chattransport.CommandProvider}, chattransport.ProviderCommand{Name: "fresh", Description: "New"})
}
