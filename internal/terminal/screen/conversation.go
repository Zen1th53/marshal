package screen

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/terminal/screen/canvas"
	paired "github.com/Zen1th53/marshal/internal/terminal/screen/columns"
	"github.com/Zen1th53/marshal/internal/terminal/screen/motion"
	"github.com/Zen1th53/marshal/internal/terminal/screen/pace"
	"github.com/Zen1th53/marshal/internal/terminal/screen/prose"
)

// line is one row of the conversation.
type line []piece

type piece struct {
	text  string
	style canvas.Style
	click string
}

func (l line) paint(c *canvas.Canvas, x, y int) {
	for _, p := range l {
		x = c.Put(x, y, p.text, p.style, p.click)
	}
}

func plain(text string, style canvas.Style) line { return line{{text: text, style: style}} }

// conversation is every row of the conversation, the moving line and the chips.
func (s *Screen) conversation(v View) []line {
	width := min(v.Cols-4, textMost)
	var lines []line
	seen := make(map[int]known, len(v.Entries))
	s.starts = make(map[int]int, len(v.Entries))
	s.hides = false
	split := paired.Width(v.Cols, textMost)
	start := You
	if v.Together {
		// A message added mid-turn can follow the lead's head.
		start = Named
	}
	last := len(v.Entries) - 1
	for last > 0 && v.Entries[last].Kind != start {
		last--
	}
	under := waitingLines(v, width)
	clear(s.pairs)
	s.pairs = s.pairs[:0]
	var bar canvas.Style
	base := 0
	inColumns := false
	room := func() int {
		if inColumns {
			return split
		}
		if bar == canvas.Plain {
			return width
		}
		return width - 2
	}
	appendRows := func(rows []line) {
		if bar == canvas.Plain {
			lines = append(lines, rows...)
			return
		}
		for _, row := range rows {
			lines = append(lines, append(line{{text: "▌ ", style: bar}}, row...))
		}
	}
	if len(v.Beside) == 0 {
		under = append(liveLines(v.Moving, v.ToDo, width), under...)
	}
	// The rest is for the frame, the buttons and some rows of the conversation.
	fold := min(max(s.height-13-len(under), askedLeast), askedMost)
	put := func(e Entry, m Moving, now, arrives bool) {
		switch e.Kind {
		case You:
			if !inColumns && (!v.Together || !now) {
				bar = canvas.Plain
			}
		case Named:
			bar = canvas.Accent
			if e.Second {
				bar = canvas.Second
			}
		case Question:
			e.fold = fold
		}
		width := room()
		k, ok := s.known[e.Key]
		if !ok || k.rev != e.Rev || k.width != width || k.fold != e.fold {
			k = s.know(e, width, m.Beat)
		}
		if !arrives || e.Kind != Reply {
			k.pace = nil
		} else if k.pace == nil {
			switch {
			case s.whole:
				k.pace = pace.From(k.letters)
			case ok:
				k.pace = pace.From(s.known[e.Key].letters) // it was shown so far
			default:
				k.pace = pace.From(0)
			}
		}
		seen[e.Key] = k
		s.starts[e.Key] = base + len(lines)
		if now { // a step that an earlier reply never ended stands still
			k.lines = k.moved(e, m)
		}
		if k.pace != nil {
			if hidden := k.letters - k.pace.Shown(v.Now, k.letters); hidden > 0 {
				k.lines, s.hides = without(k.lines, k.head, hidden), true
			}
		}
		if e.Kind == Named {
			lines = append(lines, nil)
			k.lines = k.lines[1:]
		}
		appendRows(k.lines)
	}
	var open []Entry
	var history, left []line
	finishPair := func() {
		height := max(len(left), len(lines))
		s.pairs = append(s.pairs, pairRows{start: base, end: base + height, right: split + 5, leftRows: left, rightRows: lines})
		lines = append(history, make([]line, height)...)
		left = nil
		base, bar, inColumns = 0, canvas.Plain, false
	}
	for i, e := range v.Entries {
		if len(v.Beside) > 0 && i >= last && e.Kind == Question && e.Answer == "" {
			open = append(open, e) // under both replies, where it is seen
			continue
		}
		if split > 0 && !inColumns && (e.Column == 1 || v.Together && i == last && e.Kind == Named) {
			history, base, lines = lines, len(lines), nil
			inColumns = true
		}
		if inColumns && e.Column == 2 && left == nil {
			left, lines = lines, nil
		}
		put(e, v.Moving, i >= last, v.Arrives && i == len(v.Entries)-1)
		if inColumns && e.Column == 2 && (i+1 == len(v.Entries) || v.Entries[i+1].Column != 2) {
			finishPair()
		}
	}
	if len(v.Beside) > 0 {
		appendRows(liveLines(v.Moving, v.ToDo, room()))
	}
	if inColumns {
		left, lines = lines, nil
	}
	for i, e := range v.Beside {
		put(e, v.Second, true, v.SecondArrives && i == len(v.Beside)-1)
	}
	appendRows(liveLines(v.Second, v.SecondToDo, room()))
	if inColumns {
		finishPair()
	}
	base, bar = 0, canvas.Plain
	for _, e := range open {
		put(e, v.Moving, true, false)
	}
	s.known, s.whole = seen, false
	if len(v.Entries) == 0 {
		lines = append(lines, nil)
		for i, text := range v.Greeting {
			style := canvas.Dim
			if i == 0 {
				style = canvas.Strong
			}
			for _, row := range canvas.Wrap(text, width) {
				lines = append(lines, plain(row, style))
			}
		}
	}
	lines = append(lines, under...)
	for _, card := range v.Cards {
		lines = append(lines, entryLines(card, width)...)
	}
	if v.Card != nil {
		card := *v.Card
		card.fold = fold
		lines = append(lines, entryLines(card, width)...)
	}
	if len(v.Chips) > 0 {
		lines = append(append(lines, nil), buttonLines(v.Chips, nil, width)...)
	}
	return append(lines, nil) // a free line over the message box
}

func liveLines(m Moving, todo []Entry, width int) []line {
	var rows []line
	for _, e := range todo {
		rows = append(rows, known{lines: entryLines(e, width), mark: 0, ended: -1}.moved(e, m)...)
	}
	if m.Word != "" {
		rows = append(append(rows, nil), movingLines(m, width)...)
	}
	return rows
}

// The conversation reserves the height of the taller reply. Paint each
// column directly so that wide glyphs and links keep their own cells.
type pairRows struct {
	start, end, right   int
	leftRows, rightRows []line
}

func (p pairRows) paint(c *canvas.Canvas, y, at, first, height int, following bool) {
	from := max(0, first-p.start)
	paint := func(x int, rows []line) {
		i := paired.Row(at-p.start, from, height, len(rows), following)
		if i < len(rows) {
			rows[i].paint(c, x, y)
		}
	}
	paint(1, p.leftRows)
	paint(p.right, p.rightRows)
}

// Waiting messages take less room while a question is open.
func waitingLines(v View, width int) []line {
	var lines []line
	open := func(e Entry) bool { return e.Kind == Question && e.Answer == "" }
	asked := v.Card != nil && open(*v.Card) || slices.ContainsFunc(v.Entries, open) || slices.ContainsFunc(v.Beside, open)
	for i, e := range v.Waiting {
		if asked {
			e.fold = 1
		}
		rows := entryLines(e, width)
		if asked && i > 0 {
			rows = rows[1:] // no free line between them
		}
		lines = append(lines, rows...)
	}
	return lines
}

// know breaks an entry into rows. The end of a step counts only when it was seen running.
func (s *Screen) know(e Entry, width, beat int) known {
	before, ok := s.known[e.Key]
	k := known{rev: e.Rev, width: width, fold: e.fold, lines: entryLines(e, width), state: e.State, ended: -1, pace: before.pace}
	if e.Kind == Reply {
		if k.head = 1; e.At != "" {
			k.head = 2
		}
		for _, l := range k.lines[k.head:] {
			k.letters += l.letters()
		}
	}
	if e.Kind != Step {
		return k
	}
	if ok {
		k.ended = before.ended
		if before.state == Started && (e.State == Done || e.State == Failed) {
			k.ended = beat
		}
	}
	for k.mark < len(k.lines)-1 && !k.lines[k.mark].ofStep() {
		k.mark++ // the name and the time stand above the first one
	}
	return k
}

// letters are the signs of a row that can be seen.
func (l line) letters() int {
	n := 0
	for _, p := range l {
		n += lettersOf(p.text)
	}
	return n
}

func lettersOf(text string) int {
	n := 0
	for _, r := range text {
		if !unicode.IsSpace(r) {
			n++
		}
	}
	return n
}

// without are the rows of a reply without its last letters. The rows were made of all that
// has come, so nothing changes its look or its place when more of them is shown.
func without(lines []line, head, letters int) []line {
	for len(lines) > head {
		end := len(lines) - 1
		l := lines[end]
		n := l.letters()
		if letters == 0 && n > 0 {
			break
		}
		lines = lines[:end:end]
		if letters >= n {
			letters -= n
			continue
		}
		return append(lines, l.first(n-letters))
	}
	return lines
}

// first is a row up to that many letters.
func (l line) first(letters int) line {
	var part line
	for _, p := range l {
		if n := lettersOf(p.text); n <= letters {
			part, letters = append(part, p), letters-n
			continue
		}
		var b strings.Builder
		for _, char := range canvas.Chars(p.text) {
			if letters <= 0 {
				break
			}
			b.WriteString(char)
			letters -= lettersOf(char)
		}
		p.text = b.String()
		return append(part, p)
	}
	return part
}

// ofStep reports whether a row is the one with the sign and the title of a step.
func (l line) ofStep() bool { return len(l) == 2 && canvas.Width(l[0].text) == 2 }

// moved are the rows of an entry at this beat: the sign of a running step breathes, and
// one that has just ended stands out for a moment. Only looks change. Where nothing is at
// work, or nothing is to move, the rows are as they were made.
func (k known) moved(e Entry, m Moving) []line {
	if e.Kind != Step || !m.Reply || m.Still || k.mark >= len(k.lines) || !k.lines[k.mark].ofStep() {
		return k.lines
	}
	row := slices.Clone(k.lines[k.mark])
	switch {
	case e.State == Started:
		row[0].style = map[motion.Level]canvas.Style{motion.Usual: canvas.Accent, motion.Bright: canvas.Press, motion.Quiet: canvas.Dim}[motion.Breath(m.Beat)]
	case k.ended >= 0 && motion.JustEnded(k.ended, m.Beat):
		row[1].style = canvas.Strong
	default:
		return k.lines
	}
	lines := slices.Clone(k.lines)
	lines[k.mark] = row
	return lines
}

func entryLines(e Entry, width int) []line {
	var lines []line
	wrapped := func(first, rest, text string, mark, style canvas.Style) {
		for i, row := range canvas.Wrap(text, width-canvas.Width(first)) {
			lead := first
			if i > 0 {
				lead = rest
			}
			lines = append(lines, line{{text: lead, style: mark}, {text: row, style: style}})
		}
	}
	if e.Kind == Named {
		at := ""
		if e.At != "" {
			at = "  " + e.At
		}
		if canvas.Width(e.Text+at) > width {
			at = ""
		}
		lines = append(lines, nil)
		for _, row := range canvas.Wrap(e.Text, width) {
			lines = append(lines, line{{text: row, style: canvas.Strong}, {text: at, style: canvas.Dim}})
		}
		return lines
	}
	if e.At != "" && e.Kind != You {
		lines = append(lines, nil, line{{text: "Marshal", style: canvas.Strong}, {text: "  " + e.At, style: canvas.Dim}})
	} else if e.Kind != You && e.Kind != Step && e.Kind != Thought {
		lines = append(lines, nil)
	}
	switch e.Kind {
	case You:
		lines = append(lines, nil, line{{text: "▌ ", style: canvas.Accent}, {text: "You", style: canvas.Strong}, {text: "  " + e.At, style: canvas.Dim}})
		if e.Note != "" {
			wrapped("▌ ", "▌ ", e.Note, canvas.Accent, canvas.Dim)
		}
		if e.Text != "" {
			wrapped("▌ ", "▌ ", e.Text, canvas.Accent, canvas.Plain)
		}
		for _, name := range e.Files {
			lines = append(lines, line{{text: "▌ ", style: canvas.Accent}, {text: canvas.Cut("+ "+name, width-2), style: canvas.Dim}})
		}
	case Reply:
		lines = append(lines, replyLines(e.Text, width)...)
	case Step:
		mark, style := "• ", canvas.Accent
		if e.State == Done {
			mark, style = "✓ ", canvas.Good
		} else if e.State == Failed {
			mark, style = "✗ ", canvas.Bad
		} else if e.State == Refused {
			mark, style = "– ", canvas.Dim
		} else if e.State == Ahead {
			mark, style = "◦ ", canvas.Dim
		}
		note := ""
		if e.Note != "" {
			note = "  " + canvas.Cut(e.Note, width/3)
		}
		lines = append(lines, line{{text: mark, style: style}, {text: canvas.Cut(e.Text, width-2-canvas.Width(note)) + note, style: canvas.Dim}})
		lines = append(append(lines, outputLines(e, width)...), stepChange(e, width)...)
	case Thought:
		if !e.Whole {
			lines = append(lines, line{{text: "◦ Thought  ", style: canvas.Dim}, {"[ Show it ]", canvas.Press, e.All.ID}})
			break
		}
		lines = append(lines, line{{text: "◦ Thought  ", style: canvas.Dim}, {"[ Hide it ]", canvas.Press, e.All.ID}})
		for _, l := range replyLines(e.Text, max(width-4, 2)) {
			for i := range l {
				l[i].style, l[i].click = canvas.Dim, ""
			}
			lines = append(lines, append(line{{text: "    "}}, l...))
		}
	case Question:
		lines = append(lines, questionLines(e, width)...)
	case List:
		wrapped("", "", e.Text, canvas.Dim, canvas.Dim)
		if e.Whole {
			for _, s := range e.Steps {
				lines = append(lines, entryLines(s, width)...)
			}
		}
		if e.All.ID != "" {
			label := "[ Show the list ]"
			if e.Whole {
				label = "[ Hide the list ]"
			}
			lines = append(lines, line{{label, canvas.Press, e.All.ID}})
		}
	case Facts:
		wrapped("", "", e.Text, canvas.Dim, canvas.Dim)
		lines = append(lines, buttonLines(e.Choices, nil, width)...)
	case Waits:
		if e.fold > 0 {
			text := strings.Join(strings.Fields(e.Title+": "+e.Text), " ")
			files := ""
			if n := len(e.Files); n == 1 {
				files = "  + 1 file"
			} else if n > 1 {
				files = fmt.Sprintf("  + %d files", n)
			}
			lines = append(lines, line{{text: "◦ ", style: canvas.Accent}, {text: canvas.Cut(text, width-2-canvas.Width(files)) + files, style: canvas.Dim}})
			lines = append(lines, buttonLines(e.Choices, line{{text: "  "}}, width)...)
			break
		}
		wrapped("◦ ", "  ", e.Title, canvas.Accent, canvas.Dim)
		wrapped("  ", "  ", e.Text, canvas.Plain, canvas.Plain)
		for _, name := range e.Files {
			lines = append(lines, plain("  "+canvas.Cut("+ "+name, width-2), canvas.Dim))
		}
		lines = append(lines, buttonLines(e.Choices, line{{text: "  "}}, width)...)
	case Trouble:
		wrapped("! ", "  ", e.Text, canvas.Bad, canvas.Plain)
		lines = append(lines, buttonLines(e.Choices, line{{text: "  "}}, width)...)
	}
	return lines
}

// Rows of what a step printed: the last ones at once, more by a click.
const (
	printed     = 3
	printedMost = 400
)

// outputLines are what a step printed, quietly under its title.
func outputLines(e Entry, width int) []line {
	text := strings.TrimRight(canvas.Clean(e.Output), " \n")
	if text == "" || e.State == Refused { // what a refused step tells is only that it was refused
		return nil
	}
	rows := canvas.Wrap(text, max(width-4, 2))
	most := printed
	if e.Whole {
		most = printedMost
	}
	var lines []line
	if hidden := len(rows) - most; hidden > 0 {
		rows = rows[hidden:]
		if label := fmt.Sprintf("%d more lines", hidden); e.Whole || e.All.ID == "" {
			lines = append(lines, plain("    … "+label+" before", canvas.Dim))
		} else {
			lines = append(lines, line{{text: "    "}, {"[ Show " + label + " ]", canvas.Press, e.All.ID}})
		}
	}
	for _, row := range rows {
		lines = append(lines, plain("    "+row, canvas.Dim))
	}
	return lines
}

// stepChange is what a step changed, behind a click.
func stepChange(e Entry, width int) []line {
	text := strings.TrimRight(e.Change, " \n")
	if text == "" || e.State == Refused || e.All.ID == "" {
		return nil
	}
	if !e.Whole {
		added, removed := 0, 0
		for _, l := range strings.Split(text, "\n") {
			switch changeStyle(l) {
			case canvas.Good:
				added++
			case canvas.Bad:
				removed++
			}
		}
		return []line{{{text: "    "}, {fmt.Sprintf("[ Show the change, +%d −%d ]", added, removed), canvas.Press, e.All.ID}}}
	}
	lines := []line{{{text: "    "}, {"[ Hide the change ]", canvas.Press, e.All.ID}}}
	rows := changeLines(text, max(width-4, 2))
	for i, l := range rows {
		if i == printedMost {
			return append(lines, plain(fmt.Sprintf("    … %d more lines", len(rows)-i), canvas.Dim))
		}
		lines = append(lines, append(line{{text: "    "}}, l...))
	}
	return lines
}

// changeStyle is the look of a changed line: what goes is red, what comes is green.
func changeStyle(l string) canvas.Style {
	switch {
	case l == "-" || strings.HasPrefix(l, "- "):
		return canvas.Bad
	case l == "+" || strings.HasPrefix(l, "+ "):
		return canvas.Good
	case l == "" || strings.HasPrefix(l, " "):
		return canvas.Plain
	}
	return canvas.Strong // the path of a file, where there are several
}

// changeLines breaks changed lines into rows, each in one piece. The rows of a long line
// keep its colour and begin under its first word.
func changeLines(text string, width int) []line {
	var lines []line
	for _, l := range strings.Split(canvas.Clean(text), "\n") {
		for i, row := range canvas.WrapHanging(l, width, 2) {
			if i > 0 && width > 4 {
				row = "  " + row
			}
			lines = append(lines, plain(row, changeStyle(l)))
		}
	}
	return lines
}

// questionLines are a card with a frame and its buttons while the question is
// open, and a few quiet rows when it is not.
func questionLines(e Entry, width int) []line {
	inner := width - 4
	first, rest, _ := strings.Cut(strings.TrimSpace(e.Text), "\n")
	head := canvas.Wrap(first, inner)
	var body []line
	add := func(text string) {
		for _, row := range canvas.Wrap(text, inner) {
			body = append(body, plain(row, canvas.Plain))
		}
	}
	if e.More != "" && e.Answer == "" { // before what can be long, so that folding does not hide it
		add(e.More)
	}
	if rest = strings.TrimRight(rest, " \n"); rest != "" && e.Changes {
		body = append(body, changeLines(rest, inner)...)
	} else if rest != "" {
		add(rest)
	}
	// Only a plan is Markdown: in other cards "#" and "-" are part of what is asked.
	var plan []line
	if strings.TrimSpace(e.Plan) != "" {
		plan = append(append(plan, nil), replyLines(e.Plan, inner)...)
		body = append(body, plan...)
	}
	if e.More != "" && e.Answer != "" {
		add(e.More)
	}
	var lines []line
	if e.Answer != "" {
		const kept = 3
		all := head
		if plan == nil {
			for _, l := range body {
				all = append(all, l[0].text)
			}
		}
		if len(all) > kept+1 {
			all = append(all[:kept:kept], "…")
		}
		for i, row := range all {
			lead := "  "
			if i == 0 {
				lead = "? "
			}
			lines = append(lines, line{{text: lead, style: canvas.Accent}, {text: row, style: canvas.Dim}})
		}
		if plan != nil && e.All.ID != "" { // it can be read again, but is not in the way
			label := "[ Show the plan ]"
			if e.Whole {
				label = "[ Hide the plan ]"
				for _, l := range plan {
					lines = append(lines, append(line{{text: "  "}}, l...))
				}
			}
			lines = append(lines, line{{text: "  "}, {label, canvas.Press, e.All.ID}})
		}
		lead, style := "  ✓ ", canvas.Good
		if e.No {
			lead, style = "  → ", canvas.Dim
		}
		for _, row := range canvas.Wrap(e.Answer, inner) {
			lines = append(lines, line{{text: lead, style: style}, {text: row}})
			lead = "    "
		}
		return lines
	}
	// Every row gets both sides of the frame.
	framed := func(l line) {
		used := 0
		for _, p := range l {
			used += canvas.Width(p.text)
		}
		row := append(line{{text: "│ ", style: canvas.Accent}}, l...)
		lines = append(lines, append(row, piece{text: strings.Repeat(" ", max(inner-used, 0)) + " │", style: canvas.Accent}))
	}
	title := "┌ " + canvas.Cut(cmp.Or(e.Title, "Question"), width-5) + " "
	lines = append(lines, plain(title+strings.Repeat("─", max(width-canvas.Width(title)-1, 0))+"┐", canvas.Accent))
	folded := 0
	if n := len(head) + len(body); !e.Whole && e.All.ID != "" && n > e.fold+2 {
		folded = n - e.fold
		if len(head) > e.fold {
			head, body = head[:e.fold], nil
		} else {
			body = body[:e.fold-len(head)]
		}
	}
	for _, row := range head {
		framed(plain(row, canvas.Strong))
	}
	for _, row := range body {
		framed(row)
	}
	for _, text := range e.QuietLines {
		for _, row := range canvas.Wrap(text, inner) {
			framed(plain(row, canvas.Dim))
		}
	}
	if folded > 0 {
		framed(line{{fmt.Sprintf("[ Show %d more lines ]", folded), canvas.Press, e.All.ID}})
	}
	framed(nil)
	choices := e.Choices
	for _, name := range e.ChoiceLabels {
		for _, row := range canvas.Wrap(name, inner) {
			framed(plain(row, canvas.Strong))
		}
		for _, l := range buttonLines(choices[:1], nil, inner) {
			framed(l)
		}
		choices = choices[1:]
	}
	for _, l := range buttonLines(choices, nil, inner) {
		framed(l)
	}
	return append(lines, plain("└"+strings.Repeat("─", max(width-2, 0))+"┘", canvas.Accent))
}

// buttonLines puts buttons beside each other while they fit. One that is wider
// than a row takes several, and every one of them can be clicked.
func buttonLines(buttons []Button, lead line, width int) []line {
	var lines []line
	used := width + 1
	room := width
	for _, p := range lead {
		room -= canvas.Width(p.text)
	}
	for _, b := range buttons {
		label := strings.Join(strings.Fields(canvas.Clean(b.Label)), " ")
		if canvas.Width(label)+4 > room {
			rows := canvas.Wrap(label, room-4)
			for i, row := range rows {
				open, end := "  ", "  "
				if i == 0 {
					open = "[ "
				}
				if i == len(rows)-1 {
					end = " ]"
				}
				lines = append(lines, append(line{}, append(lead, piece{open + row + end, canvas.Press, b.ID})...))
			}
			used = width + 1
			continue
		}
		size := canvas.Width(label) + 4
		if used+2+size > room {
			lines = append(lines, append(line{}, lead...))
			used = 0
		} else {
			lines[len(lines)-1] = append(lines[len(lines)-1], piece{text: "  "})
			used += 2
		}
		lines[len(lines)-1] = append(lines[len(lines)-1], piece{"[ " + label + " ]", canvas.Press, b.ID})
		used += size
	}
	return lines
}

// wave is a small light that runs to and fro while something is at work.
func wave(beat int) line {
	const cells = 7
	at := beat % (2*cells - 2)
	if at >= cells {
		at = 2*cells - 2 - at
	}
	var l line
	for i := range cells {
		switch max(at-i, i-at) {
		case 0:
			l = append(l, piece{text: "●", style: canvas.Press})
		case 1:
			l = append(l, piece{text: "•", style: canvas.Accent})
		default:
			l = append(l, piece{text: "·", style: canvas.Dim})
		}
	}
	return l
}

// movingLines are the moving line and, behind or under it, its own Stop.
func movingLines(m Moving, width int) []line {
	if m.Stop.ID == "" {
		return []line{movingLine(m, width)}
	}
	stop := piece{"[ " + m.Stop.Label + " ]", canvas.Press, m.Stop.ID}
	room := canvas.Width(stop.text) + 2
	if width-room < 31 {
		return []line{movingLine(m, width), {{text: "  "}, stop}}
	}
	return []line{append(movingLine(m, width-room), piece{text: "  "}, stop)}
}

func movingLine(m Moving, width int) line {
	l := wave(m.Beat)
	if m.Still {
		l = line{{text: "●", style: canvas.Accent}}
	}
	head := " " + canvas.Cut(m.Word, width-len(l)-10) // room for the time
	used := len(l) + canvas.Width(head)
	if m.Still {
		l = append(l, piece{text: head, style: canvas.Accent})
	} else {
		l = append(l, litWord(head, m.Beat)...)
	}
	if m.For >= time.Second {
		took := fmt.Sprintf("  %d s", int(m.For.Seconds()))
		l = append(l, piece{text: took, style: canvas.Dim})
		used += len(took)
	}
	rows := strings.Split(strings.TrimSpace(m.Thought), "\n")
	if thought := rows[len(rows)-1]; thought != "" && width-used > 10 {
		l = append(l, piece{text: "  " + canvas.Cut(prose.Words(thought), width-used-2), style: canvas.Dim})
	}
	return l
}

// litWord is a word with a light that passes over it.
func litWord(word string, beat int) line {
	from, to := motion.Lit(beat, canvas.Width(word))
	parts := line{{style: canvas.Accent}, {style: canvas.Press}, {style: canvas.Accent}}
	at := 0
	for _, char := range canvas.Chars(word) {
		i := 0
		if at >= to {
			i = 2
		} else if at >= from {
			i = 1
		}
		parts[i].text += char
		at += canvas.Width(char)
	}
	return parts
}

var looks = map[prose.Look]canvas.Style{prose.Strong: canvas.Strong, prose.Code: canvas.Name,
	prose.File: canvas.Name, prose.Web: canvas.Link}

func replyLines(text string, width int) []line {
	var lines []line
	for _, l := range prose.Lines(canvas.Clean(text)) {
		if l.Table != nil {
			lines = append(lines, tableLines(l.Table, width)...)
			continue
		}
		if l.Code {
			for _, row := range canvas.Wrap(l.Spans[0].Text, width-2) {
				lines = append(lines, plain("  "+row, canvas.Name))
			}
			continue
		}
		pieces := piecesOf(l.Spans)
		// The rows of an item of a list begin under its first word.
		hang := l.Hang
		if hang > width/2 {
			hang = 0
		}
		room := width
		if l.Quote {
			room = max(width-2, 2)
		}
		for i, row := range wrapPieces(pieces, room, hang) {
			if i > 0 && hang > 0 {
				row = append(line{{text: strings.Repeat(" ", hang)}}, row...)
			}
			if l.Quote {
				row = append(line{{text: "│ ", style: canvas.Dim}}, row...)
			}
			lines = append(lines, row)
		}
	}
	return lines
}

func piecesOf(spans []prose.Span) line {
	var pieces line
	for _, s := range spans {
		p := piece{text: s.Text, style: looks[s.Look]}
		if s.Address != "" {
			p.click = Open + s.Address
		}
		pieces = append(pieces, p)
	}
	return pieces
}

// wrapPieces breaks a line into rows, those after the first one narrower by hang;
// every word keeps its look and its click.
func wrapPieces(pieces line, width, hang int) []line {
	var whole strings.Builder
	for _, p := range pieces {
		whole.WriteString(p.text)
	}
	text, at := whole.String(), 0
	var lines []line
	for _, row := range canvas.WrapHanging(text, width, hang) {
		for !strings.HasPrefix(text[at:], row) {
			at++ // a space the break has swallowed
		}
		from, to := at, at+len(row)
		var l line
		start := 0
		for _, p := range pieces {
			end := start + len(p.text)
			if a, b := max(from, start), min(to, end); a < b {
				l = append(l, piece{p.text[a-start : b-start], p.style, p.click})
			}
			start = end
		}
		lines, at = append(lines, l), to
	}
	return lines
}
