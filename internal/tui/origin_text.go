package tui

import (
	"context"
	"regexp"

	"github.com/Zen1th53/marshal/internal/app"
)

// Text that names where the owner types the next command ("or type /marshal
// merge t1 on the Board") is written once, for the Board. It is worded for the
// place the command was really given: the Marshal chat says "in this chat",
// the Web Board names no typed command at all.

// boardTypedHint is "type /marshal <command> on the Board" wherever it stands.
var boardTypedHint = regexp.MustCompile(`(\btype /marshal [^()\n.;]+?) on the Board\b`)

// boardUseHint is "On the Board use /marshal …" as a sentence of its own.
var boardUseHint = regexp.MustCompile(`\bOn the Board use /marshal\b`)

// textForSource words text for a command given at source (a commandSource).
func textForSource(source, text string) string {
	switch source {
	case commandSourceChat:
		text = boardUseHint.ReplaceAllString(text, "In this chat use /marshal")
		return boardTypedHint.ReplaceAllString(text, "$1 in this chat")
	case commandSourceWeb:
		text = boardUseHint.ReplaceAllString(text, "Use /marshal")
		return manualTerminalHint.ReplaceAllString(text, "")
	}
	return text
}

// sourceOfContext is where the command of ctx was given: the recorded origin
// when it has one, else a line typed in the chat, a Marshal chat order, or the
// Board.
func sourceOfContext(ctx context.Context) string {
	if s, _ := ctx.Value(commandSourceKey{}).(string); s != "" {
		return s
	}
	if typed, _ := ctx.Value(chatTypedKey{}).(bool); typed || app.IsMarshalChatOrder(ctx) {
		return commandSourceChat
	}
	return commandSourceBoard
}

// recordActivityFrom records msg as Activity, worded for where ctx's command
// was given.
func (w *Workspace) recordActivityFrom(ctx context.Context, msg string) {
	w.RecordActivity(textForSource(sourceOfContext(ctx), msg))
}
