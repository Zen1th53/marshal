package engines

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// ourTitles names the tools of the server "marshal notes" as another branch would.
func ourTitles(server, tool string, arguments []byte) string {
	var with struct{ Title string }
	_ = json.Unmarshal(arguments, &with)
	switch {
	case server != "marshal notes":
	case tool == "remember" && with.Title != "":
		return "Remember: " + with.Title
	case tool == "remember":
		return "Remember"
	case tool == "overview":
		return "Look at the project"
	}
	return ""
}

// The use of a tool gets the title of the branch that has the tool, in the form of each
// engine, and only for a tool of the order's own servers.
func TestToolTitle(t *testing.T) {
	here, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	whole := object{"kind": "fact", "title": "Schedule", "body": "Friday"}
	claude := func(id, server, tool string, input object) object {
		return object{"toolCallId": id, "name": "mcp__" + server + "__" + tool, "title": "mcp__" + server + "__" + tool, "kind": "other", "status": "pending", "rawInput": input}
	}
	codex := func(id, server, tool string) object {
		return object{"toolCallId": id, "kind": "execute", "title": server + ": " + tool, "status": "in_progress", "rawInput": object{"server": server, "tool": tool, "arguments": whole}}
	}
	antigravity := func(id, server, tool string) object {
		return object{"toolCallId": id, "name": "call_mcp_tool", "title": "MCP Tool " + tool, "kind": "execute", "status": "in_progress",
			"rawInput": object{"ServerName": server, "ToolName": tool, "Arguments": whole}}
	}
	done := func(f *fake, id string) {
		f.update("tool_call_update", object{"toolCallId": id, "status": "completed"})
	}
	for _, c := range []struct {
		engine string
		titles func(server, tool string, arguments []byte) string
		play   func(f *fake)
		want   []string // of every step, at its start and at its end
	}{
		{"claude", ourTitles, func(f *fake) { // the input comes field by field
			f.update("tool_call", claude("c1", "marshal_notes", "remember", object{}))
			f.update("tool_call_update", object{"toolCallId": "c1", "rawInput": object{"kind": "fact"}})
			f.update("tool_call_update", object{"toolCallId": "c1", "rawInput": object{"title": "Schedule"}})
			f.update("tool_call_update", object{"toolCallId": "c1", "rawInput": whole})
			done(f, "c1")
			f.update("tool_call", claude("c2", "others", "remember", whole))
			done(f, "c2")
		}, []string{"Remember: Schedule", "others: remember"}},
		{"claude", nil, func(f *fake) {
			f.update("tool_call", claude("c1", "marshal_notes", "remember", whole))
			done(f, "c1")
		}, []string{"marshal_notes: remember"}},
		{"codex", ourTitles, func(f *fake) {
			f.update("tool_call", codex("c1", "marshal_notes", "remember"))
			done(f, "c1")
			f.update("tool_call", codex("c2", "marshal_notes", "unknown"))
			done(f, "c2")
			f.update("tool_call", codex("c3", "others", "remember"))
			done(f, "c3")
		}, []string{"Remember: Schedule", "marshal_notes: unknown", "others: remember"}},
		{"antigravity", ourTitles, func(f *fake) {
			f.update("tool_call", antigravity("c1", "marshal notes", "remember"))
			done(f, "c1")
			f.update("tool_call", antigravity("c2", "marshal notes", "overview"))
			done(f, "c2")
			f.update("tool_call", antigravity("c3", "others", "remember"))
			done(f, "c3")
		}, []string{"Remember: Schedule", "Look at the project", "others: remember"}},
	} {
		h, _ := headWith(t, c.engine, func(f *fake, _ <-chan struct{}) object {
			c.play(f)
			return object{"stopReason": "end_turn"}
		})
		s, failed := h.OpenTelling(context.Background(), Order{Engine: c.engine, Folder: t.TempDir(), ToolTitle: c.titles,
			Tools: []ToolServer{{Name: "marshal notes", Command: here}}}, nil)

		if failed != nil {
			t.Fatal(failed.Text)
		}
		var got, want []string
		for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
			if e.Kind == KindActivity {
				got = append(got, string(e.Activity.State)+" "+e.Activity.Title)
			}
		}
		for _, title := range c.want {
			want = append(want, "started "+title, "done "+title)
		}
		same(t, got, want...)
	}
}

// A step whose title never says more is not kept from the user while it runs, and its time
// is that of the whole call. When the
// user is asked about a tool, all that it is given stays there.
func TestToolTitleWaits(t *testing.T) {
	here, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h, _ := headWith(t, "claude", func(f *fake, stop <-chan struct{}) object {
		one := object{"toolCallId": "c1", "name": "mcp__notes__remember", "kind": "other", "status": "pending", "rawInput": object{"title": "Schedule", "body": "Friday"}}
		f.ask("session/request_permission", object{"toolCall": one, "options": []object{ // without a yes for this time only
			{"optionId": "always", "name": "Always", "kind": "allow_always"}, {"optionId": "no", "name": "No", "kind": "reject_once"}}})
		f.update("tool_call", object{"toolCallId": "c3", "name": "mcp__notes__overview", "kind": "other", "status": "pending", "rawInput": object{"depth": 3}})
		time.Sleep(50 * time.Millisecond)
		f.update("tool_call_update", object{"toolCallId": "c3", "status": "completed"})
		f.update("tool_call", object{"toolCallId": "c2", "name": "mcp__notes__overview", "kind": "other", "status": "pending", "rawInput": object{"depth": 2}})
		<-stop
		return object{"stopReason": "cancelled"}
	})
	titles := func(_, tool string, arguments []byte) string { return ourTitles("marshal notes", tool, arguments) }
	s, failed := h.OpenTelling(context.Background(), Order{Engine: "claude", Folder: t.TempDir(), ToolTitle: titles, Tools: []ToolServer{{Name: "notes", Command: here}}}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var asked, shown bool
	for e := range h.Send(ctx, s, Message{Text: "Go."}) {
		switch {
		case e.Kind == KindQuestion:
			asked = e.Question.Text == "Claude Code wants to use \"Remember\":\nbody: Friday\ntitle: Schedule"
			if !asked {
				t.Errorf("%q", e.Question.Text)
			}
			h.Answer(s, e.Question.ID, e.Question.Choices[0].ID)
		case e.Activity.ID == "c3" && e.Activity.State == Done && e.Activity.Took < 40*time.Millisecond:
			t.Errorf("it took %v", e.Activity.Took)
		case e.Activity.ID == "c2" && e.Activity.State == Started:
			shown = e.Activity.Title == "Look at the project"
			h.Cancel(s)
		}
	}
	if !asked || !shown {
		t.Errorf("asked %v, shown %v", asked, shown)
	}
}

// Whoever is outside this branch can play an engine's program, said before or after
// Connect. The version of the program is read without starting it.
func TestStartWith(t *testing.T) {
	folder, home := t.TempDir(), t.TempDir()
	for _, name := range []string{"HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(name, home)
	}
	programs := filepath.Join(folder, "antigravity-cli", "1.5.10")
	if err := os.MkdirAll(programs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(programs, "agy"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", programs)
	for _, before := range []bool{true, false} {
		var started []string
		play := func(program string, args []string, _ string, _ []string) (Process, error) {
			if started = append(started, filepath.Base(program)+" "+strings.Join(args, " ")); len(started) > 1 {
				return nil, errors.New("no")
			}
			f := newFake("antigravity", func(f *fake, _ <-chan struct{}) object {
				f.text("agent_message_chunk", "m1", "Here.")
				return object{"stopReason": "end_turn"}
			})
			go f.serve()
			return f, nil
		}
		h := New()
		if before {
			h.StartWith(play)
		}
		h.Connect(Needs{AdapterFolder: t.TempDir()})
		if !before {
			h.StartWith(play)
		}
		t.Cleanup(h.Stop)
		all := h.Engines()
		if i := slices.IndexFunc(all, func(e Engine) bool { return e.Name == "antigravity" }); !all[i].Found || all[i].Version != "1.5.10" || all[i].Adapter != "built-in" {
			t.Errorf("%+v", all[i])
		}
		if all[0].Found || all[0].Version != "" {
			t.Errorf("%+v", all[0])
		}
		s := start(t, h, "antigravity")
		if got := seen(t, h, s, h.Send(context.Background(), s, Message{Text: "Go."}), nil); len(got) == 0 || got[0] != "text Here." {
			t.Errorf("%q", got)
		}
		if _, failed := h.OpenTelling(context.Background(), Order{Engine: "antigravity", Folder: t.TempDir()}, nil); failed == nil {
			t.Error("it opened although the program did not start")
		}
		if started[0] != "agy acp" {
			t.Errorf("started %q", started)
		}
	}
}
