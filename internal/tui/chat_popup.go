package tui

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/tmux"
)

// chatPopupOption is the chat pane's tmux option that says the Board's ANSWER
// popup is open; the chat pane's Escape binding reads it.
const chatPopupOption = "@marshal_popup_open"

// bindChatEscape binds Escape in table: while the Board's ANSWER popup is open
// it goes to the Board, which closes the popup; otherwise it reaches the
// chat's CLI unchanged.
func bindChatEscape(ctx context.Context, chat, table, board string) error {
	cond := "'#{" + chatPopupOption + "}'"
	toBoard := "'send-keys -t " + board + " Escape'"
	return tmux.BindWindowKey(ctx, chat, table, "Escape", "if-shell", "-F", cond, toBoard, "'send-keys Escape'")
}

// chatPopupSync is what the Board last wanted tmux told: 0 not told yet (or
// the write failed or the dock ended), 1 popup closed, 2 popup open. Writes
// are serialised so the last wish is the one tmux ends with.
var chatPopupSync struct {
	mu   sync.Mutex
	want atomic.Int32
}

// armChatPopup tells tmux, through the docked chat pane's option, whether the
// ANSWER popup is open. It is cheap on the paint path: a change starts one
// write off it, and a value already told is not told again.
func (w *Workspace) armChatPopup(on bool) {
	want := int32(1)
	if on {
		want = 2
	}
	if chatPopupSync.want.Swap(want) == want {
		return
	}
	go func() {
		chatPopupSync.mu.Lock()
		defer chatPopupSync.mu.Unlock()
		pane := w.dockedChat()
		if pane == "" {
			chatPopupSync.want.Store(0)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var err error
		if chatPopupSync.want.Load() == 2 {
			_, err = tmux.RunCommand(ctx, "set-option", "-p", "-t", pane, chatPopupOption, "1")
		} else {
			_, err = tmux.RunCommand(ctx, "set-option", "-p", "-u", "-t", pane, chatPopupOption)
		}
		if err != nil {
			chatPopupSync.want.Store(0)
		}
	}()
}
