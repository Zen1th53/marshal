package tui

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// deliverEnterTries and deliverEnterWait are what callers of
	// deliverChatTurnAs still pass; nothing waits for them any more.
	deliverEnterTries = 3
	deliverEnterWait  = 700 * time.Millisecond
)

var claudePastedText = regexp.MustCompile(`^\[Pasted text #\d+ \+(\d+) lines\]$`)

// ownChatComposer compares the whole visible composer, including wrapped
// rows, rather than searching for the message somewhere in the transcript.
// Collapsed pastes must match the provider's character or line count.
func ownChatComposer(frame, text string) bool {
	content, ok := chatComposer(frame)
	if !ok || text == "" {
		return false
	}
	if ownComposerText(frame, text) || content == fmt.Sprintf("[Pasted Content %d chars]", utf8.RuneCountInString(text)) {
		return true
	}
	if match := claudePastedText.FindStringSubmatch(content); match != nil {
		lines, _ := strconv.Atoi(match[1])
		return lines == strings.Count(text, "\n")+1
	}
	return false
}

// compactText drops every space, so a message compares equal however the
// provider wrapped it.
func compactText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// clippedFragmentMin is the least of a clipped input that may be compared:
// a few characters could be anyone's.
const clippedFragmentMin = 16

// ownComposerText reports whether the input holds exactly text: the whole of
// it, or, when the provider shows only part of a tall input ("─── ↑ 9 more
// ───"), rows that are exactly the matching part of text. A provider's
// placeholder for a paste is not text and is not matched here.
func ownComposerText(frame, text string) bool {
	content, clip, ok := chatComposerBox(frame)
	if !ok || text == "" {
		return false
	}
	shown, want := compactText(content), compactText(text)
	switch {
	case !clip.above && !clip.below:
		return shown == want
	case utf8.RuneCountInString(shown) < clippedFragmentMin:
		return false
	case clip.above && clip.below:
		return strings.Contains(want, shown)
	case clip.above:
		return strings.HasSuffix(want, shown)
	default:
		return strings.HasPrefix(want, shown)
	}
}

// claudeClippedRule is the rule Claude Code draws at the edge of an input
// too tall for its pane: "─── ↑ 9 more ───" when rows are scrolled off above
// (the prompt row with them), "─── ↓ 5 more ───" when rows are below.
var claudeClippedRule = regexp.MustCompile(`^[─━═]+\s*([↑↓])\s*\d+\s+more\b`)

// clippedRule reports which way line is an input box's clipped edge.
func clippedRule(line string) (above, below bool) {
	m := claudeClippedRule.FindStringSubmatch(strings.TrimSpace(StripANSI(line)))
	if m == nil {
		return false, false
	}
	return m[1] == "↑", m[1] == "↓"
}

// composerClip says the input box is shown only in part.
type composerClip struct{ above, below bool }

func chatComposer(frame string) (string, bool) {
	content, _, ok := chatComposerBox(frame)
	return content, ok
}

// chatComposerBox reads the input box bottom up. In a pane too short for the
// input, Claude Code scrolls the prompt row away and draws "↑ N more" on the
// box's top rule: the rows below that rule are then the input, and a prompt
// row higher up is an earlier turn in the transcript, not the input.
func chatComposerBox(frame string) (string, composerClip, bool) {
	return chatComposerBoxWithSeparator(frame, "")
}

func chatComposerBoxWithSeparator(frame, separator string) (string, composerClip, bool) {
	lines := strings.Split(StripANSI(frame), "\n")
	// below is set once the scan has passed a "↓ N more" bottom rule.
	var clip composerClip
	for i := len(lines) - 1; i >= 0; i-- {
		if above, below := clippedRule(lines[i]); below {
			clip.below = true
			continue
		} else if above {
			clip.above = true
			content := ""
			for _, line := range lines[i+1:] {
				trimmed := strings.TrimSpace(line)
				rule := strings.HasPrefix(trimmed, "─") || strings.HasPrefix(trimmed, "━") || strings.HasPrefix(trimmed, "═")
				if trimmed == "" || rule {
					break
				}
				content += separator + strings.Trim(line, " │┃║|")
			}
			return strings.TrimSpace(content), clip, true
		}
		body := strings.TrimLeft(lines[i], " │┃║|")
		for _, marker := range promptMarkers {
			// Claude Code v2.1 draws its prompt as "❯" and a NO-BREAK SPACE
			// (U+00A0), not an ASCII space; an empty input is the bare marker
			// once trailing spaces are trimmed.
			after, found := strings.CutPrefix(body, marker)
			if !found || after != "" && after[0] != ' ' && !strings.HasPrefix(after, " ") {
				continue
			}
			content := strings.TrimRight(promptRest(lines[i]), " │┃║|")
			for _, line := range lines[i+1:] {
				trimmed := strings.TrimSpace(line)
				// Codex pastes can contain blank paragraph rows before its
				// model footer; those rows do not end the input.
				if marker == "›" && trimmed == "" {
					continue
				}
				codexFooter := marker == "›" && strings.HasPrefix(strings.ToLower(trimmed), "gpt-") && strings.Contains(trimmed, " · ")
				// Claude Code draws its input between two rules with
				// hints below; the rule ends the input as a box does.
				rule := strings.HasPrefix(trimmed, "─") || strings.HasPrefix(trimmed, "━") || strings.HasPrefix(trimmed, "═")
				if trimmed == "" || codexFooter || rule || strings.HasPrefix(trimmed, "╰") || strings.HasPrefix(trimmed, "└") {
					break
				}
				content += separator + strings.Trim(line, " │┃║|")
			}
			return strings.TrimSpace(content), clip, true
		}
	}
	return "", composerClip{}, false
}

// errChatUnsubmitted is a message left unsent in an earlier version's chat
// window. The last caller's change removes it.
var errChatUnsubmitted = errors.New("the Marshal chat has not taken the message yet")

// errChatNotReady is a chat that cannot take a message yet, with nothing for
// the owner to send or clear. It is errChatBusy to callers that only wait.
var errChatNotReady = fmt.Errorf("%w: not ready for a message", errChatBusy)

// deliverChatTurnAs refuses: messages go to the Marshal through
// sendMarshalChat, never into another program's screen. Nothing was sent, so
// the caller keeps the request. The last caller's change removes it.
func deliverChatTurnAs(context.Context, oldChatRunner, composerDialect, string, string, int, time.Duration) error {
	return errChatNotReady
}

// submitChatTurnAs refuses, as deliverChatTurnAs does. The last caller's
// change removes it.
func submitChatTurnAs(context.Context, oldChatRunner, composerDialect, string, string, int, time.Duration, bool) error {
	return errChatNotReady
}

// oldChatRunner is the command runner callers still pass; it is never called.
type oldChatRunner = func(context.Context, ...string) ([]byte, error)
