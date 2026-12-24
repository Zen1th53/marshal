package tui

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// consoleOwnsKeys reports whether the Console on screen is in KEYS with no
// menu or popup over it: exactly while its status line offers ? for the keys.
func (w *Workspace) consoleOwnsKeys() bool {
	c := w.homeConsoleStatus()
	return c != nil && c == w.consoleMount && c.focus != nil && c.focus.keys && c.keys && w.consoleAttentionFree()
}

// answerRows is the Board's last one-line answer, which the classic Home
// shows in its footer. The Console shows it above the prompt and stays on
// screen, since it is the Console that takes the next key.
func (c *consoleStatus) answerRows(v boardVisual, home console.View) []string {
	if v.quit != "" {
		return c.quitRows(v, home)
	}
	var rows []string
	say := func(text string) string { return text }
	if c.attention.w != nil {
		say = c.attention.w.sayPlain
	}
	if v.failure != "" {
		rows = v.wrapRows(say(cleanBoard(v.failure)), "failed", home.Cols, home.Rows)
	}
	if v.status != "" && !v.statusInput && !v.failureSaid() && v.status != consoleViewNote {
		rows = append(rows, v.wrapRows(say(cleanBoard(StripANSI(v.status))), v.statusTone, home.Cols, home.Rows)...)
	}
	if c.thread != nil && c.thread.workspace() != nil {
		// With a conversation open its message box says it.
		if note := c.thread.workspace().noteLine(); note != "" {
			rows = append(rows, v.wrapRows(note, "accent", home.Cols, home.Rows)...)
		}
	}
	return rows[:min(len(rows), max(0, home.Rows-4))]
}

// failureSaid reports a status that repeats the failure drawn beside it.
func (v boardVisual) failureSaid() bool { return v.failure != "" && v.statusTone == "failed" }

// quitRows is the open leave question, asked above the prompt.
func (c *consoleStatus) quitRows(v boardVisual, home console.View) []string {
	if v.quit == "" {
		return nil
	}
	rows := v.wrapRows(cleanBoard(StripANSI(v.quit)), "accent", home.Cols, home.Rows)
	return rows[:min(len(rows), max(0, home.Rows-4))]
}

// workModeQuestion asks a new project for its work mode above the prompt.
// The letters answer it in KEYS only: in TYPE they belong to the message.
func (c *consoleStatus) workModeQuestion(v boardVisual, b vm.Board, home console.View, thread bool) []string {
	if c.focus == nil || !b.Top.ChooseWorkMode || c.attention.arm.armed {
		return nil
	}
	prompt := workModeKeys()
	if !c.keys || thread && v.chatKeys {
		prompt = "Tab, then " + prompt
	}
	if !thread && v.chatKeys {
		// The keys are in the chat's own pane.
		prompt = "F11 to the Board, then " + prompt
	}
	rows := v.wrapRows(prompt, "accent", home.Cols, home.Rows)
	return rows[:min(len(rows), max(0, home.Rows-4))]
}

// usageAsked reports whether the usage counts question is what y and t answer
// now.
func (w *Workspace) usageAsked(b vm.Board) bool {
	return homeKeyShown(b, homePrimaryOf(b, w.homeIn()), 't')
}

// usageQuestion asks about the usage counts above the prompt while y and t
// answer it, below the used rows already there. In TYPE the letters belong to
// the message.
func (c *consoleStatus) usageQuestion(v boardVisual, b vm.Board, home console.View, used int) []string {
	if w := c.attention.w; c.focus == nil || w == nil || !w.usageAsked(b) {
		return nil
	}
	line := firstRunUsageLine
	if !c.keys {
		line = strings.Replace(line, "[y]", "Tab, then [y]", 1)
	}
	rows := v.wrapRows(line, "accent", home.Cols, home.Rows)
	return rows[:min(len(rows), max(0, home.Rows-4-used))]
}
