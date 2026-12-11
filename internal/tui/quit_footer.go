package tui

import "strings"

// The quit question is shown in the footer line itself, highlighted, so it is
// not missed under the key bar. Its keys come first.

// quitHighlight is one row of the quit question, cols wide, highlighted.
func (v boardVisual) quitHighlight(text string, cols int) string {
	if v.theme == nil || v.theme.Mode == ThemeNoColor {
		// No colour and no reverse video: a marker stands for the highlight.
		return PadCell("> "+Truncate(text, max(1, cols-2)), cols)
	}
	return "\x1b[7m" + PadCell(" "+Truncate(text, max(1, cols-1)), cols) + "\x1b[0m"
}

// quitText is the open quit question in one line of plain words.
func (v boardVisual) quitText() string {
	return strings.Join(strings.Fields(cleanBoard(StripANSI(v.quit))), " ")
}

// quitFooterLine is the question as the one footer row: when it does not fit,
// the detail after the keys gives way, never the keys.
func (v boardVisual) quitFooterLine(cols int) string {
	text := v.quitText()
	if VisibleLen(text) > max(1, cols-2) {
		if keys, _, ok := strings.Cut(text, ". "); ok {
			text = keys + "."
		}
	}
	return v.quitHighlight(text, cols)
}

// quitRows is the question wrapped over the bottom rows of a screen cols wide
// and rows high (at most three, fewer on a short screen), all highlighted.
func (v boardVisual) quitRows(cols, rows int) []string {
	most := max(1, min(3, rows-3))
	parts := wrapWords(v.quitText(), max(1, cols-2))
	if len(parts) > most {
		parts = append(parts[:most-1], strings.Join(parts[most-1:], " "))
	}
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = v.quitHighlight(p, cols)
	}
	if len(out) == 0 {
		out = []string{v.quitHighlight("", cols)}
	}
	return out
}
