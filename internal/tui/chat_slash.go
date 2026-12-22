package tui

import (
	"context"
	"errors"
	"strings"
)

// The chat's input line belongs to Marshal, so a line typed there is read as
// it was typed (handleNativeChatKey): one that starts with "/" is a command,
// anything else is for the Marshal.

// bindChatEnter diverted Enter in a chat window Marshal did not draw. The
// last caller's change removes it.
func bindChatEnter(context.Context, string, string, string) error { return nil }

// releaseChatKeys ended that diversion. The last caller's change removes it.
func releaseChatKeys(context.Context, string, ...string) {}

// releaseChat goes with releaseChatKeys.
func (w *Workspace) releaseChat() {}

// submitChatSlash read the command out of that window. The last caller's
// change removes it.
func (w *Workspace) submitChatSlash(context.Context) {}

// chatTypedKey marks a command context as a line the owner typed in the
// Marshal chat: its answer must not send the owner "to the Board".
type chatTypedKey struct{}

// slashText reports whether line only looks like a command: its first word
// holds another "/", as a path does, and no command's name does.
func slashText(line string) bool {
	word, _, _ := strings.Cut(strings.TrimSpace(line), " ")
	return len(word) > 1 && word[0] == '/' && strings.ContainsRune(word[1:], '/')
}

// handleCommand runs cmd; an answer to a line typed in the chat names the
// chat, not the Board, as where the owner types the next command. Words that
// only look like a command ("/etc/hosts is wrong") go to the Marshal.
func (w *Workspace) handleCommand(ctx context.Context, cmd string) (string, error) {
	if slashText(cmd) && !isAutomaticProposalContext(ctx) {
		return w.saySlashText(ctx, cmd)
	}
	resp, err := w.cmd.Handle(ctx, cmd)
	resp = textForSource(sourceOfContext(ctx), resp)
	return resp, err
}

func (w *Workspace) saySlashText(ctx context.Context, text string) (string, error) {
	id := w.sayToMarshal(ctx, text)
	for _, e := range w.sayEchoList() {
		if e.id != id {
			continue
		}
		switch e.State {
		case sayFailed:
			return "", errors.New("Not sent to the Marshal: " + e.Why + ".")
		case sayQueued:
			return "Not a command, so it goes to the Marshal when the current answer ends.", nil
		}
	}
	return "Not a command, so it went to the Marshal as your message.", nil
}
