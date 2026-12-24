package console

import (
	"fmt"
	"strings"

	"github.com/rivo/uniseg"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

type panelBody struct {
	StatusView
	width       int
	title, foot string
	lines       []string
	focus       int
	opened      int // rows of the opened log line, from focus on
	places      []PanelPlace
}

// opens makes the lines from first on a place that opens the row called name.
func (b *panelBody) opens(first int, name string) {
	for row := first; row < len(b.lines); row++ {
		b.places = append(b.places, PanelPlace{Row: row, X1: b.width, Key: "enter", row: name})
	}
}

// footPlaces are the words of the last line that name a key: "esc close".
func (b *panelBody) footPlaces(row int) []PanelPlace {
	var out []PanelPlace
	x := 0
	for _, part := range strings.Split(b.foot, "  ") {
		key, _, _ := strings.Cut(part, " ")
		end := x + uniseg.StringWidth(part)
		if (key == "enter" || key == "esc" || key == "f" || key == "v") && x < b.width {
			out = append(out, PanelPlace{Row: row, X0: x, X1: min(end, b.width), Key: key})
		}
		x = end + 2
	}
	return out
}

func (b *panelBody) paint(s string, t statusTone) string { return b.paintStatus(s, t, false) }
func (b *panelBody) row(s string, t statusTone) {
	b.lines = append(b.lines, b.paint(b.field(s, b.width), t))
}

func (b *panelBody) item(selected bool, label, detail string, t statusTone) {
	mark, tone := "  ", statusNormal
	if selected {
		mark, tone = b.glyph("› ", "> "), statusBold
		b.focus = len(b.lines)
	}
	b.lines = append(b.lines, b.paint(mark, statusAccent)+b.paint(label, t)+b.paint(b.field(detail, b.width-2-uniseg.StringWidth(label)), tone))
}

func (b *panelBody) logRows(l panelLogs) {
	b.title = "Logs"
	b.foot = "j/k move  enter open"
	if len(l.shown) == 0 {
		b.row("no lines match", statusMuted)
		b.foot = ""
	}
	for _, f := range []struct {
		key, name, value string
		options          []string
	}{
		{"f", "source", l.source, l.sources}, {"v", "level", l.level, l.levels},
	} {
		if len(f.options) == 0 && f.value == "" {
			continue
		}
		value := f.value
		if value == "" {
			value = "all"
		}
		b.foot += "  " + f.key + " " + f.name + " " + value
	}
	b.foot = strings.TrimSpace(b.foot)
	if uniseg.StringWidth(b.foot) > b.width {
		b.foot = strings.Replace(b.foot, "j/k move  enter open", "j/k enter", 1)
	}
	var last panelEvent
	for i, e := range l.shown {
		if i == 0 || last.Source != e.Source || last.Task != e.Task || last.Branch != e.Branch {
			left := e.Source
			for _, part := range []string{e.Task, e.Branch} {
				if part != "" {
					left = strings.TrimSpace(left + "  " + part)
				}
			}
			right := ""
			if !e.at.IsZero() {
				right = " " + e.at.Format("15:04:05")
			}
			if b.width <= len(right)+2 {
				right = ""
			}
			w := min(b.width-len(right)-1, uniseg.StringWidth(left)+1)
			b.lines = append(b.lines, b.paint(b.field(left, w), statusAccent)+b.paint(strings.Repeat(b.glyph("─", "-"), b.width-w-len(right))+right, statusMuted))
		}
		last = e
		tone := statusMuted
		if e.Level == "warn" || e.Level == "error" {
			tone = statusWarn
		}
		level := ""
		if len(l.levels) > 0 && b.width >= 10 {
			level = b.field(e.Level, 6)
		}
		first := len(b.lines)
		text := e.text
		if e.count > 1 {
			text += fmt.Sprintf(" %s%d", b.glyph("×", "x"), e.count)
		}
		if i != l.cursor || !l.expanded {
			b.item(i == l.cursor, level, text, tone)
			b.opens(first, e.ID)
			continue
		}
		indent := 2 + uniseg.StringWidth(level)
		rows := wrap(text, b.width-indent)
		b.item(true, level, rows[0], tone)
		for _, row := range rows[1:] {
			b.row(statusSpaces(indent)+row, statusBold)
		}
		if e.detail != "" {
			for _, row := range wrap(e.detail, b.width-4) {
				b.row("    "+row, statusMuted)
			}
		}
		fields := strings.TrimSpace(e.Source + "  " + e.Level)
		if !e.at.IsZero() {
			fields += "  " + e.at.Format("2006-01-02 15:04:05")
		}
		if fields = strings.TrimSpace(fields); fields != "" {
			// One row where it fits, as the panel always showed it.
			rows := []string{fields}
			if uniseg.StringWidth(fields) > b.width-4 {
				rows = wrap(fields, b.width-4)
			}
			for _, row := range rows {
				b.row("    "+row, statusMuted)
			}
		} else if e.detail == "" {
			b.row("    no further fields", statusMuted)
		}
		b.opened = len(b.lines) - b.focus
		b.opens(first, e.ID)
	}
}

func (b *panelBody) runRows(p *Panels) {
	b.title = "Runs"
	if p.auto {
		b.title = "Tasks"
	}
	if len(p.tasks) == 0 {
		b.row("nothing has run yet", statusMuted)
		return
	}
	b.foot = "j/k move  enter open  esc close"
	for i, t := range p.tasks {
		first := len(b.lines)
		state := min(15, b.width/3)
		worker := min(9, b.width/5)
		tone := statusMuted
		switch t.lane {
		case "building", "review":
			tone = statusAccent
		case "merged":
			tone = statusOK
		}
		mark, name := "  ", statusNormal
		if i == p.task {
			mark, name = b.glyph("› ", "> "), statusBold
			b.focus = len(b.lines)
		}
		b.lines = append(b.lines, b.paint(mark, statusAccent)+b.paint(b.field(t.name, b.width-3-state-worker), name)+
			b.paint(" "+b.field(t.worker, worker), statusMuted)+b.paint(b.field(t.lane, state), tone))
		if i != p.task || !p.expand {
			b.opens(first, t.key())
			continue
		}
		detail := t.detail
		if len(detail) == 0 {
			detail = []string{"no further details"}
		}
		for _, d := range detail {
			for _, row := range wrap(d, b.width-4) {
				b.row("    "+row, statusMuted)
			}
		}
		b.opened = len(b.lines) - b.focus
		b.opens(first, t.key())
	}
}

// stageRows is Tasks in Auto without Advanced: the goal and its stages.
func (b *panelBody) stageRows(p *Panels) {
	b.title = "Tasks"
	if p.goal != "" {
		for _, row := range wrap(p.goal, b.width) {
			b.row(row, statusBold)
		}
		b.row("", statusNormal)
	}
	for _, st := range p.stages {
		mark, tone, text := b.glyph("○ ", "- "), statusMuted, statusMuted
		if st.done {
			mark, tone, text = b.glyph("✓ ", "+ "), statusOK, statusNormal
		} else if st.doing {
			mark, tone, text = b.glyph("● ", "* "), statusAccent, statusNormal
		}
		b.lines = append(b.lines, b.paint(mark, tone)+b.paint(b.field(st.name, b.width-2), text))
	}
}

func (b *panelBody) limitRows(p *Panels) {
	if len(p.limits) == 0 {
		b.row("no limits are known yet", statusMuted)
	}
	name := 7
	for _, l := range p.limits {
		name = max(name, min(b.width/3, uniseg.StringWidth(l.name)+1))
	}
	for _, l := range p.limits {
		tone := statusMuted
		if l.current {
			tone = statusBold
		}
		label := l.name
		if l.why != "" || len(l.rows) == 0 {
			why := l.why
			if why == "" {
				why = "limits unknown"
			}
			for _, row := range wrap(why, b.width-name) {
				b.lines = append(b.lines, b.paint(b.field(label, name), tone)+b.paint(b.field(row, b.width-name), statusMuted))
				label = ""
			}
		}
		for _, w := range l.rows {
			b.lines = append(b.lines, b.paint(b.field(label, name), tone)+b.window(w, b.width-name))
			label = ""
		}
	}
	b.row("", statusNormal)
	b.hostRows(p)
	b.title = "Limits and host"
}

// window is one limit window: its name, how much is used, as the status line
// says it, and when it resets.
func (b *panelBody) window(w panelWindow, width int) string {
	if w.left < 0 || w.left > 100 {
		return b.paint(b.field(w.name+" unknown", width), statusMuted)
	}
	const cells = 10
	full := ((100-w.left)*cells + 50) / 100
	tone, bar := statusNormal, statusNormal
	if w.left <= 25 {
		tone, bar = statusWarn, statusWarn
	}
	label := b.field(w.name, max(3, uniseg.StringWidth(w.name)+1))
	used := fmt.Sprintf(" %d%% used", 100-w.left)
	rest := ""
	if w.resets != "" {
		rest = "  resets " + w.resets
	}
	taken := uniseg.StringWidth(label) + cells
	if room := width - taken; room < 10 {
		return b.paint(b.field(label+strings.TrimSpace(used), width), tone)
	}
	return b.paint(label, statusMuted) + b.paint(strings.Repeat(b.glyph("█", "#"), full), bar) +
		b.paint(strings.Repeat(b.glyph("░", "-"), cells-full), statusMuted) +
		b.paint(b.field(used, 10), tone) + b.paint(b.field(rest, width-taken-10), statusMuted)
}

func (b *panelBody) taskRows(p *Panels, canOpen bool) {
	b.title = "Tasks and lanes"
	if len(p.tasks) == 0 {
		b.row("no tasks", statusMuted)
		return
	}
	b.foot = "j/k move"
	if canOpen && p.tasks[p.task].id != "" {
		b.foot += "  enter open"
	}
	for i, t := range p.tasks {
		if i == 0 || t.lane != p.tasks[i-1].lane {
			n := 1
			for i+n < len(p.tasks) && p.tasks[i+n].lane == t.lane {
				n++
			}
			// A state that the shared table does not have, such as review,
			// keeps its own word. So does waiting: a built task that waits for
			// its merge is not queued.
			state := t.lane
			if mark := vm.MarkOf(state); state != "waiting" && mark != vm.MarkUnknown || state == vm.MarkUnknown.Word {
				state = mark.Sign(b.ASCII) + " " + mark.Word
			}
			b.row(fmt.Sprintf("%s  %d", state, n), statusBold)
		}
		first, text := len(b.lines), t.name
		if t.worker != "" {
			w := min(b.width/3, uniseg.StringWidth(t.worker))
			text = b.field(text, b.width-3-w) + " " + b.field(t.worker, w)
		}
		b.item(i == p.task, "", text, statusNormal)
		for _, timing := range t.timing {
			timing = b.glyph(timing, strings.NewReplacer(" · ", " - ", "→", "->", "…", "...").Replace(timing))
			for _, row := range wrap(timing, b.width-2) {
				b.row("  "+row, statusMuted)
			}
		}
		if canOpen && t.id != "" {
			b.opens(first, t.key())
		}
	}
}

func (b *panelBody) hostRows(p *Panels) {
	b.title = "Host"
	for _, m := range []struct {
		name, unit string
		value      func(panelSample) int
	}{
		{"cpu", "%", func(h panelSample) int { return h.cpu }},
		{"mem", "%", func(h panelSample) int { return h.mem }},
		{"temp", b.glyph("°C", "C"), func(h panelSample) int { return h.temp }},
		{"disk", "%", func(h panelSample) int { return h.disk }},
	} {
		value := "unknown"
		var history []int
		for _, h := range p.host {
			n := m.value(h)
			if n < 0 {
				history = nil
				value = "unknown"
				continue
			}
			value = fmt.Sprint(n) + m.unit
			history = append(history, n)
		}
		space := min(40, b.width-8-uniseg.StringWidth(value))
		if space < 2 || len(history) < 2 {
			b.row(b.field(m.name, 6)+value, statusNormal)
			continue
		}
		history = history[max(0, len(history)-space):]
		lo, hi := history[0], history[0]
		for _, v := range history {
			lo = min(lo, v)
			hi = max(hi, v)
		}
		blocks := []rune(b.glyph("▁▂▃▄▅▆▇█", ".:-=+*#@"))
		var spark strings.Builder
		for _, v := range history {
			spark.WriteRune(blocks[((v-lo)*7+(hi-lo)/2)/max(1, hi-lo)])
		}
		b.lines = append(b.lines, b.paint(b.field(m.name, 6), statusMuted)+b.paint(spark.String(), statusAccent)+b.paint(b.field("  "+value, b.width-6-len(history)), statusNormal))
	}
	if p.notice != "" {
		b.row(p.notice, statusWarn)
	}
}

// Panel returns bottom-right anchored rows within the conversation area,
// excluding the pinned prompt, rule and status. Sync before painting. A
// resize only changes the window onto the selected item.
func (p *Panels) Panel(c PanelControls, v StatusView, cols, height int) []string {
	if !p.available(c) || cols <= 0 || height <= 0 {
		return nil
	}
	side := cols >= 100
	w := cols
	if side {
		w = min(62, cols*48/100)
	}
	p.places = nil
	b := panelBody{StatusView: v, width: w - 4}
	if side {
		b.width++
	}
	if b.width < 6 || height < 5 {
		title := map[panelAction]string{showLogs: "Logs", showTasks: "Tasks and lanes", showHost: "Host", showRuns: "Runs", showLimits: "Limits and host"}[p.active]
		return []string{v.paintStatus(v.field(title, w), statusBold, false)}
	}
	switch p.active {
	case showLogs:
		b.logRows(p.logs)
	case showRuns:
		b.runRows(p)
	case showLimits:
		b.limitRows(p)
	case showTasks:
		if p.auto && len(p.stages) > 0 {
			b.stageRows(p)
			break
		}
		b.taskRows(p, c.OpenTask != nil)
		if !c.Advanced {
			b.title = "Tasks"
		}
	case showHost:
		b.hostRows(p)
	}
	if !strings.Contains(b.foot, "esc close") {
		b.foot = strings.TrimSpace(b.foot + "  esc close")
	}
	if uniseg.StringWidth(b.foot) > b.width {
		b.foot = strings.Replace(b.foot, "j/k move  ", "j/k  ", 1)
	}
	extra := 3
	h := min(height, len(b.lines)+extra, max(7, height*68/100))
	if side {
		h = height
		extra++
	}
	room := h - extra
	start := min(max(0, len(b.lines)-room), max(0, b.focus-room+min(room, 4)))
	if p.active == showLimits {
		p.most = max(0, len(b.lines)-room)
		p.scroll = min(p.scroll, p.most)
		start = p.scroll
	}
	p.logs.hidden = max(0, b.opened-room)
	p.logs.scroll = min(p.logs.scroll, p.logs.hidden)
	if b.opened > room {
		start = b.focus + p.logs.scroll
	} else if b.opened > 0 {
		start = max(start, b.focus+b.opened-room)
	}
	rule := v.glyph("─", "-")
	vertical := b.paint(v.glyph("│", "|"), statusMuted)
	left, right := vertical+" ", " "+vertical
	lines := make([]string, 0, h)
	if side {
		right = " "
		lines = append(lines, left+b.paint(v.field(b.title, b.width), statusBold)+right, left+b.paint(statusSpaces(b.width), statusNormal)+right)
	} else {
		title := " " + strings.TrimSpace(v.field(b.title, w-8)) + " "
		lines = append(lines, b.paint(v.glyph("┌", "+")+rule, statusMuted)+b.paint(title, statusBold)+b.paint(strings.Repeat(rule, w-3-uniseg.StringWidth(title))+v.glyph("┐", "+"), statusMuted))
	}
	blank := b.paint(statusSpaces(b.width), statusNormal)
	for i := start; i < start+room; i++ {
		line := blank
		if i < len(b.lines) {
			line = b.lines[i]
		}
		lines = append(lines, left+line+right)
	}
	for _, place := range b.places {
		if at := place.Row - start; at >= 0 && at < room {
			place.Row = len(lines) - room + at
			p.places = append(p.places, place)
		}
	}
	if side {
		lines = append(lines, left+blank+right)
	}
	p.places = append(p.places, b.footPlaces(len(lines))...)
	lines = append(lines, left+b.paint(v.field(b.foot, b.width), statusAccent)+right)
	for i := range p.places {
		p.places[i].X0, p.places[i].X1 = p.places[i].X0+2, p.places[i].X1+2 // the frame
	}
	if !side {
		bottom := strings.Repeat(rule, w-2)
		if room < len(b.lines) && w >= 13 {
			bottom = strings.Repeat(rule, w-13) + " j/k more " + rule
		}
		lines = append(lines, b.paint(v.glyph("└", "+")+bottom+v.glyph("┘", "+"), statusMuted))
	}
	return lines
}
