// Package console renders terminal views from board snapshots.
package console

import (
	"strings"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/rivo/uniseg"
)

// ThreadView describes the transcript area alone. Exclude the rule, prompt
// and status line from Rows. Expanded maps tool block IDs to open details.
// Keep it and ThreadScroll per client and session. ASCII changes chrome only.
// Plain suppresses the renderer's fixed 256-colour SGR sequences.
type ThreadView struct {
	Cols, Rows          int
	ASCII, Light, Plain bool
	// Asking hides the key hint while another question has the keyboard.
	Asking   bool
	Expanded map[uint64]bool
}

// ThreadScroll is the top visible source position. Its zero value follows
// the tail. Assign ThreadScroll{} to jump to the latest observation.
type ThreadScroll struct {
	turn    string
	block   uint64 // zero for the prompt
	outcome bool
	offset  int // byte offset in cleaned text, -1 for a preceding blank
}

// ThreadLayout is an immutable snapshot. Reuse it for scrolling and repaint
// until the view or projected thread changes.
type ThreadLayout struct {
	view   ThreadView
	rows   []threadRow
	notice string
}

type threadRow struct {
	ThreadScroll
	text       string
	tone       threadTone
	suffix     string
	suffixTone threadTone
}

// Layout takes a projected thread after the caller's known-secret policy.
// Unavailable snapshots never supply conversation content.
func (v ThreadView) Layout(t vm.Thread) ThreadLayout {
	l := ThreadLayout{view: v}
	l.view.Expanded = nil
	if v.Cols <= 0 || v.Rows <= 0 {
		return l
	}
	if t.Resync {
		l.notice = "Transcript gap " + v.glyph("·", "-") + " resync required"
	}
	if t.Truncated {
		if l.notice != "" {
			l.notice += " / "
		}
		l.notice += "Transcript truncated"
	}
	if !t.Available || len(t.Turns) == 0 {
		if l.notice == "" {
			l.notice = "Transcript unavailable"
		}
		return l
	}
	for _, turn := range t.Turns {
		key := ThreadScroll{turn: turn.ID}
		l.space(key)
		l.message(key, turn.Prompt, true, false)
		tool := false
		for _, b := range turn.Blocks {
			key = ThreadScroll{turn: turn.ID, block: b.ID}
			switch b.Kind {
			case chattransport.EventText:
				l.space(key)
				l.message(key, b.Text, false, b.State == vm.ThreadStreaming)
				if b.State != vm.ThreadStreaming && b.State != vm.ThreadComplete && turn.Cut == "" {
					l.state(key, b.State)
				}
				tool = false
			case chattransport.EventToolUse, vm.BlockToolGroup:
				if !tool {
					l.space(key)
				}
				l.tool(key, b, v.Expanded[b.ID])
				tool = true
			}
		}
		if turn.Cut != "" {
			key = ThreadScroll{turn: turn.ID, outcome: true}
			l.rows = append(l.rows, threadRow{ThreadScroll: key, text: "  " + turn.Cut, tone: threadWarn},
				threadRow{ThreadScroll: key, text: "  " + vm.CutOffAdvice, tone: threadDim})
		} else if turn.State != vm.ThreadComplete || len(turn.Blocks) == 0 {
			l.state(ThreadScroll{turn: turn.ID}, turn.State)
		}
		if turn.After != "" {
			key = ThreadScroll{turn: turn.ID, outcome: true}
			l.space(key)
			line := strings.ReplaceAll(v.glyph("──", "--")+" "+turn.After, "·", v.glyph("·", "-"))
			l.rows = append(l.rows, threadRow{ThreadScroll: key, text: v.fit("  "+line, v.width()), tone: threadDim})
		}
	}
	return l
}

func (l *ThreadLayout) space(key ThreadScroll) {
	if len(l.rows) > 0 {
		key.offset = -1
		l.rows = append(l.rows, threadRow{ThreadScroll: key})
	}
}

func (l *ThreadLayout) state(key ThreadScroll, state vm.ThreadState) {
	// Keep a turn outcome distinct from its prompt and any block outcome.
	key.outcome = true
	name, tone := threadState(state)
	if key.block == 0 {
		name = "Turn " + name
	} else {
		name = "Text " + name
	}
	l.rows = append(l.rows, threadRow{ThreadScroll: key, text: "  " + name, tone: tone})
}

func (l ThreadLayout) room() int {
	if l.notice != "" {
		return max(0, l.view.Rows-1)
	}
	return max(0, l.view.Rows)
}

func (l ThreadLayout) start(s ThreadScroll) int {
	tail := max(0, len(l.rows)-l.room())
	if s.turn == "" {
		return tail
	}
	// Find the line containing the anchored byte after reflow. If history
	// evicted the anchor, stay at the oldest available observation.
	best := 0
	for i, r := range l.rows {
		if s.turn != r.turn {
			continue
		}
		// Completion can remove the turn outcome. Keep its position at
		// the end of the same turn, even when more turns are queued.
		if s.outcome && s.block == 0 {
			best = i
			continue
		}
		if s.block != r.block {
			continue
		}
		if r.ThreadScroll == s {
			return min(i, tail)
		}
		if !r.outcome && (s.outcome || r.offset <= s.offset) {
			best = i
		}
	}
	return min(best, tail)
}

// Scroll moves by visual lines (positive toward newer observations).
// Reaching the end resumes following. A zero delta preserves the anchor.
func (l ThreadLayout) Scroll(s ThreadScroll, delta int) ThreadScroll {
	if delta == 0 || l.room() == 0 || len(l.rows) == 0 {
		return s
	}
	top := l.start(s)
	if top == 0 && delta < 0 {
		return s
	}
	if delta >= len(l.rows)-l.room()-top {
		return ThreadScroll{}
	}
	return l.rows[max(0, top+delta)].ThreadScroll
}

// Render returns Rows lines of Cols cells for positive sizes. A notice stays
// visible across scrollback. Reserve a separate line for more when possible.
func (l ThreadLayout) Render(s ThreadScroll) []string {
	v := l.view
	if v.Cols <= 0 || v.Rows <= 0 {
		return nil
	}
	out := make([]string, 0, v.Rows)
	if l.notice != "" {
		out = append(out, v.line(threadRow{text: l.notice, tone: threadWarn}))
	}
	start, n := l.start(s), l.room()
	more := start+n < len(l.rows) && n > 1
	if more {
		n--
	}
	for _, r := range l.rows[start:min(start+n, len(l.rows))] {
		out = append(out, v.line(r))
	}
	if more {
		out = append(out, v.line(threadRow{text: v.glyph("↓ more", "v more"), tone: threadDim}))
	}
	blank := v.line(threadRow{})
	for len(out) < v.Rows {
		out = append(out, blank)
	}
	return out
}

func (v ThreadView) width() int { return max(1, v.Cols-2) }

func (v ThreadView) glyph(s, ascii string) string {
	if v.ASCII {
		return ascii
	}
	return s
}

func (v ThreadView) fit(s string, w int) string {
	if uniseg.StringWidth(s) <= w {
		return s
	}
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		w -= g.Width()
		if w < 1 {
			i, _ := g.Positions()
			return s[:i] + v.glyph("…", "~")
		}
	}
	return s
}

// FactsPart is one part of the line about the provider and the place it works
// in. When the line is too short, whole parts leave, the highest Drop first.
type FactsPart struct {
	Text string
	Drop int
}

// FactsLine puts the parts in one line of at most Cols cells. Only the last part
// that is left is ever cut.
func (v ThreadView) FactsLine(parts []FactsPart) string {
	var kept []FactsPart
	for _, p := range parts {
		if p.Text = strings.Join(strings.Fields(threadClean(displayText(p.Text))), " "); p.Text != "" {
			kept = append(kept, p)
		}
	}
	for {
		texts := make([]string, len(kept))
		drop := 0
		for i, p := range kept {
			texts[i] = p.Text
			if p.Drop > kept[drop].Drop {
				drop = i
			}
		}
		line := strings.Join(texts, v.glyph(" · ", " - "))
		if len(kept) < 2 || uniseg.StringWidth(line) <= v.Cols {
			return v.fit(line, max(0, v.Cols))
		}
		kept = append(kept[:drop], kept[drop+1:]...)
	}
}
