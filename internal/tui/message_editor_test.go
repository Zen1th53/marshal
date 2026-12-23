//go:build linux || darwin

package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/testutil/ptyharness"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// editorStandIn does another thing with the file on every run, and notes where
// the file was.
const editorStandIn = `#!/bin/sh
echo x >> "@DIR/runs"
dirname "$1" >> "@DIR/folders"
n=$(wc -l < "@DIR/runs" | tr -d ' ')
cp "$1" "@DIR/draft$n"
case $n in
1) printf 'a new\r\ntext\n' > "$1";;
2) rm "$1";;
3) : > "$1";;
4) kill -9 $$;;
5) exit 3;;
6) :;;
7) echo "EDITOR OPEN"; echo open > "@DIR/open"; sleep 60;;
esac
`

// Whatever the owner's editor does, the draft is its text or stays as it was,
// nothing is left of the file, and Marshal can close while it is open.
func TestOwnersEditorAndTheDraft(t *testing.T) {
	const draft = "first line\nsecond"
	type result struct{ put, said string }
	if dir := os.Getenv("MESSAGE_EDITOR_DIR"); dir != "" {
		w := emptyBoardWorkspace(t)
		w.terminal = NewTerminal(os.Stdin, os.Stdout)
		w.uiEvents = make(chan func(), 64)
		answers := make(chan result, 1)
		put := func(text string) { answers <- result{put: "put " + text} }
		say := func(_ chat.Role, text string) { answers <- result{said: "said " + text} }
		go func() {
			for _, n := range []string{"1", "2", "3", "4", "5"} {
				w.editDraft(w.workers.context(), draft, put, say)
				r := <-answers
				_ = os.WriteFile(filepath.Join(dir, "answer"+n), []byte(r.put+r.said), 0o600)
			}
			// An editor that changes nothing puts and says nothing, so the end of
			// the run itself is waited for.
			text, err := w.runEditor(w.workers.context(), ownerEditor(), draft)
			if err != nil {
				text = "ERROR " + err.Error()
			}
			_ = os.WriteFile(filepath.Join(dir, "answer6"), []byte(text), 0o600)
			w.editDraft(w.workers.context(), draft, put, say)
		}()
		ctx, leave := context.WithCancel(t.Context())
		defer leave()
		go func() {
			for ctx.Err() == nil {
				if _, err := os.Stat(filepath.Join(dir, "close")); err == nil {
					leave()
				}
				time.Sleep(20 * time.Millisecond)
			}
		}()
		_ = w.runRawTerminal(ctx)
		w.Close()
		return
	}

	dir := t.TempDir()
	editor := filepath.Join(dir, "my editor")
	if err := os.WriteFile(editor, []byte(strings.ReplaceAll(editorStandIn, "@DIR", dir)), 0o700); err != nil {
		t.Fatal(err)
	}
	term := ptyharness.Start(t, ptyharness.Options{Cols: 120, Rows: 40, Timeout: 20 * time.Second,
		Env: append(os.Environ(), "MESSAGE_EDITOR_DIR="+dir, "VISUAL='"+editor+"'", "EDITOR=false", "MARSHAL_WEB_OPEN=0")},
		os.Args[0], "-test.run=^TestOwnersEditorAndTheDraft$")
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(dir, name))
		return string(data)
	}
	kept := "Your message is as it was."
	for _, c := range []struct{ n, start, end string }{
		{"1", "put a new\ntext", "text"},
		{"2", "said Your editor (", kept},
		{"3", "put ", "put "},
		{"4", "said Your editor (", kept},
		{"5", "said Your editor (", kept},
		{"6", draft, draft},
	} {
		term.WaitFor("the end of editor "+c.n, func(string) bool { return read("answer"+c.n) != "" })
		if got := read("answer" + c.n); !strings.HasPrefix(got, c.start) || !strings.HasSuffix(got, c.end) {
			t.Errorf("editor %s: %q", c.n, got)
		}
		if got := read("draft" + c.n); got != draft {
			t.Errorf("editor %s was given %q", c.n, got)
		}
	}
	term.WaitFor("the open editor", func(string) bool { return read("open") != "" })
	folders := strings.Fields(read("folders"))
	if len(folders) != 7 {
		t.Fatalf("the files were in %q", folders)
	}
	if err := os.WriteFile(filepath.Join(dir, "close"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if code := term.Exit(); code != 0 {
		t.Errorf("closed with an open editor: exit code %d\n%s", code, term.Text())
	}
	for _, folder := range folders {
		if _, err := os.Stat(folder); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", filepath.Base(folder), err)
		}
	}
}

// Without an editor the owner reads how to set one, and without a terminal of
// its own a window opens none.
func TestEditorThatCannotOpen(t *testing.T) {
	w := emptyBoardWorkspace(t)
	said := make(chan string, 1)
	say := func(_ chat.Role, text string) { said <- text }
	put := func(text string) { t.Errorf("the draft became %q", text) }
	t.Setenv("VISUAL", " ")
	t.Setenv("EDITOR", "")
	w.editDraft(t.Context(), "draft", put, say)
	if got := <-said; !strings.HasPrefix(got, "No editor is set. Set EDITOR") {
		t.Errorf("without an editor: %q", got)
	}
	t.Setenv("EDITOR", "true")
	w.editDraft(t.Context(), "draft", put, say)
	if got := <-said; got != "The editor was not opened: this needs an interactive terminal." {
		t.Errorf("without a terminal: %q", got)
	}
	for _, c := range []struct {
		event KeyEvent
		want  bool
	}{
		{KeyEvent{Type: KeyRune, Rune: '\a'}, true}, {KeyEvent{Type: KeyRune, Rune: '\a', Burst: true}, false},
		{KeyEvent{Type: KeyRune, Rune: 'g'}, false}, {KeyEvent{Type: KeyEnter}, false},
	} {
		if editorKey(c.event) != c.want {
			t.Errorf("%+v opens the editor: %v", c.event, !c.want)
		}
	}
}
