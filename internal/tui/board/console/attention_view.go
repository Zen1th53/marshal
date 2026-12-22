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

// Render returns the dock's natural height, bounded by v.Rows. Reserve
// these rows above the composer and give the remainder to ThreadView.
// The caller applies its known-secret policy before supplying snapshots.
func (a *Attention) Render(v ThreadView) []string {
	wait := a.waitLabel()
	a.shown = false
	a.painted = nil
	defer func() {
		if !a.shown && !a.input.WantsText() {
			a.cancel()
		}
	}()
	if v.Cols <= 0 || v.Rows <= 0 {
		return nil
	}
	var out []string
	if w := a.warning; w.Suggestion != "" && (w.Reading != "" || w.Reason != "") {
		// One line of the conversation, not a card: there is nothing to press.
		l := ThreadLayout{view: ThreadView{Cols: v.Cols - 2}}
		l.wrap(ThreadScroll{}, attentionText(strings.TrimSpace(w.Reading+" "+w.Reason)+". "+w.Suggestion), "", threadWarn)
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
	body := a.body(v, width)
	foot := a.footer(v, width)
	a.page = max(1, room-len(foot))
	a.limit = max(0, len(body)-a.page)
	a.offset = min(a.offset, a.limit)
	end := min(len(body), a.offset+a.page)
	rows := body[a.offset:end:end]
	if len(rows)+len(foot) > room {
		rows = append(rows, threadRow{text: "More space needed", tone: threadWarn})
	} else {
		a.shown = len(body) > 0 && a.current().Card.Title != ""
		if len(rows)+len(foot) < room {
			rows = append(rows, threadRow{})
		}
		rows = append(rows, foot...)
	}
	paint := func(s string, t threadTone) string {
		if v.Plain {
			return s
		}
		return v.paint(s, t)
	}
	bar, side := v.glyph("─", "-"), v.glyph("│", "|")
	head := "waits on you"
	if len(a.items) > 1 {
		head += fmt.Sprintf("  %d of %d", a.index+1, len(a.items))
	}
	if uniseg.StringWidth(head+wait) <= width-1 {
		head += wait
	}
	head = v.fit(head, width-1)
	out = append(out, paint("  "+v.glyph("┌", "+")+bar+" ", threadDim)+paint(head, threadAccent)+
		paint(" "+strings.Repeat(bar, width-1-uniseg.StringWidth(head))+v.glyph("┐", "+"), threadDim))
	for _, r := range rows {
		s := v.fit(r.text+r.suffix, width)
		right := strings.Repeat(" ", width-uniseg.StringWidth(s)) + " " + side
		text := paint(s, r.tone)
		if r.suffix != "" && len(s) > len(r.text) {
			text = paint(s[:len(r.text)], r.tone) + paint(s[len(r.text):], r.suffixTone)
		}
		out = append(out, paint("  "+side+" ", threadDim)+text+paint(right, threadDim))
	}
	scroll := ""
	if a.limit > 0 {
		scroll = " j/k more "
	}
	out = append(out, paint("  "+v.glyph("└", "+")+strings.Repeat(bar, width+2-len(scroll))+scroll+v.glyph("┘", "+"), threadDim))
	return out
}

func attentionText(s string) string {
	return strings.ReplaceAll(threadClean(redaction.Private(s)), "\n", " ")
}

func (a *Attention) body(v ThreadView, width int) []threadRow {
	l := ThreadLayout{view: ThreadView{Cols: width + 2}}
	add := func(s string, tone threadTone) {
		if s != "" {
			l.wrap(ThreadScroll{}, threadClean(redaction.Private(s)), "", tone)
		}
	}
	it := a.current()
	d := it.Card
	title := d.Title
	if d.Kind == "ask" {
		// The question is the title; the lines around it say it again.
		if _, asked, ok := strings.Cut(title, " · "); ok {
			title = asked
		}
		d.Summary = ""
	}
	add(title, threadPrompt)
	if a.diff {
		f := it.Files[a.file]
		plus, minus := diffCount(f.Diff)
		add(fmt.Sprintf("%s  +%d %s%d  %d of %d", attentionText(f.Name), plus, v.glyph("−", "-"), minus, a.file+1, len(it.Files)), threadAccent)
		// Scrolling and note edits should not reprocess an entire file.
		if a.diffRows == nil || a.diffWidth != width {
			a.diffWidth = width
			a.diffRows = append(l.rows, attentionDiffRows(f.Diff, width)...)
		}
		return a.diffRows
	}
	add(d.Summary, threadNormal)
	if (d.Kind == "manual" || d.Kind == "finished") && len(it.Files) > 0 {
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
		add(strings.TrimSpace(strings.Join([]string{line.Label, line.Text, line.Note}, " ")), tone)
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

func (a *Attention) footer(v ThreadView, width int) []threadRow {
	var rows []threadRow
	add := func(s string, t threadTone) { rows = append(rows, threadRow{text: s, tone: t}) }
	key := func(k, does string) {
		rows = append(rows, threadRow{text: k, tone: threadAccent, suffix: " " + does})
	}
	if a.feedback != "" {
		add(attentionText(a.feedback), threadWarn)
	}
	if a.input.WantsText() {
		prompt := attentionText(a.input.Prompt())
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
		add(prompt+v.glyph("▍", "|"), threadAccent)
		add("enter confirm  esc cancel", threadDim)
		return rows
	}
	if a.choice.ID != "" {
		add("enter "+attentionText(a.choice.Label)+"  esc cancel", threadAccent)
		return rows
	}
	options := a.options()
	a.painted = options
	if !a.keys && v.Asking {
		return rows
	}
	where := attentionText(a.current().Where)
	if !a.keys {
		if where != "" {
			l := ThreadLayout{view: ThreadView{Cols: width + 2}}
			l.wrap(ThreadScroll{}, where, "", threadDim)
			rows = append(rows, l.rows...)
		}
		diff := func() {
			if len(a.current().Files) > 0 {
				key("tab d", "open diff")
			}
		}
		// Of a finished run the diff is the first thing to look at.
		done := a.current().Card.Kind == "finished"
		if done {
			diff()
		}
		for _, o := range options {
			tab := "tab "
			if o.numbered() {
				tab = ""
			}
			key(o.words(tab))
		}
		if slices.ContainsFunc(options, attentionOption.numbered) {
			add("type the number, then enter", threadDim)
		}
		if !done {
			diff()
		}
		return rows
	}
	for _, o := range options {
		key(o.words(""))
	}
	if where != "" {
		l := ThreadLayout{view: ThreadView{Cols: width + 2}}
		l.wrap(ThreadScroll{}, where, "", threadDim)
		rows = append(rows, l.rows...)
	}
	var nav []string
	if len(a.items) > 1 {
		nav = append(nav, "left/right pending")
	}
	if a.diff {
		if len(a.current().Files) > 1 {
			nav = append(nav, "[ ] files")
		}
		nav = append(nav, "esc close")
	} else if len(a.current().Files) > 0 {
		key("d", "open diff")
	}
	if len(nav) > 0 {
		add(strings.Join(nav, "  "), threadAccent)
	}
	return rows
}

// words are the option as the card lists it: its key, then what it does. tab
// comes before a key that works only in KEYS.
func (o attentionOption) words(tab string) (key, does string) {
	does = attentionText(o.choice.Label)
	if o.now || o.key >= "1" && o.key <= "9" {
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

func attentionDiffRows(diff string, width int) []threadRow {
	l := ThreadLayout{view: ThreadView{Cols: width + 2}}
	head := true // git's own lines before the first change of the file
	for line := range strings.SplitSeq(strings.TrimSuffix(threadClean(redaction.Private(diff)), "\n"), "\n") {
		head = head && !strings.HasPrefix(line, "@@")
		if head && (strings.HasPrefix(line, "diff --git ") || strings.HasPrefix(line, "index ") || strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ")) {
			continue
		}
		tone := threadDim
		if strings.HasPrefix(line, "+") {
			tone = threadOK
		}
		if strings.HasPrefix(line, "-") {
			tone = threadBad
		}
		l.wrap(ThreadScroll{}, line, "", tone)
	}
	return l.rows
}
