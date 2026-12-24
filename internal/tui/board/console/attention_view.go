package console

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/rivo/uniseg"
)

// Cards have no common creation timestamp. Measure only continuous
// observations in this dock, independent of selection and key arming.
// Weak keys let closed views go without retaining their controllers.
var observedCards = struct {
	sync.Mutex
	views map[weak.Pointer[Attention]]map[AttentionID]time.Time
}{views: make(map[weak.Pointer[Attention]]map[AttentionID]time.Time)}

func (a *Attention) waitLabel() string {
	observedCards.Lock()
	defer observedCards.Unlock()
	views := observedCards.views
	if len(a.items) == 0 && len(views) == 0 {
		return ""
	}
	for key := range views {
		if key.Value() == nil {
			delete(views, key)
		}
	}
	key := weak.Make(a)
	if len(a.items) == 0 {
		delete(views, key)
		return ""
	}
	now := time.Now()
	next := make(map[AttentionID]time.Time, len(a.items))
	for _, item := range a.items {
		id := item.ID()
		if id.Revision == "" && id.Binding == "" && id.Call == "" {
			continue
		}
		since := views[key][id]
		if since.IsZero() {
			since = now
		}
		next[id] = since
	}
	views[key] = next
	if since := next[a.current().ID()]; !since.IsZero() && now.Sub(since) >= time.Second {
		return "  waiting here " + now.Sub(since).Truncate(time.Second).String()
	}
	return ""
}

// Pager is the clickable part of the card heading.
func (a *Attention) Pager() string {
	if len(a.items) < 2 {
		return ""
	}
	return fmt.Sprintf("%d wait for you  %d of %d", len(a.items), a.index+1, len(a.items))
}

// Render returns the dock's natural height, bounded by v.Rows. Reserve
// these rows above the composer and give the remainder to ThreadView.
// The caller applies its known-secret policy before supplying snapshots.
func (a *Attention) Render(v ThreadView) []string {
	wait := a.waitLabel()
	a.shown = false
	a.painted = nil
	a.optionRow = -1
	a.ReasonRow = 0
	a.plannerRow = 0
	a.reworkRows = nil
	a.spots, a.diffSpots = nil, nil
	defer func() {
		if !a.shown {
			a.Blur()
		}
	}()
	if v.Cols <= 0 || v.Rows <= 0 {
		return nil
	}
	var out []string
	if w := a.warning; w.Suggestion != "" && (w.Reading != "" || w.Reason != "") {
		// One line of the conversation, not a card: there is nothing to press.
		l := ThreadLayout{view: ThreadView{Cols: v.Cols - 4}} // the indent and the mark
		l.wrap(ThreadScroll{}, v.plainText(attentionText(strings.TrimSpace(w.Reading+" "+w.Reason)+". "+w.Suggestion)), "", threadWarn)
		for i, r := range l.rows {
			if len(out) < v.Rows {
				mark := "  "
				if i == 0 {
					mark = v.glyph("· ", "- ")
				}
				out = append(out, v.line(threadRow{text: "  " + mark + r.text, tone: threadWarn}))
			}
		}
	}
	if len(a.items) == 0 {
		return out
	}
	width := v.Cols - 6
	room := v.Rows - len(out) - 2
	if width < 12 || room < 2 {
		if len(out) < v.Rows {
			out = append(out, v.line(threadRow{text: "waits on you", tone: threadAccent}))
		}
		return out
	}
	head := "waits on you"
	if it := a.current().Card; it.Kind == "adapter" {
		if len(it.Choices) == 0 {
			head, wait = "under way", ""
		}
		if len(a.items) > 1 {
			head += fmt.Sprintf("  %d of %d", a.index+1, len(a.items))
		}
	} else if len(a.items) > 1 {
		head = a.Pager()
	}
	if uniseg.StringWidth(head+wait) <= width-1 {
		head += wait
	}
	title := threadRow{text: head, tone: threadAccent}
	if a.diff {
		body, foot := a.body(v, width), a.footer(v, width, false)
		left := room - len(body) - 1 - len(foot)
		if a.Aside && left >= 0 || left >= attentionDiffLeast {
			// The whole card stays in sight, and the diff has a frame of its own.
			a.shown = a.current().Card.Title != ""
			if a.optionRow >= 0 {
				a.optionRow += len(out) + len(body) + 2
			}
			a.moveSpots(len(out)+len(body)+2, cardIndent)
			out = append(out, v.frame("  ", title, append(append(body, threadRow{}), foot...), width, false, false)...)
			if !a.Aside {
				frame := a.diffFrame(v, left)
				for _, s := range a.diffSpots {
					s.Row += len(out)
					a.spots = append(a.spots, s)
				}
				a.diffSpots = nil
				out = append(out, frame...)
			}
			return out
		}
		a.Aside = false
	}
	body := a.body(v, width)
	if a.diff {
		body = append(slices.Clip(body[:len(a.titleRows(v, width))]), a.diffBody(v, width, true)...)
	}
	foot := a.footer(v, width, a.diff)
	a.scroll(len(body), room-len(foot))
	end := min(len(body), a.offset+a.page)
	rows := body[a.offset:end:end]
	if len(rows)+len(foot) > room {
		rows = append(rows, threadRow{text: "More space needed", tone: threadWarn})
	} else {
		a.shown = len(body) > 0 && a.current().Card.Title != ""
		if len(rows)+len(foot) < room {
			rows = append(rows, threadRow{})
		}
		if a.optionRow >= 0 {
			a.optionRow += len(out) + 1 + len(rows)
		}
		a.moveSpots(len(out)+1+len(rows), cardIndent)
		for i, r := range foot {
			if (r.text == "r" || r.text == "tab r") && a.Offers("r") {
				a.ReasonRow = len(out) + 2 + len(rows) + i
			}
		}
		if a.current().Card.Kind == PlannerCard && len(foot) >= len(a.painted) && len(a.painted) > 0 && !v.Asking {
			a.plannerRow = len(out) + 1 + len(rows)
			if a.feedback != "" {
				a.plannerRow++
			}
		}
		for i := range a.reworkRows {
			a.reworkRows[i].Row += len(out) + 1 + len(rows)
		}
		rows = append(rows, foot...)
	}
	if a.shown && a.limit > 0 {
		// The lower edge says that there is more to read.
		a.spots = append(a.spots, Spot{Row: len(out) + 1 + len(rows), From: 3, To: cardIndent + width + 1, Key: SpotMore})
	}
	return append(out, v.frame("  ", title, rows, width, a.limit > 0, len(a.reworkRows) > 0)...)
}

// attentionDiffLeast is the least height of the diff's own frame: its border,
// three lines of the diff and its keys.
const attentionDiffLeast = 6

func (a *Attention) scroll(rows, page int) {
	a.page = max(1, page)
	a.limit = max(0, rows-a.page)
	a.offset = min(a.offset, a.limit)
}

// Diff is the open diff as a pane at the right of the conversation, for a card
// that was just rendered with Aside. It has v.Rows lines of v.Cols cells.
func (a *Attention) Diff(v ThreadView) []string {
	if !a.diff || !a.Aside || v.Cols < 20 || v.Rows < attentionDiffLeast {
		return nil
	}
	width := v.Cols - 3
	body := a.diffBody(v, width, false)
	page := v.Rows - 4
	a.scroll(len(body), page)
	rows := append([]threadRow{{text: a.diffName(v, width), tone: threadPrompt}, {}}, body[a.offset:min(len(body), a.offset+page)]...)
	for len(rows) < v.Rows-1 {
		rows = append(rows, threadRow{})
	}
	rows = append(rows, a.diffKeys(a.limit > 0))
	a.diffSpots = nil
	if width > 0 {
		a.diffSpots = append(a.nameSpot(0, 2, width), a.keySpots(rows[len(rows)-1], len(rows)-1, 2, width)...)
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = v.tinted(v.glyph("│", "|")+" ", threadDim) + v.cells(r, width) + v.tinted(" ", threadDim)
	}
	return out
}

func (a *Attention) diffFrame(v ThreadView, rows int) []string {
	width := v.Cols - 4
	body := a.diffBody(v, width, false)
	a.scroll(len(body), rows-3)
	lines := append(slices.Clone(body[a.offset:min(len(body), a.offset+a.page)]), a.diffKeys(false))
	a.diffSpots = append(a.nameSpot(0, 3, width), a.keySpots(lines[len(lines)-1], len(lines), 2, width)...)
	if a.limit > 0 {
		a.diffSpots = append(a.diffSpots, Spot{Row: len(lines) + 1, From: 1, To: width + 3, Key: SpotMore})
	}
	return v.frame("", threadRow{text: a.diffName(v, width), tone: threadPrompt}, lines, width, a.limit > 0, false)
}

// diffKeys are the keys that work on the open diff now. While a note or an
// answer waits for its Enter, they are those of the card.
func (a *Attention) diffKeys(more bool) threadRow {
	switch {
	case a.Answering():
		return threadRow{}
	case !a.keys:
		return threadRow{text: "tab d", tone: threadAccent, suffix: " close diff"}
	}
	keys := "esc close"
	if len(a.current().Files) > 1 {
		keys = "[ ] files  " + keys
	}
	if more {
		keys = "j/k more  " + keys
	}
	return threadRow{text: keys, tone: threadAccent}
}

func (v ThreadView) tinted(s string, t threadTone) string {
	if v.Plain {
		return s
	}
	return v.paint(s, t)
}

// cells is one row cut or filled to width.
func (v ThreadView) cells(r threadRow, width int) string {
	s := v.fit(r.text+r.suffix, width)
	text := v.tinted(s, r.tone)
	if r.suffix != "" && len(s) > len(r.text) {
		text = v.tinted(s[:len(r.text)], r.tone) + v.tinted(s[len(r.text):], r.suffixTone)
	}
	return text + v.tinted(strings.Repeat(" ", width-uniseg.StringWidth(s)), threadDim)
}

// frame is a box around rows of width cells, with margin at its left.
func (v ThreadView) frame(margin string, title threadRow, rows []threadRow, width int, more, rework bool) []string {
	bar, side := v.glyph("─", "-"), v.glyph("│", "|")
	head := v.fit(title.text, width-1)
	out := []string{v.tinted(margin+v.glyph("┌", "+")+bar+" ", threadDim) + v.tinted(head, title.tone) +
		v.tinted(" "+strings.Repeat(bar, width-1-uniseg.StringWidth(head))+v.glyph("┐", "+"), threadDim)}
	for _, r := range rows {
		out = append(out, v.tinted(margin+side+" ", threadDim)+v.cells(r, width)+v.tinted(" "+side, threadDim))
	}
	scroll := ""
	if more {
		scroll = " j/k more "
		if rework {
			scroll = " up/down "
		}
	}
	return append(out, v.tinted(margin+v.glyph("└", "+")+strings.Repeat(bar, width+2-len(scroll))+scroll+v.glyph("┘", "+"), threadDim))
}

func attentionText(s string) string {
	return strings.ReplaceAll(threadClean(redaction.Private(s)), "\n", " ")
}

func (a *Attention) title() string {
	d := a.current().Card
	if _, asked, ok := strings.Cut(d.Title, " · "); ok && d.Kind == "ask" {
		return asked
	}
	return d.Title
}

func (a *Attention) titleRows(v ThreadView, width int) []threadRow {
	l := ThreadLayout{view: ThreadView{Cols: width + 2}}
	if title := a.title(); title != "" {
		l.wrap(ThreadScroll{}, v.plainText(threadClean(redaction.Private(title))), "", threadPrompt)
	}
	return l.rows
}

func (a *Attention) diffName(v ThreadView, width int) string {
	f := a.current().Files[a.file]
	plus, minus := diffCount(f.Diff)
	counts := fmt.Sprintf("  +%d %s%d  %d of %d", plus, v.glyph("−", "-"), minus, a.file+1, len(a.current().Files))
	return v.fit(attentionText(f.Name), max(1, width-1-uniseg.StringWidth(counts))) + counts
}

// diffBody is the open file's diff, below its name when named is set. Scrolling
// and note edits should not process the entire file again.
func (a *Attention) diffBody(v ThreadView, width int, named bool) []threadRow {
	if a.diffRows == nil || a.diffWidth != width || a.diffNamed != named {
		a.diffWidth, a.diffNamed, a.diffRows = width, named, nil
		if named {
			a.diffRows = []threadRow{{text: a.diffName(v, width), tone: threadAccent}}
		}
		a.diffRows = append(a.diffRows, attentionDiffRows(a.current().Files[a.file].Diff, width, v.glyph("−", "-"))...)
	}
	return a.diffRows
}

func (a *Attention) body(v ThreadView, width int) []threadRow {
	l := ThreadLayout{view: ThreadView{Cols: width + 2}}
	add := func(s string, tone threadTone) {
		if s != "" {
			l.wrap(ThreadScroll{}, v.plainText(threadClean(redaction.Private(s))), "", tone)
		}
	}
	it := a.current()
	d := it.Card
	title := a.title()
	if d.Kind == "ask" {
		d.Summary = "" // the lines around the question say it again
	}
	add(title, threadPrompt)
	add(d.Summary, threadNormal)
	if (d.Kind == "manual" || d.Kind == "finished" || d.Kind == "notice") && len(it.Files) > 0 {
		plus, minus := 0, 0
		for _, f := range it.Files {
			p, m := diffCount(f.Diff)
			plus, minus = plus+p, minus+m
		}
		files := "1 file changed"
		if n := len(it.Files); n > 1 {
			files = fmt.Sprintf("%d files changed", n)
		}
		add(fmt.Sprintf("%s, +%d %s%d.", files, plus, v.glyph("−", "-"), minus), threadNormal)
	}
	add(d.ChangedNote, threadDim)
	add(d.SelfApproval, threadWarn)
	for _, line := range d.Lines {
		if line.Label == "" && line.Note == "" && strings.TrimSpace(line.Text) == strings.TrimSpace(title) {
			continue
		}
		tone := threadNormal
		switch line.Tone {
		case vm.ToneWarn:
			tone = threadWarn
		case vm.ToneBad:
			tone = threadBad
		case vm.ToneMuted:
			tone = threadDim
		case vm.ToneInfo:
			tone = threadAccent
		}
		label := line.Label
		if label == "After Accept" {
			label = "" // its text says so itself: "Accept lets the Marshal …"
		}
		add(strings.TrimSpace(strings.Join([]string{label, line.Text, line.Note}, " ")), tone)
	}
	if d.Plan != nil {
		for _, task := range d.Plan.Tasks {
			add(task.ID+" "+task.Title, threadPrompt)
			for _, group := range [][]string{task.DependsOn, task.Files, task.Criteria, task.Checks} {
				for _, s := range group {
					add(s, threadDim)
				}
			}
		}
	}
	return l.rows
}

// footer lists the keys of the card, and those of a diff that is shown inside it.
func (a *Attention) footer(v ThreadView, width int, inside bool) []threadRow {
	var rows []threadRow
	a.spots = nil
	spot := func(key string, from, to int) {
		if to = min(to, width); from < to {
			a.spots = append(a.spots, Spot{Row: len(rows), From: from, To: to, Key: key})
		}
	}
	add := func(s string, t threadTone) { rows = append(rows, threadRow{text: s, tone: t}) }
	record := func(k string, text string) {
		if uniseg.StringWidth(text) <= width {
			a.reworkRows = append(a.reworkRows, ReworkRow{Row: len(rows), Width: uniseg.StringWidth(text), Key: k})
		}
	}
	key := func(k, does string) {
		rows = append(rows, threadRow{text: k, tone: threadAccent, suffix: " " + does})
	}
	if a.feedback != "" {
		add(attentionText(a.feedback), threadWarn)
	}
	if a.Editing() {
		prompt := a.input.Prompt()
		if a.noting {
			prompt = "What to change, then Enter: " + a.note
		}
		prompt = attentionText(prompt)
		if size := uniseg.StringWidth(prompt); size >= width {
			g := uniseg.NewGraphemes(prompt)
			end := 0
			for size >= width-1 && g.Next() {
				_, end = g.Positions()
				size -= g.Width()
			}
			prompt = prompt[end:]
			prompt = v.glyph("…", "~") + prompt
		}
		spot(SpotEdit, 0, width)
		add(prompt+v.glyph("▍", "|"), threadAccent)
		spot(SpotConfirm, 0, len("enter confirm"))
		spot(SpotCancel, len("enter confirm  "), len("enter confirm  esc cancel"))
		add("enter confirm  esc cancel", threadDim)
		return rows
	}
	if a.choice.ID != "" {
		if a.choice.ID == "pause.rework" {
			record("enter", "enter "+attentionText(a.choice.Label))
		}
		yes, no := "enter "+attentionText(a.choice.Label), "esc cancel"
		size := uniseg.StringWidth(yes)
		spot(SpotConfirm, 0, size)
		if size+2+len(no) <= width {
			spot(SpotCancel, size+2, size+2+len(no))
			add(yes+"  "+no, threadAccent)
			return rows
		}
		add(yes, threadAccent)
		spot(SpotCancel, 0, len(no))
		add(no, threadAccent)
		return rows
	}
	options := a.options()
	a.painted = nil
	if !a.keys && v.Asking {
		return rows
	}
	a.painted = options
	a.optionRow = len(rows)
	where := attentionText(a.current().Where)
	option := func(o attentionOption, tab string) {
		// The adapter card shows Enter on the confirmation after a number.
		if a.current().Card.Kind == "adapter" {
			key(tab+o.key, attentionText(o.choice.Label))
			return
		}
		k, label := o.words(tab)
		if o.choice.ID == "pause.rework" {
			record(o.key, k+" "+label)
		}
		key(k, label)
	}
	if !a.keys {
		if where != "" {
			a.where(where, width, &rows, spot)
		}
		diff := func() {
			switch {
			case len(a.current().Files) == 0:
			case inside:
				spot(SpotDiff, 0, len("tab d close diff"))
				key("tab d", "close diff")
			case !a.diff:
				spot(SpotDiff, 0, len("tab d open diff"))
				key("tab d", "open diff")
			}
		}
		// Of a finished run the diff is the first thing to look at.
		done := a.current().Card.Kind == "finished"
		if done {
			diff()
		}
		a.optionRow = len(rows)
		for _, o := range options {
			tab := "tab "
			if o.numbered() {
				tab = ""
			}
			option(o, tab)
		}
		if slices.ContainsFunc(options, attentionOption.numbered) {
			if a.current().Card.Kind == PlannerCard {
				add("Click an engine or press Tab, its number, then Enter.", threadDim)
			} else {
				add("click an answer, or type its number, then enter", threadDim)
			}
		}
		if !done {
			diff()
		}
		return rows
	}
	a.optionRow = len(rows)
	for _, o := range options {
		option(o, "")
	}
	if where != "" {
		a.where(where, width, &rows, spot)
	}
	var nav []string
	if len(a.items) > 1 {
		nav = append(nav, "left/right pending")
	}
	if inside {
		nav = append(nav, a.diffKeys(false).text)
	} else if len(a.current().Files) > 0 && !a.diff {
		spot(SpotDiff, 0, len("d open diff"))
		key("d", "open diff")
	}
	if len(nav) > 0 {
		a.spots = append(a.spots, a.keySpots(threadRow{text: strings.Join(nav, "  ")}, len(rows), 0, width)...)
		add(strings.Join(nav, "  "), threadAccent)
	}
	return rows
}

// words are the option as the card lists it: its key, then what it does. tab
// comes before a key that works only in KEYS.
func (o attentionOption) words(tab string) (key, does string) {
	does = attentionText(o.choice.Label)
	if o.action == 'r' && o.key == "r" || o.now || o.note || o.numbered() {
		return tab + o.key, does
	}
	return tab + o.key + " enter", does
}

// diffCount counts the added and removed lines of one file's diff.
func diffCount(diff string) (plus, minus int) {
	inside := !strings.Contains("\n"+diff, "\n@@") // git's own lines come before the first change
	for line := range strings.SplitSeq(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			inside = true
		case inside && strings.HasPrefix(line, "+"):
			plus++
		case inside && strings.HasPrefix(line, "-"):
			minus++
		}
	}
	return plus, minus
}

// attentionDiffRows is a file's diff without git's own lines. A change further
// down in the file says at which line it is.
func attentionDiffRows(diff string, width int, less string) []threadRow {
	l := ThreadLayout{view: ThreadView{Cols: width + 2}}
	head := true // git's own lines before the first change of the file
	for line := range strings.SplitSeq(strings.TrimSuffix(threadClean(redaction.Private(diff)), "\n"), "\n") {
		if strings.HasPrefix(line, "@@") {
			head = false
			if at := diffHunkLine(line); at > 1 {
				l.wrap(ThreadScroll{}, fmt.Sprintf("line %d", at), "", threadDim)
			}
			continue
		}
		if head && slices.ContainsFunc([]string{"diff --git ", "index ", "--- ", "+++ ", "new file mode 100644", "deleted file mode 100644"},
			func(own string) bool { return strings.HasPrefix(line, own) }) {
			continue
		}
		switch {
		case strings.HasPrefix(line, "+"):
			l.wrap(ThreadScroll{}, "+ "+line[1:], "", threadAdded)
		case strings.HasPrefix(line, "-"):
			l.wrap(ThreadScroll{}, less+" "+line[1:], "", threadRemoved)
		default:
			l.wrap(ThreadScroll{}, " "+line, "", threadDim)
		}
	}
	return l.rows
}

// diffHunkLine is the line of the new file at which a hunk begins, 0 if unknown.
func diffHunkLine(hunk string) (line int) {
	if _, at, ok := strings.Cut(hunk, " +"); ok {
		fmt.Sscanf(at, "%d", &line)
	}
	return line
}

// PlannerRows gives each visible engine button its row inside the card.
func (a *Attention) PlannerRows() map[int]string {
	if !a.shown || a.plannerRow == 0 {
		return nil
	}
	rows := map[int]string{}
	for i, o := range a.painted {
		if o.choice.ID == PlannerChoice {
			rows[a.plannerRow+i] = o.key
		}
	}
	return rows
}
