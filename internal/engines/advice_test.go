package engines

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A session that only advises is opened in the engine's reading mode, whatever else was
// ordered, stays there, and gets no yes.
func TestAdvises(t *testing.T) {
	for engine, mode := range map[string]string{"claude": "plan", "codex": "read-only"} {
		var got any
		h, f := headWith(t, engine, func(f *fake, _ <-chan struct{}) object {
			got = chosen(f.ask("session/request_permission", call(object{"toolCallId": "a", "kind": "execute", "rawInput": object{"command": "touch x"}})))
			f.text("agent_message_chunk", "m1", "Done.")
			return object{"stopReason": "end_turn"}
		})
		s, failed := h.OpenTelling(t.Context(), Order{Engine: engine, Folder: t.TempDir(), Mode: "auto", Services: true, Advises: true}, nil)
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
			if !slices.Contains(tools, any("Read")) || options["strictMcpConfig"] != true {
				t.Errorf("it cannot read, or has the user's own tool servers: %v", options)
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
		if _, failed := h.OpenTelling(t.Context(), Order{Engine: engine, Folder: t.TempDir(), Advises: true}, nil); failed == nil || !strings.Contains(failed.Text, "cannot only advise") {
			t.Errorf("%s was opened in another mode: %+v", engine, failed)
		}
	}
}

// An engine that changes a file without asking is stopped, and that is not told as a stop of
// the user. A plan that it writes for itself is no such change.
func TestAdviserThatWrites(t *testing.T) {
	path, taken := "", false
	h, _ := headWith(t, "claude", func(f *fake, stop <-chan struct{}) object {
		f.update("tool_call", object{"toolCallId": "w", "kind": "edit", "status": "in_progress", "rawInput": object{"file_path": path, "content": "x"}})
		if path == "" {
			f.update("tool_call", object{"toolCallId": "w", "kind": "execute", "status": "in_progress", "rawInput": object{"command": "touch x"}})
		}
		if taken {
			f.update("tool_call_update", object{"toolCallId": "w", "status": "failed", "content": []object{{"type": "content", "content": object{"type": "text", "text": "No such tool available: Bash"}}}})
			return object{"stopReason": "end_turn"}
		}
		f.update("tool_call_update", object{"toolCallId": "w", "status": "completed"})
		if strings.Contains(path, "plans") {
			return object{"stopReason": "end_turn"}
		}
		<-stop
		return object{"stopReason": "cancelled"}
	})
	folder := t.TempDir()
	s, failed := h.OpenTelling(t.Context(), Order{Engine: "claude", Folder: folder, Model: "haiku", Advises: true}, nil)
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
	taken = true // what the adapter says of a tool that it does not have
	r := hear(t, h, s, "Go.")
	if has(t, "steps", strings.Join(r.steps, "\n"), "failed Run touch x\n/In this mode it only reads."); r.last.Kind != KindFinished {
		t.Errorf("%+v", r)
	}
	taken = false
	if last := hear(t, h, s, "Go.").last; last.Kind != KindFailed || !strings.Contains(last.Failed.Text, "Run touch x. Marshal stopped it.") {
		t.Errorf("%+v", last)
	}
	path = filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "plans", "one.md")
	if last := hear(t, h, s, "Go.").last; last.Kind != KindFinished {
		t.Errorf("%+v", last)
	}
}

// An engine that nothing surely holds is not offered to advise, and not opened for it; the
// same line says why.
func TestAdvice(t *testing.T) {
	h, f := headWith(t, "antigravity", nil)
	for _, e := range h.Engines() {
		if held := e.Name != "antigravity"; e.Advice.Can != held || e.Advice.Sure != held || (e.Advice.Line == "") != held {
			t.Errorf("%s: %+v", e.Name, e.Advice)
		}
		if e.Name != "antigravity" {
			continue
		}
		_, failed := h.OpenTelling(t.Context(), Order{Engine: e.Name, Folder: t.TempDir(), Advises: true}, nil)
		if failed == nil || failed.Text != e.Advice.Line || len(f.methods) != 0 {
			t.Errorf("%+v, %q", failed, f.methods)
		}
	}
}

// A step that got a no is told as declined, also when the mode gave it. One that went wrong
// is not.
func TestDeclined(t *testing.T) {
	h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		step := func(id, kind string, input object, asks bool) {
			f.update("tool_call", object{"toolCallId": id, "kind": kind, "status": "in_progress", "rawInput": input})
			if asks {
				f.ask("session/request_permission", call(object{"toolCallId": id}))
			}
			f.update("tool_call_update", object{"toolCallId": id, "status": "failed"})
		}
		step("asked", "execute", object{"command": "touch x"}, true)
		step("change", "edit", object{"path": "/a.txt"}, false)
		step("command", "execute", object{"command": "make"}, false)
		f.text("agent_message_chunk", "m1", "Done.")
		return object{"stopReason": "end_turn"}
	})
	s, failed := h.OpenTelling(t.Context(), Order{Engine: "codex", Folder: t.TempDir(), Mode: "workspace-write"}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	for _, mode := range []string{"workspace-write", "read-only"} {
		if _, failed := h.SetMode(t.Context(), s, mode); failed != nil {
			t.Fatal(failed.Text)
		}
		got := map[string]bool{}
		for e := range h.Send(t.Context(), s, Message{Text: "Go."}) {
			switch {
			case e.Kind == KindQuestion:
				i := slices.IndexFunc(e.Question.Choices, func(c Choice) bool { return c.No })
				h.Answer(s, e.Question.ID, e.Question.Choices[i].ID)
			case e.Kind == KindActivity && e.Activity.State == Broken:
				got[e.Activity.ID] = e.Activity.Declined
			}
		}
		if want := map[string]bool{"asked": true, "change": mode == "read-only", "command": false}; !maps.Equal(got, want) {
			t.Errorf("%s: %v", mode, got)
		}
	}
}

// The played engine keeps to its reading mode: the script writes nothing by itself.
func TestPlayedAdvises(t *testing.T) {
	for _, name := range []string{"walk.play", "quiet.play"} {
		h, _ := playedHead(t, name)
		folder := t.TempDir()
		s, failed := h.OpenTelling(t.Context(), Order{Engine: "played", Folder: folder, Advises: true}, nil)
		if failed != nil {
			t.Fatal(failed.Text)
		}
		r := hear(t, h, s, spoken("edit"), "No")
		if left, _ := os.ReadDir(folder); len(left) != 0 || r.last.Kind != KindFinished {
			t.Errorf("%s: %v, %+v", name, left, r.last)
		}
		if name == "walk.play" && len(r.asked) != 2 {
			t.Errorf("not every change was asked about: %+v", r)
		}
	}
	h, _ := playedHead(t, "own.play")
	// A script that does not obey: it names a reading mode, and writes there without a word.
	disobeys := "model: m | M\nmode: look | Read only | Only reads | asks nothing\notherwise\n  edit: a.txt\n    | x\n  say: On I go.\n"
	if err := os.WriteFile(os.Getenv(playedVariable), []byte(disobeys), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, advises := range []bool{true, false} {
		folder := t.TempDir()
		s, failed := h.OpenTelling(t.Context(), Order{Engine: "played", Folder: folder, Advises: advises}, nil)
		if failed != nil {
			t.Fatal(failed.Text)
		}
		r := hear(t, h, s, "Go.", "No")
		if left, _ := os.ReadDir(folder); (len(left) == 0) != advises || (len(r.asked) == 1) != advises || r.last.Kind != KindFinished || !strings.Contains(r.text, "On I go.") {
			t.Errorf("advises %v: %v, %+v", advises, left, r)
		}
	}
	if err := os.WriteFile(os.Getenv(playedVariable), []byte("model: m | M\notherwise\n  say: Hi.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, failed := h.OpenTelling(t.Context(), Order{Engine: "played", Folder: t.TempDir(), Advises: true}, nil); failed == nil || failed.Text != "Played has no mode here in which it only reads, so it cannot only advise." {
		t.Errorf("%+v", failed)
	}
}

// Claude Code may write its plan in its mode Plan, so when that fails it went wrong. For
// what the mode did refuse the engine's own reason stays.
func TestPlanThatFails(t *testing.T) {
	path := ""
	h, _ := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		f.update("tool_call", object{"toolCallId": "w", "kind": "edit", "status": "in_progress", "rawInput": object{"file_path": path, "content": "x"}})
		f.update("tool_call_update", object{"toolCallId": "w", "status": "failed", "content": []object{{"type": "content", "content": object{"type": "text", "text": "The disk is full."}}}})
		return object{"stopReason": "end_turn"}
	})
	folder := t.TempDir()
	s, failed := h.OpenTelling(t.Context(), Order{Engine: "claude", Folder: folder, Mode: "plan"}, nil)
	if failed != nil {
		t.Fatal(failed.Text)
	}
	for file, declined := range map[string]bool{filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "plans", "one.md"): false, filepath.Join(folder, "a.txt"): true} {
		path = file
		for e := range h.Send(t.Context(), s, Message{Text: "Go."}) {
			if a := e.Activity; a.State == Broken && (a.Declined != declined || a.Why != "The disk is full.") {
				t.Errorf("%s: %+v", file, a)
			}
		}
	}
}
