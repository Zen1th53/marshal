package tui

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/tmux"
)

// marshalSlashSeq is what Enter sends the Board pane, instead of the chat,
// while the chat's input holds a /marshal line: a private CSI sequence no
// terminal sends, which the Board reads as KeyMarshalSlash.
var marshalSlashSeq = []string{"1b", "5b", "39", "30", "30", "32", "7e"} // ESC [ 9 0 0 2 ~

// chatSlashOption is the chat pane's tmux option the Enter binding reads.
const chatSlashOption = "@marshal_slash"

// bindChatEnter binds Enter in table: with the chat pane's option set it goes
// to the Board, otherwise to the pane as ever.
func bindChatEnter(ctx context.Context, chat, table, board string) error {
	cond := "'#{" + chatSlashOption + "}'"
	toBoard := "'send-keys -t " + board + " -H " + strings.Join(marshalSlashSeq, " ") + "'"
	return tmux.BindWindowKey(ctx, chat, table, "Enter", "if-shell", "-F", cond, toBoard, "'send-keys Enter'")
}

// slashTold is, per chat pane, what the pane's option was last set to in
// tmux. A pane never told (a restarted Board) or whose write failed is told
// again at the next look.
var slashTold = struct {
	mu    sync.Mutex
	panes map[string]bool
}{panes: map[string]bool{}}

// armChatSlash records whether the chat's input holds a /marshal line and
// sets the chat pane's option the Enter binding reads, when tmux was not
// already told so.
func (w *Workspace) armChatSlash(pane string, on bool) {
	w.dock.chatSlash.Store(on)
	if pane == "" {
		return
	}
	slashTold.mu.Lock()
	told, known := slashTold.panes[pane]
	slashTold.mu.Unlock()
	if known && told == on {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var err error
	if on {
		_, err = tmux.RunCommand(ctx, "set-option", "-p", "-t", pane, chatSlashOption, "1")
	} else {
		_, err = tmux.RunCommand(ctx, "set-option", "-p", "-u", "-t", pane, chatSlashOption)
	}
	if err != nil {
		return
	}
	slashTold.mu.Lock()
	slashTold.panes[pane] = on
	slashTold.mu.Unlock()
}

// submitChatSlash runs Enter pressed in the chat with a /marshal line typed:
// it reads the input fresh, runs the line as the Board's own command (the
// path a line typed on the Board takes) and clears the input, so the chat's
// CLI never sees it. Anything else typed gets its Enter as usual.
func (w *Workspace) submitChatSlash(ctx context.Context) {
	w.tmuxMu.Lock()
	var pane, provider string
	if a := w.tmuxActiveWins["marshal-chat"]; a != nil {
		pane, provider = a.paneID, a.provider
	}
	w.tmuxMu.Unlock()
	if pane == "" {
		return
	}
	tctx, cancel := context.WithTimeout(ctx, dockWait)
	defer cancel()
	frame, err := tmux.RunCommand(tctx, "capture-pane", "-p", "-t", pane)
	content, ok := "", false
	if err == nil {
		content, ok = chatComposer(string(frame))
	}
	if !ok || !typedMarshalCommand(content) {
		_, _ = tmux.RunCommand(tctx, "send-keys", "-t", pane, "Enter")
		return
	}
	line := strings.TrimSpace(content)
	// Clear the input with backspaces, then look again: a wrapped row or a
	// trailing space can leave something behind, which would be put in front
	// of the owner's next order.
	d := composerDialectFor(provider)
	cleared := false
	for try := 0; try < 4 && !cleared; try++ {
		args := []string{"send-keys", "-t", pane}
		for i := 0; i < len([]rune(content))+2; i++ {
			args = append(args, "BSpace")
		}
		_, _ = tmux.RunCommand(tctx, args...)
		frame, err = tmux.RunCommand(tctx, "capture-pane", "-p", "-t", pane)
		if err != nil {
			break
		}
		if composerClear(d, string(frame)) {
			cleared = true
			break
		}
		if c, ok := chatComposer(string(frame)); ok {
			content = c
		}
	}
	w.armChatSlash(pane, false)
	if !cleared {
		w.RecordActivity("The /marshal line is still in the chat input: clear it before you write the Marshal.")
	}
	w.runCommand(context.WithValue(ctx, chatTypedKey{}, true), line)
}

// chatTypedKey marks a command context as a line the owner typed in the
// Marshal chat: its answer must not send the owner "to the Board".
type chatTypedKey struct{}

// chatTypedHint is the part of a command answer that names where the owner
// types the next command ("or type /marshal merge t1 on the Board").
var chatTypedHint = regexp.MustCompile(`(or type /marshal [^()\n]+?) on the Board\)`)

// handleCommand runs cmd; an answer to a line typed in the chat names the
// chat, not the Board, as where the owner types the next command.
func (w *Workspace) handleCommand(ctx context.Context, cmd string) (string, error) {
	resp, err := w.cmd.Handle(ctx, cmd)
	if typed, _ := ctx.Value(chatTypedKey{}).(bool); typed {
		resp = chatTypedHint.ReplaceAllString(resp, "$1 in this chat)")
	}
	return resp, err
}
