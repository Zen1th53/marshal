// Package console renders terminal views from board snapshots.
package console

import (
	"strings"
	"time"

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
	// Interactive adds the Console's navigation, marks and pinned prompt.
	Interactive bool
	Merges      map[string][]string // masked merge lines by preceding turn
	Now         time.Time
	Output      string
	OutputID    uint64
	help        []string
}

// ThreadScroll is the top visible source position. Its zero value follows
// the tail. Assign ThreadScroll{} to jump to the latest observation.
type ThreadScroll struct {
	section threadSection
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
	turns  []vm.ThreadTurn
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
	l.view.Output = ""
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
	l.turns = t.Turns
	for _, turn := range t.Turns {
		key := ThreadScroll{turn: turn.ID}
		l.space(key)
		if !turn.FromMarshal {
			l.message(key, turn.Prompt, true, false)
		}
		if at := turn.StartedAt; at != nil && !at.IsZero() && !turn.FromMarshal {
			r := &l.rows[len(l.rows)-1]
			stamp := "  " + at.Local().Format("15:04")
			if uniseg.StringWidth(r.text+r.suffix+stamp) <= v.width() {
				r.suffix += stamp
			} else {
				key.offset = len(threadClean(turn.Prompt)) + 1
				l.rows = append(l.rows, threadRow{ThreadScroll: key, text: stamp, tone: threadDim})
			}
		}
		tool := false
		for i, b := range turn.Blocks {
			key = ThreadScroll{turn: turn.ID, block: b.ID}
			switch b.Kind {
			case chattransport.EventText:
				if i > 0 || !turn.FromMarshal {
					l.space(key)
				}
				l.message(key, b.Text, false, b.State == vm.ThreadStreaming)
				if b.ReplyCut {
					l.wrap(key, vm.ReplyCutNotice, "  ", threadWarn)
				}
				if b.State != vm.ThreadStreaming && b.State != vm.ThreadComplete && turn.Cut == "" {
					l.state(key, b.State)
				}
				tool = false
			case vm.BlockNote:
				tone := threadDim
				if b.Note == vm.NoteWarning || b.Note == vm.NoteModel {
					tone = threadWarn
				}
				if b.Note == vm.NoteRetry {
					tone = threadAccent
				}
				l.wrap(key, noteText(b), "  ", tone)
				tool = false
			case chattransport.EventToolUse, vm.BlockToolGroup:
				if !tool {
					l.space(key)
				}
				l.tool(key, b, v.Expanded[b.ID], v.OutputID, v.Output)
				tool = true
			}
		}
		if turn.Cut != "" {
			key = ThreadScroll{turn: turn.ID, outcome: true}
			l.rows = append(l.rows, threadRow{ThreadScroll: key, text: "  " + turn.Cut, tone: threadWarn})
			if advice := turn.CutAdvice(); advice != "" {
				l.rows = append(l.rows, threadRow{ThreadScroll: ThreadScroll{turn: turn.ID, outcome: true, section: adviceRow}, text: "  " + advice, tone: threadDim})
			}
		} else if turn.State != vm.ThreadComplete || len(turn.Blocks) == 0 {
			l.state(ThreadScroll{turn: turn.ID}, turn.State)
			if v.Interactive && turn.State == vm.ThreadRunning {
				l.running(turn)
			}
		}
		l.footer(turn)
		for i, line := range v.Merges[turn.ID] {
			key = ThreadScroll{turn: turn.ID, outcome: true, section: mergeRow, offset: i}
			l.rows = append(l.rows, threadRow{ThreadScroll: key, text: "  " + threadClean(line), tone: threadOK})
		}
		if turn.After != "" {
			key = ThreadScroll{turn: turn.ID, outcome: true, section: afterRow}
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
	subject := "Text "
	if key.block == 0 {
		subject = "Turn "
	}
	if l.view.Interactive {
		mark := vm.MarkOf(string(state))
		name = mark.Sign(l.view.ASCII) + " " + subject + mark.Word
		if state == vm.ThreadRefused {
			name += " (refused)"
		}
	} else {
		name = subject + name
	}
	l.rows = append(l.rows, threadRow{ThreadScroll: key, text: "  " + name, tone: tone})
}

func (l ThreadLayout) room() int {
	n := l.view.Rows - l.helpRows()
	if l.noticed() {
		n--
	}
	return max(0, n)
}

// noticed reports whether the notice has a row: the only row is the
// conversation's.
func (l ThreadLayout) noticed() bool {
	return l.notice != "" && (len(l.rows) == 0 || l.view.Rows-l.helpRows() > 1)
}

func (l ThreadLayout) pin(i int) bool {
	if !l.view.Interactive || l.room() < 3 || i >= len(l.rows) {
		return false
	}
	r := l.rows[i]
	return (r.block != 0 || r.outcome || r.offset > 0) && !l.turns[l.current(r.ThreadScroll)].FromMarshal
}

func (l ThreadLayout) tail() int {
	i := max(0, len(l.rows)-l.room())
	if l.pin(i) {
		i++
	}
	return i
}

func (l ThreadLayout) start(s ThreadScroll) int {
	if s.turn == "" {
		return l.tail()
	}
	return min(l.position(s), l.tail())
}

func (l ThreadLayout) position(s ThreadScroll) int {
	// Find the line containing the anchored byte after reflow. If history
	// evicted the anchor, stay at the oldest available observation.
	best := 0
	for i, r := range l.rows {
		if s.turn != r.turn {
			continue
		}
		// Completion can remove the turn outcome. Keep its position at
		// the end of the same turn, even when more turns are queued.
		if s.outcome && s.section == bodyRow && r.section == bodyRow && !r.outcome && (s.block == 0 || s.block == r.block) {
			best = i
		}
		if s.section != r.section || s.block != r.block || s.outcome != r.outcome {
			continue
		}
		if s.offset == r.offset {
			return i
		}
		if r.offset < s.offset {
			best = i
		}
	}
	return best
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
	if delta >= l.tail()-top {
		return ThreadScroll{}
	}
	return l.rows[max(0, top+delta)].ThreadScroll
}

// AtTop reports whether s shows the first row.
func (l ThreadLayout) AtTop(s ThreadScroll) bool { return len(l.rows) == 0 || l.start(s) == 0 }

// Render returns Rows lines of Cols cells for positive sizes. A notice stays
// visible across scrollback. Reserve a separate line for more when possible.
func (l ThreadLayout) Render(s ThreadScroll) []string {
	v := l.view
	if v.Cols <= 0 || v.Rows <= 0 {
		return nil
	}
	out := make([]string, 0, v.Rows)
	if l.noticed() {
		out = append(out, v.line(threadRow{text: l.notice, tone: threadWarn}))
	}
	start, n := l.start(s), l.room()
	more := start+n < len(l.rows) && n > 1
	if l.pin(start) {
		prompt := l.turns[l.current(l.rows[start].ThreadScroll)].Prompt
		out = append(out, v.line(threadRow{text: v.glyph("› ", "> ") + strings.Join(strings.Fields(threadClean(prompt)), " "), tone: threadPrompt}))
		n--
		more = start+n < len(l.rows)
	}
	if more {
		n--
	}
	selected := -1
	if v.Interactive && s.turn != "" {
		selected = l.position(s)
	}
	for i, r := range l.rows[start:min(start+n, len(l.rows))] {
		if start+i == selected {
			if r.text == v.glyph("› ", "> ") {
				r.text = v.glyph("» ", "* ")
			} else if strings.HasPrefix(r.text, " ") {
				r.text = v.glyph("›", ">") + r.text[1:]
			}
			r.tone = threadAccent
		}
		out = append(out, v.line(r))
	}
	if more {
		out = append(out, v.line(threadRow{text: v.glyph("↓ more", "v more"), tone: threadDim}))
	}
	blank := v.line(threadRow{})
	for len(out) < v.Rows-l.helpRows() {
		out = append(out, blank)
	}
	for _, line := range v.help[:l.helpRows()] {
		out = append(out, v.line(threadRow{text: threadClean(line), tone: threadAccent}))
	}
	return out
}

func (l ThreadLayout) helpRows() int {
	return min(len(l.view.help), max(0, l.view.Rows-2))
}

func (v ThreadView) width() int { return max(1, v.Cols-2) }

func (v ThreadView) glyph(s, ascii string) string {
	if v.ASCII {
		return ascii
	}
	return s
}

// plainText is a sentence of Marshal's own in the signs the terminal can show.
func (v ThreadView) plainText(s string) string {
	if !v.ASCII {
		return s
	}
	return threadASCII.Replace(s)
}

var threadASCII = strings.NewReplacer("°", "", "·", "-", "…", "...", "—", "-", "–", "-")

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

// WithHelp changes the keyboard hints without reprojecting the journal.
func (l ThreadLayout) WithHelp(lines []string) ThreadLayout {
	if !l.Empty() {
		l.view.help = lines
	}
	return l
}

// PageSize keeps the pinned prompt and more indicator from hiding skipped lines.
func (l ThreadLayout) PageSize() int { return max(1, l.room()-2) }

func (l ThreadLayout) Empty() bool { return len(l.turns) == 0 }
