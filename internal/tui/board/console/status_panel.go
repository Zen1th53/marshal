package console

import (
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/rivo/uniseg"
)

// StatusSpot is a place of the open editor that takes a click: Key is the key it
// stands for, pressed on the row of the segment Item when that is not negative.
type StatusSpot struct {
	Row, From, To, Item int
	Key                 string
}

// StatusClose is the key of the words that close the editor, statusCloses.
const (
	StatusClose  = "esc"
	statusCloses = "esc close"
)

// Panel returns the editor rectangle within the available conversation area
// (excluding pinned header, rule, prompt and status). Anchor it at bottom
// right. Wide terminals get a right split, narrow ones a bottom sheet.
func (v StatusView) Panel(b vm.Board, cols, height int) []string {
	if !v.Open || cols <= 0 || height <= 0 {
		return nil
	}
	presets := vm.StatusPresets()
	layout := v.Preference.Layout
	bodyLen := len(presets) + 1 + len(layout)
	side := cols >= 100
	w, h := cols, min(height, bodyLen+3, max(7, height*68/100))
	if side {
		w, h = min(62, cols*48/100), height
	}
	inside := w - 4
	if side {
		inside++
	}
	labels := vm.StatusLabels()
	r := v.values(b)
	values := r.text
	// Preview each switch independently, even when the other one is off.
	previewWidth := inside - 32
	for _, tier := range []vm.StatusTier{vm.StatusMedium, vm.StatusShort} {
		if uniseg.StringWidth(values["limits"]) <= previewWidth && uniseg.StringWidth(values["resets"]) <= previewWidth {
			break
		}
		limits, resets, _ := v.quota(r.status, tier, false)
		if uniseg.StringWidth(values["limits"]) > previewWidth {
			values["limits"] = limits
		}
		if uniseg.StringWidth(values["resets"]) > previewWidth {
			values["resets"] = resets
		}
	}
	if uniseg.StringWidth(values["task"]) > previewWidth {
		values["task"] = r.shortTask + r.workers
	}
	if uniseg.StringWidth(values["task"]) > previewWidth {
		values["task"] = r.shortTask
	}
	if uniseg.StringWidth(values["turn"]) > previewWidth {
		values["turn"] = r.shortTurn
	}
	if uniseg.StringWidth(values["branch"]) > previewWidth {
		values["branch"] = r.branchText(true)
	}
	// The line has no room for what the last answer took. The row of the tokens
	// shows it, or on a wide terminal the line above the keys.
	answer := ""
	if r.answer != "" && v.Selected >= 0 && v.Selected < len(layout) && layout[v.Selected].ID == "tokens" {
		answer = "Last answer: " + r.answer
		if all := values["tokens"] + v.glyph(" · ", " - ") + r.answer; !side && uniseg.StringWidth(all) <= previewWidth {
			values["tokens"] = all
		}
	}
	if h < 5 || inside < 6 {
		title := "Status line"
		if v.Selected >= 0 && v.Selected < len(layout) {
			title = "> " + labels[layout[v.Selected].ID]
		}
		return []string{v.paintStatus(v.field(title, w), statusBold, false)}
	}

	// A line of the owner's own is none of the presets; the title says so.
	active := vm.PreviewStatus(layout).PresetID
	heading := "Status line"
	if active == "" {
		heading += v.glyph(" · ", " - ") + "custom"
	}
	paint := func(s string, t statusTone) string { return v.paintStatus(s, t, false) }
	vertical := paint(v.glyph("│", "|"), statusMuted)
	rule := v.glyph("─", "-")
	prefix, suffix := vertical+" ", " "+vertical
	room := h - 3
	lines := make([]string, 0, h)
	spot := func(from, to, item int, key string) {
		if v.Spots != nil && from < to {
			v.Spots(StatusSpot{Row: len(lines), From: 2 + from, To: 2 + to, Item: item, Key: key})
		}
	}
	closes := func() string {
		return paint(StatusClose, statusAccent) + paint(strings.TrimPrefix(statusCloses, StatusClose), statusNormal)
	}
	if side {
		suffix = " "
		room = h - 4
		spot(inside-len(statusCloses), inside, -1, StatusClose)
		lines = append(lines, prefix+paint(v.field(heading, inside-len(statusCloses)), statusBold)+closes()+suffix, prefix+paint(statusSpaces(inside), statusNormal)+suffix)
	} else {
		title := " " + strings.TrimSpace(v.field(heading, w-8)) + " "
		top := paint(v.glyph("┌", "+")+rule, statusMuted) + paint(title, statusBold)
		// A sheet too narrow for the words closes with a click beside it.
		if left := w - 3 - uniseg.StringWidth(title); left > len(statusCloses)+3 {
			spot(w-5-len(statusCloses), w-5, -1, StatusClose)
			top += paint(strings.Repeat(rule, left-len(statusCloses)-3)+" ", statusMuted) + closes() + paint(" "+rule+v.glyph("┐", "+"), statusMuted)
		} else {
			top += paint(strings.Repeat(rule, left)+v.glyph("┐", "+"), statusMuted)
		}
		lines = append(lines, top)
	}
	focus := len(presets) + 1 + v.Selected
	start := min(max(0, bodyLen-room), max(0, focus-room+min(room, 4)))
	for i := start; i < start+room; i++ {
		row := paint(statusSpaces(inside), statusNormal)
		switch {
		case i < len(presets):
			p := presets[i]
			spot(0, inside, -1, strconv.Itoa(i+1))
			name, check := statusNormal, "  "
			if p.ID == active {
				name, check = statusBold, v.glyph("✓ ", "* ")
			}
			suggestion := ""
			if p.Suggested {
				suggestion = "Marshal suggests"
			}
			row = paint(strconv.Itoa(i+1)+" ", statusAccent) + paint(v.field(p.Name, min(inside-2, 12)), name) +
				paint(v.field(check, min(inside-14, 2)), statusOK) + paint(v.field(suggestion, inside-16), statusMuted)
		case i > len(presets) && i < bodyLen:
			segment := layout[i-len(presets)-1]
			spot(0, inside, i-len(presets)-1, " ")
			cursor, box := "  ", "[ ] "
			label, mark := statusMuted, statusMuted
			if segment.Enabled {
				box, label, mark = "[x] ", statusNormal, statusOK
			}
			if i == focus {
				cursor, label = v.glyph("› ", "> "), statusBold
			}
			row = paint(cursor, statusAccent) + paint(box, mark) + paint(v.field(labels[segment.ID], min(24, inside-6)), label) +
				paint(v.field(values[segment.ID], inside-32)+statusSpaces(min(2, inside-30)), statusMuted)
		}
		lines = append(lines, prefix+row+suffix)
	}
	if side {
		lines = append(lines, prefix+paint(v.field(answer, inside), statusNormal)+suffix)
	}
	// Every word of the last row is one cell for each letter.
	at := 0
	for _, part := range v.footerParts(inside) {
		if part.key != "" {
			spot(at, min(inside, at+len([]rune(part.text))), -1, part.key)
		}
		at += len([]rune(part.text))
	}
	lines = append(lines, prefix+v.statusFooter(inside)+suffix)
	if !side {
		bottom := strings.Repeat(rule, w-2)
		if room < bodyLen && w >= 13 {
			bottom = strings.Repeat(rule, w-13) + " j/k more " + rule
		}
		lines = append(lines, paint(v.glyph("└", "+")+bottom+v.glyph("┘", "+"), statusMuted))
	}
	return lines
}

// footerWords are the keys of the editor, each followed by what it does.
func (v StatusView) footerWords(width int) []string {
	parts := []string{"space", " toggle  ", "shift+" + v.glyph("↑↓", "up/down"), " move  ", "1-4", " preset"}
	if v.ASCII && width < len(strings.Join(parts, "")) {
		parts[2] = "J/K"
	}
	return parts
}

type footerPart struct{ text, key string }

// footerParts are the same words by the key that a click on them presses.
func (v StatusView) footerParts(width int) []footerPart {
	w := v.footerWords(width)
	up, down := w[2], ""
	switch w[2] {
	case "J/K":
		return []footerPart{{w[0] + w[1], " "}, {"J", "J"}, {"/K" + w[3], "K"}, {w[4] + w[5], ""}}
	default:
		if at := strings.IndexAny(w[2], "↓/"); at > 0 {
			up, down = w[2][:at], w[2][at:]
		}
	}
	return []footerPart{{w[0] + w[1], " "}, {up, "K"}, {down + w[3], "J"}, {w[4] + w[5], ""}}
}

func (v StatusView) statusFooter(width int) string {
	parts := v.footerWords(width)
	// Fit once before styling. Each shortcut and description uses one cell
	// per rune, including the ellipsis when the last visible span is cut.
	row := []rune(v.field(strings.Join(parts, ""), width))
	var out strings.Builder
	for i, part := range parts {
		n := min(len(row), len([]rune(part)))
		tone := statusNormal
		if i%2 == 0 {
			tone = statusAccent
		}
		out.WriteString(v.paintStatus(string(row[:n]), tone, false))
		row = row[n:]
	}
	out.WriteString(v.paintStatus(string(row), statusNormal, false))
	return out.String()
}
