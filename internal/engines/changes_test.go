package engines

import (
	"context"
	"os"
	"strings"
	"testing"
)

// A step that changed files says what it changed, also when nobody was asked. What did
// not happen is not shown as a change.
func TestChangeOfAStep(t *testing.T) {
	h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		diff := func(path, old, now string) object {
			return object{"type": "diff", "path": path, "oldText": old, "newText": now}
		}
		edit := func(id, status string, content ...object) {
			f.update("tool_call", object{"toolCallId": id, "title": "Editing files", "kind": "edit", "status": "in_progress", "content": content})
			f.update("tool_call_update", object{"toolCallId": id, "status": status}) // Codex does not tell the change again
		}
		edit("one", "completed", diff("/p/a.txt", "one\ntwo", "one\nthree"))
		edit("two", "completed", diff("/p/a.txt", "1", "2"), diff("/p/b.txt", "", "new"))
		edit("not", "failed", diff("/p/a.txt", "1", "2"))
		edit("long", "completed", diff("/p/a.txt", "", strings.Repeat("long ", 20_000)+"\nend"))
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "codex")
	got := map[string]string{}
	for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
		if e.Activity.State == Started && e.Activity.Change != "" {
			t.Error("a change is told before it is done")
		}
		got[e.Activity.ID] = e.Activity.Change
	}
	for id, want := range map[string]string{"one": "  one\n- two\n+ three", "two": "/p/a.txt\n- 1\n+ 2\n/p/b.txt\n+ new", "not": ""} {
		if got[id] != want {
			t.Errorf("%s: %q", id, got[id])
		}
	}
	if long := got["long"]; len(long) > 65<<10 || !strings.HasSuffix(long, "\n… and more than fits here") {
		t.Errorf("a long change has %d bytes", len(long))
	}
}

// Neither a change that the user said no to is told, whatever the engine says of its end,
// nor one in the file in which the engine keeps its plan.
func TestChangeIsNotTold(t *testing.T) {
	h, _ := headWith(t, "claude", func(f *fake, _ <-chan struct{}) object {
		if len(f.told) > 1 {
			return object{"stopReason": "end_turn"}
		}
		edit := func(id, path string) object {
			return object{"toolCallId": id, "title": "Edit", "kind": "edit", "status": "in_progress", "rawInput": object{"file_path": path}, "content": []object{
				{"type": "diff", "path": path, "oldText": "1", "newText": "2"}, {"type": "diff", "path": path, "oldText": "3", "newText": "4"}}}
		}
		f.update("tool_call", edit("plan", os.Getenv("CLAUDE_CONFIG_DIR")+"/plans/x.md"))
		f.update("tool_call_update", object{"toolCallId": "plan", "status": "completed"})
		f.ask("session/request_permission", object{"toolCall": edit("no", "/p/a.txt"), "options": []object{
			{"optionId": "yes", "name": "Yes", "kind": "allow_once"}, {"optionId": "no", "name": "No", "kind": "reject_once"}}})
		f.update("tool_call_update", object{"toolCallId": "no", "status": "completed"})
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "claude")
	ended := 0
	for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
		if e.Kind == KindQuestion {
			if failed := h.Answer(s, e.Question.ID, e.Question.Choices[1].ID); failed != nil {
				t.Fatal(failed.Text)
			}
		}
		if e.Kind == KindActivity && e.Activity.State != Started {
			ended++
		}
		if e.Activity.Change != "" {
			t.Errorf("%s: %q", e.Activity.Title, e.Activity.Change)
		}
	}
	if ended != 2 {
		t.Errorf("%d steps have ended", ended)
	}
}

// The shell that Codex puts around a command is on no card and in no title, and a look at
// a file that is not there says so.
func TestWordsOfCodex(t *testing.T) {
	h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
		asks(f, "c1", `/bin/bash -lc "sed -i 's/\\bmust\\b/should/g' RULES.md"`)
		f.update("tool_call_update", object{"toolCallId": "c1", "status": "completed"})
		f.update("tool_call", object{"toolCallId": "c2", "title": "List files in 'note.txt'", "kind": "read", "status": "in_progress"})
		f.update("tool_call_update", object{"toolCallId": "c2", "_meta": object{"terminal_output_delta": object{"data": "ls: note.txt: No such file or directory\n"}}})
		f.update("tool_call_update", object{"toolCallId": "c2", "status": "failed", "rawOutput": object{"exit_code": 1}})
		return object{"stopReason": "end_turn"}
	})
	s := start(t, h, "codex")
	var lines []string
	for e := range h.Send(context.Background(), s, Message{Text: "Go."}) {
		switch e.Kind {
		case KindActivity:
			lines = append(lines, strings.TrimSpace(string(e.Activity.State)+" "+e.Activity.Title+" "+e.Activity.Why))
		case KindQuestion:
			lines = append(lines, e.Question.Text)
			if failed := h.Answer(s, e.Question.ID, e.Question.Choices[0].ID); failed != nil {
				t.Fatal(failed.Text)
			}
		}
	}
	same(t, lines, `started Run sed -i 's/\bmust\b/should/g' RULES.md`, "Codex wants to run this command:\nsed -i 's/\\bmust\\b/should/g' RULES.md", `done Run sed -i 's/\bmust\b/should/g' RULES.md`,
		"started Look at note.txt", "failed Look at note.txt ls: note.txt: No such file or directory")
}

// To send a message again does not help while the engine is not there, so the sentence says
// what does. Nothing is started for it.
func TestEngineIsMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	h := New()
	h.Connect(Needs{AdapterFolder: t.TempDir()})
	t.Cleanup(h.Stop)
	_, failed := h.OpenTelling(context.Background(), Order{Engine: "antigravity", Folder: t.TempDir()}, nil)
	if failed == nil || !failed.Missing || failed.Button == nil || failed.Text != "Antigravity is not installed on this computer. Choose another engine, or install this one." {
		t.Errorf("%+v", failed)
	}
}
