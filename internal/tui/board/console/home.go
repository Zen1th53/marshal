// Package console draws the terminal conversation from a Board snapshot.
package console

import (
	"fmt"
	"strings"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/rivo/uniseg"
)

// View contains only local presentation state. Status may supply plain text
// for the cells after the focus label, including the mode. Nil uses a compact
// default. Draft is the current single-line input with the caret at its end.
type View struct {
	Cols, Rows                int
	Keys, ASCII, Light, Plain bool
	HideDots                  bool
	Draft                     string
	Status                    func(vm.Board, int) string
}

// Render returns exactly Rows lines of Cols cells for a positive viewport.
// The last three rows are the rule, prompt and status, in that order.
func (v View) Render(b vm.Board) []string {
	w, h := v.Cols, v.Rows
	if w <= 0 || h <= 0 {
		return nil
	}
	lines := make([]string, h)
	blank := v.paint(normal, spaces(w))
	for i := range lines {
		lines[i] = blank
	}
	lines[h-1] = v.status(b)
	if h < 2 {
		return lines
	}
	lines[h-2] = v.prompt()
	if h < 3 {
		return lines
	}
	lines[h-3] = v.paint(dim, strings.Repeat(v.symbol("─", "-"), w))
	body := lines[:h-3]
	if len(body) == 0 {
		return lines
	}

	width := max(1, w-2)
	auto := b.Top.WorkMode == "auto" && !b.Top.ChooseWorkMode
	manual := b.Top.WorkMode == "manual" && !b.Top.ChooseWorkMode
	cardRoom := len(body)
	if (auto || b.NowLine.ChatStartup != "" || b.NowLine.ChatPrompt != "") && cardRoom >= 6 {
		cardRoom -= 3
	}
	card, primary := v.attention(b, width, cardRoom)
	if auto {
		header := v.header(b, width)
		n := copy(body[:len(body)-len(card)], header)
		body = body[n:]
		if n > 0 && len(body) > len(card)+1 {
			body = body[1:]
		}
	}
	var chat []string
	add := func(text string, style ink) {
		if text != "" {
			chat = append(chat, v.line(text, style))
		}
	}
	addWrapped := func(text string, style ink) {
		if strings.TrimSpace(text) == "" {
			return
		}
		for _, line := range wrap(text, width) {
			add(line, style)
		}
	}
	if auto {
		for i := min(3, len(b.Activity)) - 1; i >= 0; i-- {
			e := b.Activity[i]
			if e.Text != "" {
				add("  "+v.symbol("· ", "- ")+e.Text, dim)
			}
		}
	}
	if s := b.MarshalSays.Text; s != "" {
		for _, line := range wrap(s, max(1, width-2)) {
			add("  "+line, normal)
		}
	}
	if b.LastRun || b.NowLine.ManualDelivered {
		add(b.NowLine.Work, normal)
	} else if manual && (len(chat) == 0 || b.MarshalSays.Answered) {
		add(manualWork(b), dim)
	}
	if s := strings.TrimSpace(b.NowLine.VerificationNext); s != "" && s != primary {
		add(s, warn)
	}
	add(b.Chat.Error, warn)
	add(b.CommandFailure, warn)
	if s := strings.TrimSpace(b.NowLine.ChatStartup); s != "" && s != primary {
		addWrapped(s, warn)
	}
	if s := strings.TrimSpace(b.NowLine.ChatPrompt); s != "" && s != primary && s != strings.TrimSpace(b.NowLine.ChatStartup) && redactApproval(s) != redactApproval(primary) {
		addWrapped(s, warn)
	}
	if b.NowLine.ChatQueued {
		add("Message queued", dim)
	}
	if len(chat) == 0 && len(card) == 0 && len(body) > 0 && !b.LastRun && (b.Screen == vm.ScreenReady || b.Top.State == "READY") {
		v.idleBackdrop(body)
		if b.NowLine.FromYouOK {
			body[min(1, len(body)-1)] = v.line("Nothing waits on you.", bold)
		}
		return lines
	}
	room := len(body) - len(card)
	if len(chat) > room {
		chat = chat[len(chat)-room:]
	}
	n := copy(body, chat)
	if n > 0 && n < room {
		n++
	}
	copy(body[n:], card)
	return lines
}

func (v View) idleBackdrop(body []string) {
	if v.HideDots || v.ASCII || v.Plain {
		return
	}
	// Taper toward the top, reserving the first two rows for idle text.
	for y := max(2, (len(body)+1)/2); y < len(body); y += 2 {
		n := min(v.Cols/8, 1+(y-len(body)/2)/2)
		if n > 0 {
			body[y] = v.paint(backdrop, spaces(v.Cols-4*n)+strings.Repeat("  · ", n))
		}
	}
}

func (v View) header(b vm.Board, width int) []string {
	var rows []string
	if b.Top.Run != "" {
		rows = append(rows, v.line("Goal  "+b.Top.Run, bold))
	} else if b.Plan.Title != "" {
		rows = append(rows, v.line("Goal  "+b.Plan.Title, bold))
	}
	if stages := v.stages(b.Plan.Stages, b.Top.Finalization, width); stages != "" {
		rows = append(rows, stages)
	}
	if !b.LastRun && b.Top.State != "READY" {
		now := b.NowLine.Work
		if b.Top.Run == "" {
			now = b.NowLine.Marshal
		}
		if now == "" || b.Top.Finalization != "" {
			now = b.Top.State
		}
		if b.Paused != nil || b.Screen == vm.ScreenPaused || strings.HasSuffix(b.Top.State, "PAUSED") {
			now = "Paused"
		}
		if now != "" {
			rows = append(rows, v.line(now, dim))
		}
	}
	return rows
}

// The board splits planning into several steps. Only mark a group done
// when all its reported steps are done. Merge alone cannot prove delivery.
func (v View) stages(stages []vm.Stage, phase vm.Finalization, width int) string {
	groups := []string{"plan", "architecture", "build", "review", "deliver"}
	states := make(map[string]string)
	note := ""
	for _, s := range stages {
		if s.State == "cancelled" {
			return v.line(s.Name, warn)
		}
		name := s.Name
		switch name {
		case "tasks":
			// Task drafting follows architecture. It cannot undo earlier planning.
			if s.State != "current" {
				continue
			}
			name = "plan"
		case "goal", "reqs", "design":
			name = "plan"
		case "arch":
			name = "architecture"
		case "merge":
			if s.State == "done" || s.State == "current" && phase != vm.Delivering && phase != vm.DeliveryReady {
				groups[4] = "merge"
			} else {
				name = "deliver"
			}
		case "build":
			if s.State == "current" && s.Note != "" {
				note = " " + clean(s.Note)
			}
		}
		if states[name] == "" || states[name] == "done" || s.State == "current" {
			states[name] = s.State
		}
	}
	var parts []string
	var styles []ink
	current := ""
	for _, name := range groups {
		state := states[name]
		if state == "" {
			continue
		}
		label := name
		if width < 58 && name == "architecture" {
			label = "arch"
		}
		if width >= 58 && name == "build" {
			label += note
		}
		mark := v.symbol("○ ", "o ")
		style := dim
		switch state {
		case "done":
			mark = v.symbol("✓ ", "+ ")
		case "current":
			mark = v.symbol("● ", "> ")
			current = mark + label
			style = accent
		case "skipped":
			mark = "- "
		}
		parts = append(parts, mark+label)
		styles = append(styles, style)
	}
	if len(parts) == 0 {
		return ""
	}
	sep := "  "
	if width < 58 {
		sep = " "
	}
	row := strings.Join(parts, sep)
	size := uniseg.StringWidth(row)
	if size > width || v.Cols < 3 {
		if current != "" {
			return v.line(current, accent)
		}
		return v.line(row, dim)
	}
	var line strings.Builder
	line.WriteString(v.paint(normal, " "))
	for i, part := range parts {
		if i > 0 {
			line.WriteString(v.paint(normal, sep))
		}
		line.WriteString(v.paint(styles[i], part))
	}
	line.WriteString(v.paint(normal, spaces(v.Cols-size-1)))
	return line.String()
}

func (v View) attention(b vm.Board, width, room int) ([]string, string) {
	title, head, primary := "", "waits on you", ""
	deferred := false
	var detail []string
	count := max(b.Inbox.Count, b.Top.Inbox)
	from, hasFrom := selectedFromYou(b)
	switch {
	case b.Decision != nil:
		d := b.Decision
		primary = d.Title
		if d.Kind == "architecture" {
			if hasFrom {
				// The collector supplies preparation and retry guidance here.
				primary = from
			}
			for _, line := range d.Lines {
				if line.Label == "Review unavailable" && line.Text != "" && !strings.Contains(primary, line.Text) {
					detail = append(detail, line.Label+": "+line.Text)
				}
			}
		}
		title = redactApproval(primary)
		detail = append(detail, d.SelfApproval, d.ChangedNote, d.Summary)
		if d.AnswerPending {
			head = "Answer pending"
		} else {
			if d.Kind == "inbox" && optionalInboxDecision(b.Inbox.Lines, title) {
				head, deferred = "Optional", true
			}
			if count > 1 {
				head += fmt.Sprintf("  %d in inbox", count)
			}
		}
	case b.Paused != nil:
		p := b.Paused
		head, title, primary = "Paused", redactApproval(p.Title), p.Title
		detail = []string{p.Cause, p.Resets}
		for _, task := range p.Tasks {
			if task.Kept != "" {
				detail = append(detail, task.Title+"  "+task.Kept)
			}
		}
	case hasFrom && !isOptionalAsk(from):
		title, primary = redactApproval(from), from
		if count > 1 || (count == 1 && !inboxMatches(b.Inbox.Lines, from, title)) {
			head += fmt.Sprintf("  %d in inbox", count)
		}
	case b.Waiting != nil:
		head, title, primary = "Waiting", redactApproval(b.Waiting.Label), b.Waiting.Label
	case hasFrom || len(b.Inbox.Lines) > 0:
		raw := from
		if !hasFrom {
			raw = b.Inbox.Lines[0]
		}
		title, primary = redactApproval(raw), raw
		deferred = true
		head = "In inbox"
		if isOptionalAsk(title) {
			head = "Optional"
		}
		if count > 1 {
			if len(b.Inbox.Lines) > 0 && (b.Inbox.Lines[0] == raw || redactApproval(b.Inbox.Lines[0]) == title) {
				head += fmt.Sprintf("  1 of %d", count)
			} else {
				head += fmt.Sprintf("  %d in inbox", count)
			}
		}
	case count > 0:
		raw := strings.TrimSpace(b.NowLine.FromYou)
		if !isCalmFromYou(raw) {
			title, primary = redactApproval(raw), raw
		}
		deferred = true
		head = "In inbox"
		if isOptionalAsk(title) {
			head = "Optional"
		}
		if count > 1 {
			head += fmt.Sprintf("  %d in inbox", count)
		}
	default:
		return nil, ""
	}
	if width < 18 || room < 3 {
		style := warn
		if deferred {
			style = dim
		}
		return []string{v.line(strings.TrimSpace(head+"  "+title), style)}, primary
	}
	inner := width - 6
	bar, rule := v.symbol("│", "|"), v.symbol("─", "-")
	head = v.fit(head, inner-1)
	topInk := accent
	if deferred {
		topInk = dim
	}
	rows := []string{v.line("  "+v.symbol("┌", "+")+rule+" "+head+" "+strings.Repeat(rule, inner-1-uniseg.StringWidth(head))+v.symbol("┐", "+"), topInk)}
	for i, text := range append([]string{title}, detail...) {
		if text == "" || len(rows) >= room-1 {
			continue
		}
		if i > 0 { // Titles are already redacted for the compact layout.
			text = redactApproval(text)
		}
		for _, part := range wrap(text, inner) {
			if len(rows) >= room-1 {
				break
			}
			rows = append(rows, v.line("  "+bar+" "+pad(part, inner)+" "+bar, normal))
		}
	}
	return append(rows, v.line("  "+v.symbol("└", "+")+strings.Repeat(rule, inner+2)+v.symbol("┘", "+"), dim)), primary
}

func redactApproval(s string) string {
	s = redaction.RedactAll(redaction.StripDiagnosticControls(strings.ReplaceAll(s, "\r", " ")))
	return strings.Join(strings.Fields(s), " ")
}

func selectedFromYou(b vm.Board) (string, bool) {
	s := strings.TrimSpace(b.NowLine.FromYou)
	if isCalmFromYou(s) {
		return "", false
	}
	if !b.NowLine.FromYouOK {
		return s, true
	}
	// applyReadiness writes a readiness blocker into NowLine.FromYou while
	// leaving FromYouOK unchanged when nothing else was waiting.
	if len(b.Inbox.Lines) > 0 && b.Inbox.Lines[0] == s &&
		((len(b.Inbox.Refs) > 0 && b.Inbox.Refs[0] == "readiness") || b.Top.State == "YOUR TURN") {
		return s, true
	}
	return "", false
}

// The collector marks the inbox line optional but uses a different title
// for its active card. Match the whole object, allowing a task prefix
// on the inbox line.
func optionalInboxDecision(lines []string, title string) bool {
	object, ok := strings.CutPrefix(title, "Allow memory ")
	if !ok || !strings.HasSuffix(object, "?") {
		return false
	}
	want := "keep memory " + strings.TrimSuffix(object, "?")
	for _, line := range lines {
		if isOptionalAsk(line) {
			_, ask, _ := strings.Cut(redactApproval(line), ": ")
			if ask == want || strings.HasSuffix(ask, ": "+want) {
				return true
			}
		}
	}
	return false
}

func isOptionalAsk(s string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "optional:")
}

func isCalmFromYou(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	return lower == "" || lower == "nothing" || strings.HasPrefix(lower, "nothing ") || strings.HasPrefix(lower, "nothing·")
}

func inboxMatches(lines []string, raw, redacted string) bool {
	for _, line := range lines {
		if line == raw || redactApproval(line) == redacted {
			return true
		}
	}
	return false
}

func manualWork(b vm.Board) string {
	if b.Screen == vm.ScreenReady || b.Top.State == "READY" {
		return ""
	}
	if s := strings.TrimSpace(b.NowLine.Work); s != "" && s != "none yet" && s != "none running" {
		return s
	}
	if b.Top.Workers > 0 || b.Top.Reviewing > 0 {
		return b.Top.WorkCounts()
	}
	if s := strings.TrimSpace(b.NowLine.StallWaiting); s != "" {
		return s
	}
	return ""
}
