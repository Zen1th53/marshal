package tui

import (
	"context"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/tmux"
)

// A provider CLI asks, on its first start in a folder, whether to trust it.
// Claude Code highlights "No, exit", so an owner who presses Enter at the
// Marshal chat's first screen ends the chat. In the default edition MARSHAL
// moves the highlight to the "Yes" choice of the windows it launched; the
// owner still confirms it. The governed edition leaves every trust prompt
// exactly as the provider draws it (chatTrustDefaultsToYes).

// trustWindow is how long after a launch the trust prompt is looked for: it
// is the provider's first screen.
const trustWindow = 90 * time.Second

// trustExitHighlighted reads a captured frame and reports whether it shows a
// folder-trust prompt whose highlighted choice exits, and the key that moves
// the highlight to the trusting choice ("Down" or "Up").
//
// It answers yes only for one menu that is the trust prompt's own: the exit
// choice is the only highlighted line in the tail, the "Yes" choice belongs
// to the same run of choices (nothing but Yes and No choices between them),
// and the nearest question above that menu is the trust question. Text the
// pane merely shows (a file, tool output, the model's words) that mentions
// trust or quotes "> No, exit" above some other menu moves nothing: there
// the key would land on a choice the owner never looked at.
func trustExitHighlighted(frame string) (string, bool) {
	lines := plainPaneLines(frame)
	if len(lines) == 0 {
		return "", false
	}
	tail := lines[max(0, len(lines)-25):]
	type choice struct {
		highlighted, yes, exit bool
	}
	choices := make([]choice, len(tail))
	noAt, marked := -1, 0
	for i, line := range tail {
		body := line
		for _, m := range []string{"❯", "›", ">"} {
			if after, ok := strings.CutPrefix(body, m); ok {
				choices[i].highlighted, body = true, after
				marked++
				break
			}
		}
		low := strings.ToLower(strings.TrimSpace(body))
		if menuChoice.MatchString(low) {
			low = strings.TrimSpace(low[strings.IndexAny(low, ".)")+1:])
		}
		switch {
		case strings.HasPrefix(low, "no") && (strings.Contains(low, "exit") || strings.Contains(low, "quit")):
			choices[i].exit = true
			if choices[i].highlighted {
				noAt = i
			}
		case strings.HasPrefix(low, "yes"):
			choices[i].yes = true
		}
	}
	// The exit choice is highlighted, and nothing else is.
	if noAt < 0 || marked != 1 {
		return "", false
	}
	// The nearest Yes of the same menu: only choices lie between.
	yesAt := -1
	for _, step := range []int{-1, 1} {
		for i := noAt + step; i >= 0 && i < len(tail) && (choices[i].yes || choices[i].exit); i += step {
			if choices[i].yes && (yesAt < 0 || abs(i-noAt) < abs(yesAt-noAt)) {
				yesAt = i
				break
			}
		}
	}
	if yesAt < 0 {
		return "", false
	}
	// The question this menu answers is the trust question: the nearest
	// line with a question mark above the menu, with the line after it
	// (a wrapped question), or, when no line above asks anything, the few
	// lines right above the menu.
	top := min(noAt, yesAt)
	for top > 0 && (choices[top-1].yes || choices[top-1].exit) {
		top--
	}
	asked := -1
	for i := top - 1; i >= 0; i-- {
		if strings.Contains(tail[i], "?") {
			asked = i
			break
		}
	}
	question := tail[max(0, top-6):top]
	if asked >= 0 {
		question = tail[asked:min(top, asked+2)]
	}
	if !linesContainAny(question, chatTrustPhrases) {
		return "", false
	}
	if yesAt < noAt {
		return "Up", true
	}
	return "Down", true
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// moveTrustHighlight looks at a just-launched pane and, when its trust
// prompt highlights the choice that exits, moves the highlight once to the
// choice that trusts. It reports whether it moved it.
func moveTrustHighlight(ctx context.Context, pane string) bool {
	if !chatTrustDefaultsToYes || pane == "" {
		return false
	}
	frame, err := tmux.CaptureVisiblePane(ctx, pane)
	if err != nil {
		return false
	}
	return moveTrustHighlightIn(ctx, pane, frame)
}

// moveTrustHighlightIn is moveTrustHighlight for a frame of the pane the
// caller already captured: it runs a tmux command only to move the highlight.
func moveTrustHighlightIn(ctx context.Context, pane, frame string) bool {
	if !chatTrustDefaultsToYes || pane == "" {
		return false
	}
	key, ok := trustExitHighlighted(frame)
	if !ok {
		return false
	}
	_, err := tmux.RunCommand(ctx, "send-keys", "-t", pane, key)
	return err == nil
}
