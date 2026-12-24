package tui

import "strings"

// The page has a button for everything, so its sentences name none of the
// terminal's keys or typed commands. A sentence is written once, for the
// terminal, and is put into the words of the page here.

var webWordPairs = strings.NewReplacer(
	"Retry Marshal chat with Enter · ", "",
	"Close it and type /view chat closed to continue the conversation here, or type /view chat new to begin a new one", "Close it and try again, or begin a new conversation",
	"Press Enter to try again, or type /view chat new to begin a new one", "Try again, or begin a new conversation",
	" Close it, type /view chat closed, then /sessions earlier again.", " Close it, then open this conversation again.",
	"The Marshal chat ended: type /marshal chat on the Board to start it again.", "The Marshal's conversation ended. Try again to go on with it.",
	" with /marshal model claude or /marshal model codex (Ctrl+K → Change the Marshal)", " as your Marshal",
	" with /marshal model claude, codex or agy (Ctrl+K → Change the Marshal)", " in Settings",
	" with /marshal model", " as your Marshal",
	manualNextStep, "the next step is yours",
	" /view chat pending shows it.", "",
	" /view chat pending shows them.", "",
	" in /marshal settings", " in Settings",
)

// webWords is text in the words of the page.
func webWords(text string) string { return webWordPairs.Replace(text) }
