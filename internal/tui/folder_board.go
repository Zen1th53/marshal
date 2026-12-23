package tui

import (
	"context"
	"errors"
	"io"
	"strings"
)

// NonGitFolderNotice is the Now line of a Board opened in a folder that is
// not a Git project. Nothing in the folder is read, created or committed.
const NonGitFolderNotice = "This folder is not a Git project. Marshal is open; workers need Git: run git init here (or open a project folder) to plan and build."

// FolderBoard is the Board of a folder Marshal cannot use as a project yet:
// no repository, or one it cannot open. It needs no runtime, provider or
// project state, so it always opens; what needs a project answers with a
// plain sentence instead.
type FolderBoard struct {
	Notice  string
	input   []rune
	replies []string
}

// Submit answers one line typed into the chat.
func (b *FolderBoard) Submit(line string) string {
	line = strings.TrimSpace(line)
	if line == "" {
		return ""
	}
	lower := strings.ToLower(line)
	var answer string
	switch {
	case strings.HasPrefix(lower, "/marshal architecture"), strings.HasPrefix(lower, "/architecture"):
		answer = "The architecture needs a Git project: run git init here and make a first commit, then open Marshal again."
	case strings.HasPrefix(lower, "/marshal"), strings.HasPrefix(lower, "/"):
		answer = "That command needs a Git project: run git init here and make a first commit, then open Marshal again."
	default:
		answer = "Planning and building need a Git project: run git init here and make a first commit (or open Marshal in a project folder), then give the goal again."
	}
	b.replies = append(b.replies, "> "+line, answer)
	if len(b.replies) > 8 {
		b.replies = b.replies[len(b.replies)-8:]
	}
	return answer
}

// Lines paints the Board at the given width.
func (b *FolderBoard) Lines(width int) []string {
	width = max(20, width)
	lines := []string{"Marshal Board", ""}
	for i, line := range wrap(b.Notice, max(1, width-8)) {
		lead := "  Now   "
		if i > 0 {
			lead = "        "
		}
		lines = append(lines, lead+line)
	}
	lines = append(lines, "", "  Activity")
	for _, reply := range b.replies {
		for _, line := range wrap(reply, max(1, width-4)) {
			lines = append(lines, "    "+line)
		}
	}
	lines = append(lines, "", "  Chat › "+string(b.input), "", "  [Enter] Send   [q] Quit (empty chat)   [Esc] Quit")
	return lines
}

// key applies one key; it reports whether the Board should close.
func (b *FolderBoard) key(key KeyEvent) bool {
	switch {
	case key.Type == KeyEsc || key.Type == KeyCtrlC:
		return true
	case key.Type == KeyRune && key.Rune == 'q' && len(b.input) == 0:
		return true
	case key.Type == KeyEnter:
		b.Submit(string(b.input))
		b.input = nil
	case key.Type == KeyBackspace:
		if len(b.input) > 0 {
			b.input = b.input[:len(b.input)-1]
		}
	case key.Type == KeyRune:
		b.input = append(b.input, key.Rune)
	}
	return false
}

// ShowFolderBoard runs a FolderBoard on the caller's terminal until the
// owner quits. Without a terminal it returns at once: the caller has already
// printed the notice.
func ShowFolderBoard(ctx context.Context, in io.Reader, out io.Writer, notice string) error {
	terminal := NewTerminal(in, out)
	if !terminal.IsTerminal() {
		return nil
	}
	if err := terminal.MakeRaw(); err != nil {
		return err
	}
	defer terminal.Restore()
	terminal.EnterAltScreen()
	defer terminal.LeaveAltScreen()
	board := &FolderBoard{Notice: notice}
	screen := NewScreen(terminal)
	for {
		width, height := terminal.Size()
		lines := board.Lines(width)
		// The last lines hold the input and the keys.
		if height > 0 && len(lines) > height {
			lines = lines[len(lines)-height:]
		}
		input := max(1, len(lines)-2)
		screen.Render(lines, width, height, input, min(max(1, width), VisibleLen(lines[input-1])+1))
		key, err := terminal.ReadKeyContext(ctx)
		switch {
		case errors.Is(err, io.EOF), errors.Is(err, context.Canceled):
			return nil
		case err != nil:
			return err
		}
		if board.key(key) {
			return nil
		}
	}
}
