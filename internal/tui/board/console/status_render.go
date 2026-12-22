package console

import (
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/rivo/uniseg"
)

type statusTone int

const (
	statusNormal statusTone = iota
	statusMuted
	statusAccent
	statusWarn
	statusOK
	statusBold
	statusFocus
)

func (v StatusView) paintStatus(s string, tone statusTone, bar bool) string {
	if v.Plain || s == "" {
		return s
	}
	colors := [...]int{253, 247, 75, 215, 78, 253, 253}
	bg, strip := 232, 235
	if v.Light {
		colors = [...]int{233, 240, 24, 94, 29, 233, 233}
		bg, strip = 231, 254
	}
	if bar {
		bg = strip
	}
	attr := ""
	if tone == statusBold {
		attr = "1;"
	}
	if tone == statusFocus {
		attr = "1;7;"
	}
	return fmt.Sprintf("\x1b[%s38;5;%d;48;5;%dm%s\x1b[0m", attr, colors[tone], bg, s)
}

func statusSpaces(n int) string { return strings.Repeat(" ", max(0, n)) }

func (v StatusView) field(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if n := uniseg.StringWidth(s); n <= w {
		return s + statusSpaces(w-n)
	}
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		if g.Width() >= w {
			start, _ := g.Positions()
			return s[:start] + v.glyph("…", "~") + statusSpaces(w-1)
		}
		w -= g.Width()
	}
	return s
}

// Line supplies plain cells after the focus badge for the home Status callback.
func (v StatusView) Line(b vm.Board, room int) string {
	v.Plain = true
	return v.statusBody(b, room)
}

// RenderLine includes the focus badge and terminal colors.
func (v StatusView) RenderLine(b vm.Board, cols int) string {
	if cols <= 0 {
		return ""
	}
	tag := " TYPE "
	if v.Keys {
		tag = " KEYS "
	}
	if cols < 6 {
		tag = strings.TrimSpace(tag)
	}
	tag = tag[:min(cols, len(tag))]
	return v.paintStatus(tag, statusFocus, false) + v.statusBody(b, cols-len(tag))
}

func (v StatusView) statusBody(b vm.Board, room int) string {
	if room <= 0 {
		return ""
	}
	values := v.values(b)
	preview := vm.PreviewStatus(v.Preference.Layout)
	ids := preview.Enabled
	if preview.CompactMode {
		ids = append([]string{"mode"}, ids...)
		if mode := values["mode"]; mode != "" {
			values["mode"] = mode + v.glyph(" ⇄", " <>")
		}
	}
	advanced, waits := "", ""
	if v.Preference.Advanced {
		advanced = " adv "
	}
	if b.Top.Inbox > 0 {
		waits = fmt.Sprintf(" %d waits ", b.Top.Inbox)
	}
	extra := len(advanced) + len(waits)
	// Count one separator per present segment except the first.
	widths := make(map[string]int, len(ids))
	width := -1
	for _, id := range ids {
		if s := values[id]; s != "" {
			widths[id] = uniseg.StringWidth(s) + 3
			width += widths[id]
		}
	}
	for _, id := range vm.TerminalStatusDropOrder(preview.CompactMode) {
		if max(0, width)+extra <= room {
			break
		}
		width -= widths[id]
		delete(widths, id)
	}
	if width > room && preview.CompactMode && widths["host"] > 0 {
		width -= widths["host"]
		delete(widths, "host")
	}
	if width > room {
		if host := values["host"]; widths["host"] > 0 {
			return v.paintStatus(v.field(host, room), statusWarn, true)
		}
		mode := values["mode"]
		if preview.CompactMode {
			mode = strings.TrimSuffix(mode, v.glyph(" ⇄", " <>"))
		}
		if len(mode) > room {
			mode = mode[:room]
		}
		return v.paintStatus(v.field(mode, room), statusAccent, true)
	}
	var line strings.Builder
	for _, id := range ids {
		if widths[id] == 0 {
			continue
		}
		if line.Len() > 0 {
			line.WriteString(v.paintStatus(v.glyph("›", ">"), statusMuted, true))
		}
		line.WriteString(v.renderSegment(id, values[id], b.Marshal))
	}
	left := room - max(0, width)
	if extra <= left {
		line.WriteString(v.paintStatus(advanced, statusNormal, true))
		line.WriteString(v.paintStatus(waits, statusAccent, true))
		left -= extra
	}
	hint := " tab keys "
	if v.Keys {
		hint = " ? keys "
	}
	if len(hint) > left {
		hint = ""
	}
	line.WriteString(v.paintStatus(statusSpaces(left-len(hint))+hint, statusMuted, true))
	return line.String()
}

// renderSegment adds color only after the whole plain segment fits.
func (v StatusView) renderSegment(id, value string, m vm.Marshal) string {
	paint := func(s string, tone statusTone) string { return v.paintStatus(s, tone, true) }
	tone := statusNormal
	switch id {
	case "mode":
		tone = statusAccent
	case "plan", "time":
		tone = statusMuted
	case "limits":
		if _, pct, ok := displayedLimit(m); ok && pct <= 25 {
			tone = statusWarn
		}
	case "host":
		tone = statusWarn
	case "branch":
		if i := strings.LastIndexByte(value, '?'); i >= 0 && v.Dirty != nil && *v.Dirty > 0 {
			return paint(" "+value[:i], statusNormal) + paint(value[i:]+" ", statusWarn)
		}
	case "task":
		done, remaining := v.glyph("█", "#"), v.glyph("░", "-")
		if i := strings.IndexAny(value, done+remaining); i >= 0 {
			rest := strings.TrimLeft(value[i:], done)
			return paint(" "+value[:i], statusNormal) +
				paint(value[i:len(value)-len(rest)], statusAccent) + paint(rest+" ", statusMuted)
		}
	case "ctx":
		bar := v.glyph("━", "-")
		pct := strings.Trim(value, bar)
		before, after, _ := strings.Cut(value, pct)
		return paint(" "+before, statusAccent) + paint(pct, statusNormal) + paint(after+" ", statusMuted)
	}
	return paint(" "+value+" ", tone)
}
