package console

import (
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

func threadDuration(ms int64) string {
	switch {
	case ms < 1000:
		return fmt.Sprintf("%d ms", ms)
	case ms < 60000:
		return fmt.Sprintf("%.1f s", float64(ms)/1000)
	default:
		return fmt.Sprintf("%dm %02ds", ms/60000, ms/1000%60)
	}
}

// Only open blocks describe work in this turn. Session plans can outlive it.
func (l *ThreadLayout) running(t vm.ThreadTurn) {
	row := &l.rows[len(l.rows)-1]
	sep := l.view.glyph(" · ", " - ")
	if start := t.StartedAt; start != nil && !start.IsZero() && !l.view.Now.Before(*start) {
		_, elapsed := vm.TurnText(vm.TurnTime{StartedAt: *start}, l.view.Now)
		row.text += sep + elapsed
	}
	step := ""
	for i := len(t.Blocks) - 1; i >= 0; i-- {
		b := t.Blocks[i]
		switch {
		case b.State == vm.ThreadRunning && b.Kind == chattransport.EventToolUse:
			row.text += sep + toolSummary(b)
			return
		case b.State == vm.ThreadRunning && b.Kind == vm.BlockToolGroup:
			row.text += sep + "Exploring"
			return
		case b.State == vm.ThreadStreaming && b.Kind == chattransport.EventText:
			step = "Writing reply"
		}
	}
	if step != "" {
		row.text += sep + step
	}
}

func (l *ThreadLayout) footer(t vm.ThreadTurn) {
	var parts []string
	start, end := t.StartedAt, t.FinishedAt
	if end != nil && !end.IsZero() {
		if start != nil && !start.IsZero() && !end.Before(*start) {
			parts = append(parts, "Took "+threadDuration(end.Sub(*start).Milliseconds()))
		}
		parts = append(parts, "finished "+end.Local().Format("15:04"))
	} else if !l.view.Interactive && t.State == vm.ThreadRunning && start != nil && !start.IsZero() && !l.view.Now.Before(*start) {
		parts = append(parts, "Elapsed "+threadDuration(l.view.Now.Sub(*start).Milliseconds()))
	}
	if n := t.OutputTokens; n != nil && *n >= 0 {
		parts = append(parts, fmt.Sprintf("%d out", *n))
	}
	if ms := t.FirstWordsMs; ms != nil && *ms >= 0 {
		parts = append(parts, "first words "+threadDuration(*ms))
	}
	if t.OutputTokens != nil && *t.OutputTokens >= 0 && t.ModelMs != nil && *t.ModelMs > 0 && !strings.EqualFold(t.Engine, "codex") {
		parts = append(parts, fmt.Sprintf("%.1f tok/s", float64(*t.OutputTokens)*1000/float64(*t.ModelMs)))
	}
	if who := strings.Trim(strings.TrimSpace(t.Engine)+" / "+strings.TrimSpace(t.Model), " /"); who != "" {
		parts = append(parts, threadClean(who))
	}
	if len(parts) > 0 {
		l.wrap(ThreadScroll{turn: t.ID, outcome: true, section: footerRow}, strings.Join(parts, l.view.glyph(" · ", " - ")), "  ", threadDim)
	}
}

func noteText(b vm.ThreadBlock) string {
	text := b.Detail
	if text == "" {
		switch b.Note {
		case vm.NoteModel:
			text = "Model changed"
		case vm.NoteWarning:
			text = "Warning"
		case vm.NoteRetry:
			text = "Retrying"
		case vm.NoteCompacted:
			text = "The conversation was shortened"
		}
	}
	if b.Count > 1 {
		text += fmt.Sprintf(" (x%d)", b.Count)
	}
	return threadClean(text)
}

func toolTime(b vm.ThreadBlock, now time.Time) string {
	if b.TookMs != nil && *b.TookMs >= 0 {
		return threadDuration(*b.TookMs)
	}
	if b.State == vm.ThreadRunning && b.At != nil && !b.At.IsZero() && !now.Before(*b.At) {
		return threadDuration(now.Sub(*b.At).Milliseconds())
	}
	return ""
}

func toolSummary(b vm.ThreadBlock) string {
	name := strings.ReplaceAll(threadClean(b.Text), "\n", " ")
	if b.Kind != vm.BlockToolGroup && b.Detail != "" && b.Detail != b.Text {
		name += " " + strings.ReplaceAll(threadClean(b.Detail), "\n", " ")
	}
	return name
}

// ConversationText uses the same masked sources as the display. Output and
// clocks are not part of a transcript copy, even when a call is open.
func (l ThreadLayout) ConversationText() (string, int) {
	var lines []string
	for _, t := range l.turns {
		if !t.FromMarshal {
			lines = append(lines, "You: "+t.Prompt)
		}
		for _, b := range t.Blocks {
			switch b.Kind {
			case chattransport.EventText:
				lines = append(lines, "Marshal: "+b.Text)
			case vm.BlockNote:
				lines = append(lines, noteText(b))
			case chattransport.EventToolUse, vm.BlockToolGroup:
				lines = append(lines, toolSummary(b)+" ("+vm.MarkOf(string(b.State)).Word+")")
			}
		}
		if t.Cut != "" {
			lines = append(lines, strings.TrimSpace(t.Cut+"\n\n"+t.CutAdvice()))
		}
		lines = append(lines, l.view.Merges[t.ID]...)
		if t.After != "" {
			lines = append(lines, t.After)
		}
	}
	return threadClean(strings.Join(lines, "\n\n")), len(l.turns)
}
