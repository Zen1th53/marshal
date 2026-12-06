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
func trustExitHighlighted(frame string) (string, bool) {
	lines := plainPaneLines(frame)
	if len(lines) == 0 {
		return "", false
	}
	tail := lines[max(0, len(lines)-25):]
	if !linesContainAny(tail, chatTrustPhrases) {
		return "", false
	}
	noAt, yesAt := -1, -1
	for i, line := range tail {
		highlighted := false
		body := line
		for _, m := range []string{"❯", "›", ">"} {
			if after, ok := strings.CutPrefix(body, m); ok {
				highlighted, body = true, after
				break
			}
		}
		low := strings.ToLower(strings.TrimSpace(body))
		if menuChoice.MatchString(low) {
			low = strings.TrimSpace(low[strings.IndexAny(low, ".)")+1:])
		}
		switch {
		case strings.HasPrefix(low, "no") && (strings.Contains(low, "exit") || strings.Contains(low, "quit")):
			if !highlighted {
				return "", false
			}
			noAt = i
		case strings.HasPrefix(low, "yes"):
			if yesAt < 0 {
				yesAt = i
			}
		}
	}
	if noAt < 0 || yesAt < 0 {
		return "", false
	}
	if yesAt < noAt {
		return "Up", true
	}
	return "Down", true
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
