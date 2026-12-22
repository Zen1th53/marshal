package tui

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// The owner's message can be written in the owner's own editor. Marshal lends it
// the terminal, reads the text back and sends nothing by itself.

// editorKey is Ctrl+G, which reaches the workspace as the character it is.
func editorKey(event KeyEvent) bool {
	return event.Type == KeyRune && event.Rune == '\a' && !event.Burst
}

// ownerEditor is the editor that the owner's shell names, "" for none.
func ownerEditor() string {
	return cmp.Or(strings.TrimSpace(os.Getenv("VISUAL")), strings.TrimSpace(os.Getenv("EDITOR")))
}

// editChatMessage opens the draft of the Marshal chat in the editor.
func (w *Workspace) editChatMessage(ctx context.Context) {
	w.chat.mu.Lock()
	draft := w.chat.view.Text()
	w.chat.mu.Unlock()
	w.editDraft(ctx, draft, func(text string) {
		w.chat.mu.Lock()
		w.chat.view.SetDraft(text, len([]rune(text)))
		w.chat.mu.Unlock()
	}, w.chatNote)
}

// editMessage opens the draft of the owner's own conversation in the editor.
func (s *handSession) editMessage(ctx context.Context) {
	s.mu.Lock()
	draft := s.view.Text()
	s.mu.Unlock()
	s.w.editDraft(ctx, draft, func(text string) {
		s.mu.Lock()
		s.view.SetDraft(text, len([]rune(text)))
		s.mu.Unlock()
	}, s.note)
}

// editDraft lends the terminal to the editor with draft in a file. put gets the
// new text, unless nothing was changed; say gets what went wrong.
func (w *Workspace) editDraft(ctx context.Context, draft string, put func(string), say func(chat.Role, string)) {
	editor := ownerEditor()
	if editor == "" {
		say(chat.Note, "No editor is set. Set EDITOR in your shell, for example EDITOR=nano, and start Marshal again.")
		return
	}
	w.startBackground(ctx, func(ctx context.Context) {
		text, err := w.runEditor(ctx, editor, draft)
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, errTerminalNeeded), errors.Is(err, errTerminalLent):
			say(chat.Note, "The editor was not opened: "+err.Error()+".")
		case err != nil:
			w.logTUIError("edit a message", err)
			say(chat.Error, w.composerSafe("Your editor ("+editor+") did not start or ended with an error. Your message is as it was."))
		case text != draft:
			put(text)
		}
		w.requestRepaint()
	})
}

// runEditor waits for the editor and returns the text it left.
func (w *Workspace) runEditor(ctx context.Context, editor, draft string) (string, error) {
	// A folder of its own, open to the owner only: editors put their own copies
	// beside the file, and they go with it.
	dir, err := os.MkdirTemp("", "marshal-message-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "message.md")
	if err := os.WriteFile(path, []byte(draft), 0o600); err != nil {
		return "", err
	}
	// The variable holds a command line, which the shell reads as git has it read.
	argv := []string{"sh", "-c", editor + ` "$@"`, editor, path}
	if _, err := w.runInThisTerminal(ctx, argv, os.Environ(), w.providerRoot(), ""); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	text := strings.ReplaceAll(strings.ToValidUTF8(string(data), "\uFFFD"), "\r\n", "\n")
	if !strings.HasSuffix(draft, "\n") {
		text = strings.TrimSuffix(text, "\n") // an editor ends the last line
	}
	return text, nil
}
