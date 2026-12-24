package console

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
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
	r := v.values(b)
	values := r.text
	preview := vm.PreviewStatus(v.Preference.Layout)
	ids := preview.Enabled
	if preview.CompactMode {
		ids = append([]string{"mode"}, ids...)
		// The arrows say that the mode can be switched.
		if mode := values["mode"]; mode != "" && !marshal.AutoLocked() {
			values["mode"] = mode + v.glyph(" ⇄", " <>")
		}
	}
	advanced, waits := "", ""
	if v.Preference.Advanced {
		advanced = " adv "
	}
	// The count of the window's title and of the Web Board. No number stands
	// here while it is not exact.
	if a := vm.OwnerAttention(b, vm.ProjectConsole(b)); a != nil {
		waits = " waits "
		if n, exact := a.Waiting(); exact {
			waits = fmt.Sprintf(" %d waits ", n)
		}
	}
	extra := len(advanced) + len(waits)
	// Each segment has two spaces and shares a separator with its neighbour.
	widths := make(map[string]int, len(ids))
	width := -1
	set := func(id, text string) {
		width -= widths[id]
		widths[id] = 0
		values[id] = text
		if text != "" {
			widths[id] = uniseg.StringWidth(text) + 3
			width += widths[id]
		}
	}
	showLimits, showResets := slices.Contains(ids, "limits"), slices.Contains(ids, "resets")
	var resetTone vm.Tone
	refit := func(tier vm.StatusTier) {
		limits, resets, tone := v.quota(r.status, tier, showLimits)
		if showLimits {
			set("limits", limits)
		}
		if showResets {
			set("resets", resets)
			resetTone = tone
		}
	}
	for _, id := range ids {
		if id != "limits" && id != "resets" {
			set(id, values[id])
		}
	}
	refit(vm.StatusFull)
	// Leave the owner a way to open the Web page, Functions and conversations
	// even when optional metrics would otherwise fill the line. The buttons never
	// cost the model its name: Conversations shortens to Chats, then goes,
	// then Web. Functions, which also has the Web page, goes last.
	reserve := 0
	if v.Cells != nil && room >= 40 {
		model := extra - 1
		for _, id := range []string{"host", "mode", "engine"} {
			model += widths[id]
		}
		steps := []string{" Functions  Chats  Web  tab keys ", " Functions  Web  tab keys ", " Functions  tab keys "}
		if room >= 64 {
			steps = append([]string{" Functions  Conversations  Web  tab keys "}, steps...)
		}
		for _, step := range steps {
			if model+len(step) <= room {
				reserve = len(step)
				break
			}
		}
	}
	fits := func() bool { return max(0, width)+extra+reserve <= room }
	for _, id := range vm.TerminalStatusDropOrder(preview.CompactMode) {
		if id == "engine" || id == "mode" {
			reserve = 0 // keep the engine and mode before the extra buttons
		}
		if fits() {
			break
		}
		// Follow the Web fit sequence. Bars yield before tokens, then
		// changed lines and pull request, workers, countdowns, model and the second window before plan.
		switch id {
		case "turn":
			if widths["turn"] > 0 {
				set("turn", r.shortTurn)
			}
		case "tokens":
			if widths["task"] > 0 {
				set("task", r.shortTask+r.workers)
			}
			if widths["ctx"] > 0 {
				set("ctx", fmt.Sprintf("%d%%", b.Marshal.ContextPct))
			}
		case "plan":
			if widths["branch"] > 0 {
				set("branch", r.branchText(true))
			}
			if !fits() && widths["task"] > 0 {
				set("task", r.shortTask)
			}
			if !fits() {
				refit(vm.StatusMedium)
			}
			// While room is held for buttons, the lower segments make it.
			if !fits() && reserve == 0 && widths["engine"] > 0 && b.Marshal.Provider != "" {
				set("engine", v.label(b.Marshal.Provider))
			}
			if !fits() {
				refit(vm.StatusShort)
			}
		}
		if fits() {
			break
		}
		set(id, "")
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
		if v.Cells != nil && mode == b.Top.WorkMode {
			v.Cells("mode", 0, len(mode))
		}
		return v.paintStatus(v.field(mode, room), statusAccent, true)
	}
	var line strings.Builder
	offset := 0
	for _, id := range ids {
		if widths[id] == 0 {
			continue
		}
		if line.Len() > 0 {
			line.WriteString(v.paintStatus(v.glyph("›", ">"), statusMuted, true))
		}
		if v.Cells != nil {
			v.Cells(id, offset, offset+widths[id]-1)
		}
		offset += widths[id]
		line.WriteString(v.renderSegment(id, values[id], b.Marshal, r, resetTone))
	}
	left := room - max(0, width)
	if extra <= left {
		if v.Cells != nil {
			at := max(0, width)
			if advanced != "" {
				v.Cells("advanced", at, at+len(advanced))
			}
			if waits != "" {
				v.Cells("waits", at+len(advanced), at+extra)
			}
		}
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
	if v.Cells != nil {
		if hint != "" {
			v.Cells("keys", room-len(hint), room)
		}
		add := func(label, button string) {
			end := room - len(hint)
			v.Cells(label, end-len(button), end)
			hint = button + hint
		}
		// Conversations and the Web page are also reached from Functions, so
		// their buttons never stand without it.
		if spare := left - len(" Functions ") - len(hint); spare >= 0 {
			if web := " Web "; len(web) <= spare {
				add("Web", web)
				spare -= len(web)
				for _, button := range []string{" Conversations ", " Chats "} {
					if len(button) <= spare {
						add("Conversations", button)
						break
					}
				}
			}
			add("Functions", " Functions ")
		}
	}
	line.WriteString(v.paintStatus(statusSpaces(left-len(hint))+hint, statusMuted, true))
	return line.String()
}

type statusPart struct {
	text string
	tone statusTone
}

// paintParts colors the parts of one segment and puts a space at both ends. A
// space between two parts belongs to the one before it.
func (v StatusView) paintParts(parts []statusPart) string {
	parts = slices.DeleteFunc(parts, func(p statusPart) bool { return p.text == "" })
	var line strings.Builder
	for i, p := range parts {
		text := p.text
		if i == 0 {
			text = " " + text
		} else {
			text = strings.TrimPrefix(text, " ")
		}
		if i == len(parts)-1 || strings.HasPrefix(parts[i+1].text, " ") {
			text += " "
		}
		line.WriteString(v.paintStatus(text, p.tone, true))
	}
	return line.String()
}

// renderSegment adds color only after the whole plain segment fits.
func (v StatusView) renderSegment(id, value string, m vm.Marshal, r statusReadings, resetTone vm.Tone) string {
	paint := func(s string, tone statusTone) string { return v.paintStatus(s, tone, true) }
	tone := statusNormal
	switch id {
	case "mode":
		tone = statusAccent
	case "plan", "time":
		tone = statusMuted
	case "limits":
		pct := m.WeeklyPct
		if pct < 0 || pct > 100 {
			pct = m.Limit5hPct
		}
		if limits := r.status.Limits; limits != nil && !limits.Stale && pct >= 0 && pct <= 25 {
			tone = statusWarn
		}
	case "resets":
		if resetTone == vm.ToneBad || resetTone == vm.ToneWarn {
			tone = statusWarn
		}
	case "host":
		tone = statusWarn
	case "branch":
		parts := []statusPart{{r.branch, statusNormal}, {r.dirty, statusWarn}}
		if value != r.branchText(true) {
			parts = append(parts, statusPart{r.added, statusOK}, statusPart{r.removed, statusWarn}, statusPart{r.pull, statusAccent})
		}
		return v.paintParts(parts)
	case "task":
		done, remaining := v.glyph("█", "#"), v.glyph("░", "-")
		workers := statusPart{tone: statusWarn}
		if r.atCap && r.workers != "" && strings.HasSuffix(value, r.workers) {
			value, workers.text = strings.TrimSuffix(value, r.workers), r.workers
		}
		if i := strings.IndexAny(value, done+remaining); i >= 0 {
			rest := strings.TrimLeft(value[i:], done)
			return v.paintParts([]statusPart{{value[:i], statusNormal}, {value[i : len(value)-len(rest)], statusAccent}, {rest, statusMuted}, workers})
		}
		return v.paintParts([]statusPart{{value, tone}, workers})
	case "ctx":
		bar := v.glyph("━", "-")
		pct := strings.Trim(value, bar)
		before, after, _ := strings.Cut(value, pct)
		return paint(" "+before, statusAccent) + paint(pct, statusNormal) + paint(after+" ", statusMuted)
	}
	return paint(" "+value+" ", tone)
}
