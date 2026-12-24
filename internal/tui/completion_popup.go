package tui

import (
	"fmt"
	"slices"
	"strings"
)

// maxPopupRows bounds the completion list so it never crowds out the workspace.
const maxPopupRows = 8

// completionName is the width of the name column.
const completionName = 14

// renderCompletionPopup draws the candidate list as rows of the current frame.
//
// It returns lines, not terminal output. The screen model places them, so
// opening, cycling and closing the popup all repaint in place and never add to
// scrollback — which is what pressing Tab repeatedly used to do.
func renderCompletionPopup(matches []string, selected int, th *Theme, cols int, descriptions ...map[string]string) []string {
	return completionWindow(matches, selected, max(0, selected-maxPopupRows+1), th, cols, descriptions...)
}

func completionWindow(matches []string, selected, start int, th *Theme, cols int, descriptions ...map[string]string) []string {
	if len(matches) == 0 {
		return nil
	}
	if th == nil {
		th = NewTheme(ThemeDefault, true, true)
	}

	end := start + maxPopupRows
	if end > len(matches) {
		end = len(matches)
	}

	description := func(label string) string {
		if len(descriptions) > 0 && descriptions[0][label] != "" {
			return descriptions[0][label]
		}
		return describeCompletion(label)
	}
	widest, name := 0, completionName
	if !strings.HasPrefix(matches[0], "/") && slices.Contains(matches, moreActions) {
		for _, m := range matches {
			name = max(name, VisibleLen(m)+2)
		}
	}
	for _, m := range matches[start:end] {
		if l := max(name, VisibleLen(m)) + VisibleLen(description(m)) + 2; l > widest {
			widest = l
		}
	}
	boxWidth := widest + 3
	if boxWidth > cols-4 {
		boxWidth = cols - 4
	}
	if boxWidth < 24 {
		boxWidth = 24
	}

	inner := boxWidth - 2
	var out []string
	out = append(out, "  "+th.Colorize(th.Muted,
		th.BoxTopLeft+strings.Repeat(th.BoxHoriz, inner)+th.BoxTopRight))

	for i := start; i < end; i++ {
		label := matches[i]
		desc := description(label)

		row := fmt.Sprintf(" %s %s", PadCell(label, max(name, VisibleLen(label))), th.Colorize(th.Muted, desc))
		row = PadCell(row, inner)
		if i == selected {
			row = th.Colorize(th.Reverse, row)
		}
		out = append(out, "  "+th.Colorize(th.Muted, th.BoxVert)+row+th.Colorize(th.Muted, th.BoxVert))
	}

	hint := fmt.Sprintf(" %d/%d · ↑↓ select · Tab complete · Enter accept/run · Esc close",
		selected+1, len(matches))
	if len(matches) > 0 && !strings.HasPrefix(matches[0], "/") && slices.Contains(matches, moreActions) {
		hint = " Click one, or ↑↓ and Enter · a word after / finds a command · Esc closes"
	}
	out = append(out, "  "+th.Colorize(th.Muted,
		th.BoxBottomLeft+strings.Repeat(th.BoxHoriz, inner)+th.BoxBottomRight))
	out = append(out, "  "+th.Colorize(th.Muted, Truncate(hint, cols-4)))

	return out
}

// completionLines is the open list as it is drawn now.
func (w *Workspace) completionLines(cols int) []string {
	return completionWindow(w.completions, w.completionIndex, w.completionFirst, w.theme, cols, w.completionDescriptions())
}

// describeCompletion looks up a one-line purpose for a candidate from the
// capability registry, so the list explains itself rather than requiring the
// operator to already know every command.
func describeCompletion(candidate string) string {
	if !strings.HasPrefix(candidate, "/") {
		return ""
	}
	switch candidate {
	case "/?":
		return "List actions and commands"
	case "/agents":
		candidate = "/roster" // the same command
	case "/agy", "/antigravity":
		return "Open a conversation of your own with Antigravity"
	}
	for _, cap := range GlobalRegistry.All() {
		surface := strings.TrimSpace(cap.TUISurface)
		if surface == "" {
			continue
		}
		if strings.Fields(surface)[0] == candidate {
			return cap.Name
		}
	}
	return ""
}
