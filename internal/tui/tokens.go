package tui

import (
	"strconv"
	"strings"
)

// Board design tokens: every colour and provider glyph the Board, the
// vitals row, the chat pane's title and the Providers view draw with.
// Colours carry meaning: green, amber and red are state; needs (Marshal
// orange) is only "the owner must act"; the rest is chrome.

// The dark maps are the default; the light maps are what --theme light
// selects. Every name is in all four maps. "done" and "review" are the
// design's names for "merged" and "verify"; both spellings stay so a
// consumer can move over on its own.
var boardHex = map[string]string{"bg": "0b0e14", "panel": "0f131b", "band": "161b26", "sel": "1d2433", "rule": "262d3c", "fg": "c9d1e3", "dim": "8590a3", "faint": "3a4254", "accent": "8fb3ff", "working": "6fa8ff", "waiting": "e6c35c", "failed": "f2677a", "merged": "7fd69a", "done": "7fd69a", "verify": "c39bff", "review": "c39bff", "white": "ffffff", "needs": "f0943f", "ink": "000000"}
var board256 = map[string]int{"bg": 233, "panel": 233, "band": 235, "sel": 237, "rule": 239, "fg": 252, "dim": 245, "faint": 239, "accent": 111, "working": 75, "waiting": 179, "failed": 203, "merged": 114, "done": 114, "verify": 141, "review": 141, "white": 15, "needs": 215, "ink": 16}

// boardHexLight and board256Light are the Light column of the design: for
// a light terminal. "white" (the old emphasis foreground) and "fg" are the
// light text colour, and "ink" is white, so text laid on a coloured band
// stays readable.
var boardHexLight = map[string]string{"bg": "f6f7f9", "panel": "ffffff", "band": "eef0f4", "sel": "eef0f4", "rule": "dcdfe6", "fg": "1d2330", "dim": "667085", "faint": "c2c7d2", "accent": "2f5fc4", "working": "1f5fbf", "waiting": "8a5a00", "failed": "b3263a", "merged": "17734f", "done": "17734f", "verify": "6b3fb0", "review": "6b3fb0", "white": "1d2330", "needs": "b4510a", "ink": "ffffff"}
var board256Light = map[string]int{"bg": 255, "panel": 231, "band": 255, "sel": 254, "rule": 253, "fg": 234, "dim": 245, "faint": 250, "accent": 26, "working": 26, "waiting": 94, "failed": 124, "merged": 29, "done": 29, "verify": 91, "review": 91, "white": 234, "needs": 130, "ink": 231}

// providerMarks is each provider's glyph, and its ASCII form.
var providerMarks = map[string][2]string{
	"claude": {"✳", "cl"}, "codex": {"⬡", "cx"}, "agy": {"◆", "ag"}, "opencode": {"●", "oc"},
}

// providerOf is the provider a worker id or store name stands for:
// "codex-2" → "codex", "claude-code" → "claude", "antigravity" → "agy".
func providerOf(s string) string {
	switch s {
	case "claude-code":
		return "claude"
	case "antigravity":
		return "agy"
	}
	p, _, _ := strings.Cut(s, "-")
	if _, ok := providerMarks[p]; ok {
		return p
	}
	return ""
}

// providerGlyph is p's glyph, "" for a provider without one.
func providerGlyph(p string, unicode bool) string {
	m, ok := providerMarks[p]
	if !ok {
		return ""
	}
	if !unicode {
		return m[1]
	}
	return m[0]
}

// mark is p's glyph in colour, followed by a space; "" when p has none.
func (v boardVisual) mark(p, color string) string {
	g := providerGlyph(p, v.unicode())
	if g == "" {
		return ""
	}
	if color == "" {
		return g + " "
	}
	return v.fg(color, g) + " "
}

// tmuxColour is a palette token as a tmux colour name ("colour" + index).
func tmuxColour(name string) string { return "colour" + strconv.Itoa(board256[name]) }
