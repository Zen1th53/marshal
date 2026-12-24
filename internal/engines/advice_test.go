package engines

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A session that only advises is opened in the engine's reading mode, whatever else was
// ordered, stays there, and gets no yes.
func TestAdvises(t *testing.T) {
	for engine, mode := range map[string]string{"claude": "plan", "codex": "read-only", "antigravity": "plan"} {
		var got any
		h, f := headWith(t, engine, func(f *fake, _ <-chan struct{}) object {
			got = chosen(f.ask("session/request_permission", call(object{"toolCallId": "a", "kind": "execute", "rawInput": object{"command": "touch x"}})))
			f.text("agent_message_chunk", "m1", "Done.")
			return object{"stopReason": "end_turn"}
		})
		s, failed := h.Open(t.Context(), Order{Engine: engine, Folder: t.TempDir(), Mode: "auto", Services: true, Advises: true})
		if failed != nil {
			t.Fatal(failed.Text)
		}
		if f.mode != mode || h.Modes(s).Now != mode || slices.Contains(f.env, "ENABLE_CLAUDEAI_MCP_SERVERS=true") {
			t.Errorf("%s is in %s", engine, f.mode)
		}
		if engine == "claude" {
			options := f.opened["_meta"].(object)["claudeCode"].(object)["options"].(object)
			tools, no := options["tools"].([]any), options["disallowedTools"].([]any)
			for _, name := range []any{"Bash", "Edit", "Write", "NotebookEdit", "Agent"} {
				if slices.Contains(tools, name) || !slices.Contains(no, name) {
					t.Errorf("Claude Code still has %s", name)
				}
			}
			if !slices.Contains(tools, any("Read")) {
				t.Errorf("it cannot read: %v", tools)
			}
		}
		if now, failed := h.SetMode(t.Context(), s, "auto"); failed == nil || now.Now != mode {
			t.Errorf("%s left its mode: %+v", engine, now)
		}
		if _, failed := h.SetMode(t.Context(), s, mode); failed != nil {
			t.Errorf("%s: %s", engine, failed.Text)
		}
		var last Event
		for e := range h.Send(t.Context(), s, Message{Text: "Go."}) {
			if last = e; e.Kind != KindQuestion {
				continue
			}
			for _, no := range []bool{false, true} { // a yes is not taken, and then a no
				i := slices.IndexFunc(e.Question.Choices, func(c Choice) bool { return c.No == no })
				if failed := h.Answer(s, e.Question.ID, e.Question.Choices[i].ID); (failed == nil) != no {
					t.Errorf("%s: no is %v: %+v", engine, no, failed)
				}
			}
		}
		if last.Kind != KindFinished || got == "yes" {
			t.Errorf("%s: %v, %+v", engine, got, last)
		}

		h, f = headWith(t, engine, nil)
		f.instead = "auto"
		if _, failed := h.Open(t.Context(), Order{Engine: engine, Folder: t.TempDir(), Advises: true}); failed == nil || !strings.Contains(failed.Text, "cannot only advise") {
			t.Errorf("%s was opened in another mode: %+v", engine, failed)
		}
	}
}

// An engine that changes a file without asking is stopped, and that is not told as a stop of
// the user. A plan that it writes for itself is no such change.
func TestAdviserThatWrites(t *testing.T) {
	path := ""
	h, _ := headWith(t, "claude", func(f *fake, stop <-chan struct{}) object {
		f.update("tool_call", object{"toolCallId": "w", "kind": "edit", "status": "in_progress", "rawInput": object{"file_path": path, "content": "x"}})
		if path == "" {
			f.update("tool_call", object{"toolCallId": "w", "kind": "execute", "status": "in_progress", "rawInput": object{"command": "touch x"}})
		}
		f.update("tool_call_update", object{"toolCallId": "w", "status": "completed"})
		if strings.Contains(path, "plans") {
			return object{"stopReason": "end_turn"}
		}
		<-stop
		return object{"stopReason": "cancelled"}
	})
	folder := t.TempDir()
	s, failed := h.Open(t.Context(), Order{Engine: "claude", Folder: folder, Model: "haiku", Advises: true})
	if failed != nil {
		t.Fatal(failed.Text)
	}
	if notes := h.Notes(s); len(notes) != 1 || !strings.Contains(notes[0], "answer with Sonnet although Haiku is chosen") {
		t.Errorf("%q", notes)
	}
	path = filepath.Join(folder, "a.txt")
	if last := hear(t, h, s, "Go.").last; last.Kind != KindFailed || last.Failed.Stopped || !strings.Contains(last.Failed.Text, "without asking: Change a.txt. Marshal stopped it.") {
		t.Errorf("%+v", last)
	}
	path = ""
	if last := hear(t, h, s, "Go.").last; last.Kind != KindFailed || !strings.Contains(last.Failed.Text, "Run touch x. Marshal stopped it.") {
		t.Errorf("%+v", last)
	}
	path = filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "plans", "one.md")
	if last := hear(t, h, s, "Go.").last; last.Kind != KindFinished {
		t.Errorf("%+v", last)
	}
}

// What the user is told before an engine is chosen to advise.
func TestAdvice(t *testing.T) {
	h, _ := headWith(t, "claude", nil)
	for _, e := range h.Engines() {
		if sure := e.Name != "antigravity"; !e.Advice.Can || e.Advice.Sure != sure || (e.Advice.Line == "") != sure {
			t.Errorf("%s: %+v", e.Name, e.Advice)
		}
	}
}

// The played engine keeps to its reading mode: the script writes nothing by itself.
func TestPlayedAdvises(t *testing.T) {
	for _, name := range []string{"walk.play", "quiet.play"} {
		h, _ := playedHead(t, name)
		folder := t.TempDir()
		s, failed := h.Open(t.Context(), Order{Engine: "played", Folder: folder, Advises: true})
		if failed != nil {
			t.Fatal(failed.Text)
		}
		r := hear(t, h, s, spoken("edit"), "No")
		if left, _ := os.ReadDir(folder); len(left) != 0 || r.last.Kind != KindFinished {
			t.Errorf("%s: %v, %+v", name, left, r.last)
		}
		if name == "walk.play" {
			has(t, "steps", strings.Join(r.steps, "\n"), "failed Change played/settings.md\n/In this mode it only reads.")
		}
	}
	h, _ := playedHead(t, "own.play")
	if err := os.WriteFile(os.Getenv(playedVariable), []byte("model: m | M\notherwise\n  say: Hi.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, failed := h.Open(t.Context(), Order{Engine: "played", Folder: t.TempDir(), Advises: true}); failed == nil || failed.Text != "Played has no mode here in which it only reads, so it cannot only advise." {
		t.Errorf("%+v", failed)
	}
}
