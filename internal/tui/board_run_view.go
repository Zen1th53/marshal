package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/usage"
)

// Open Run, Inbox and Readiness from Ctrl+K. Each uses the same view model
// as Home and the Web Board. A page is drawn in Home's place. Esc or 1
// returns to Home, and every Home key still works on a page.
const (
	homePageRun   = "run"
	homePageInbox = "inbox"
	homePageReady = "ready"
)

// homePageNames is each page's title, in the order the tab row lists them.
var homePageNames = []struct{ page, key, name string }{
	{"", "1", "Home"},
	{homePageRun, "r", "Run"},
	{homePageInbox, "i", "Inbox"},
	{homePageReady, "c", "Readiness"},
}

// The page key bar, long and short.
const (
	pageKeysLong  = "j k move   PgUp PgDn page   ⏎ open   r i c views   Esc home   ? keys"
	pageKeysShort = "j k  PgDn  r i c  Esc home  ? keys"
)

// pageLine is one body row of a page; id is set on a row the selection
// can rest on (a lane's name or a task's id). A row that depends on the
// width it is drawn in (columns, flowing items) sets fill: expandLines turns
// it into the rows that fit, and text keeps its words without styling for
// whoever reads the page's content.
type pageLine struct {
	text, id string
	// sect names a section head ("LANES"); count is shown beside it, or
	// left out when negative.
	sect  string
	count int
	// fill is the rows for w cells (after the row's lead), nil for text.
	fill func(w int) []string
	// fillIn is fill for a row that also asks whether the whole screen is
	// too narrow for columns (Activity).
	fillIn func(w int, narrow bool) []string
	// cont marks the rows after the first of a selectable row: indented
	// like it, with no cursor.
	cont bool
}

// pageState is a page's selection and scroll across paints: the selected
// row's id, its index at the last paint (where the selection falls back to
// when that row is gone), the first body row drawn and the body's height.
type pageState struct {
	consoleLimits bool
	sel           string
	selIdx        int
	scroll, room  int
	ids           []string
	runPalette    *CommandPalette
}

// renderHomePage is page of b in cols x rows. It keeps the selection on
// the same id while rows come, go or move, and scrolls so the selected row
// is drawn. It reads nothing but its arguments and st.
func renderHomePage(v boardVisual, b vm.Board, page string, st *pageState, cols, rows int) []string {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	now := firstTime(b.Now, b.Top.Clock, v.now)
	var left, right []pageLine
	switch page {
	case homePageRun:
		b = terminalWorkerRates(b, st.runPalette)
		left = append(laneAdmissionLines(v, b.Activity), runWorkLines(v, b, now)...)
		right = runSideLines(v, b, now)
	case homePageInbox:
		left = inboxPageLines(v, b, now)
	default:
		if st.consoleLimits {
			left = consoleLimitLines(v, b, now)
			b.Limits = nil // Replace only the classic provider limit rows.
		}
		left = append(left, readyPageLines(v, b, now)...)
	}
	// Wide: work on the left, Activity and the Marshal on the right.
	// Narrow: one column, the side sections under the work.
	wide := cols >= 120 && len(right) > 0
	leftW, rightW := cols, cols
	if wide {
		leftW = cols * 3 / 5
		rightW = cols - leftW - 1
	}
	left, right = v.expandLines(left, leftW, cols), v.expandLines(right, rightW, cols)
	if !wide {
		if len(right) > 0 {
			left = append(left, pageLine{})
		}
		left = append(left, right...)
		right = nil
	}
	st.ids = st.ids[:0]
	for _, l := range left {
		if l.id != "" {
			st.ids = append(st.ids, l.id)
		}
	}
	if len(st.ids) > 0 {
		if i := slices.Index(st.ids, st.sel); i >= 0 {
			st.selIdx = i
		} else {
			st.selIdx = min(max(st.selIdx, 0), len(st.ids)-1)
			st.sel = st.ids[st.selIdx]
		}
	} else {
		st.sel, st.selIdx = "", 0
	}

	head := []string{v.homeHeader(inboxTop(b), cols), v.pageTabs(page, cols)}
	if b.Top.ChooseWorkMode {
		head = append(head, v.homeLines("Work mode", v.workModePrompt(), cols, "waiting", 3)...)
	}
	head = append(head, "")
	status := v.statusRows(cols, rows)
	under := max(1, len(status))
	bottom := under
	if rows >= 4 {
		bottom++
	}
	if v.quit != "" && rows >= 2 {
		// The quit question is the key bar's own line, highlighted.
		status = v.quitRows(cols, rows)
		under, bottom = len(status), len(status)
	}
	room := max(0, rows-bottom-len(head))
	if room == 0 {
		head = head[:min(len(head), max(0, rows-bottom))]
	} else if room < 3 {
		// A short screen gives up the blank row under the tabs first.
		head = head[:len(head)-1]
		room = max(0, rows-bottom-len(head))
	}
	st.room = room
	maxScroll := max(0, len(left)-room)
	st.scroll = min(max(st.scroll, 0), maxScroll)
	if st.sel != "" {
		at := slices.IndexFunc(left, func(l pageLine) bool { return l.id == st.sel })
		if at < st.scroll {
			st.scroll = at
		} else if at >= st.scroll+room {
			st.scroll = at - room + 1
		}
	}
	lines := make([]string, rows)
	for i := range lines {
		lines[i] = strings.Repeat(" ", cols)
	}
	for i, s := range head {
		lines[i] = PadCell(s, cols)
	}
	for i := 0; i < room; i++ {
		row := ""
		if j := st.scroll + i; j < len(left) {
			row = v.pageRow(left[j], st.sel, leftW)
		}
		if wide {
			r := ""
			if i < len(right) {
				r = v.pageRow(right[i], "", rightW)
			}
			row = PadCell(row, leftW) + " " + r
		}
		lines[len(head)+i] = PadCell(row, cols)
	}
	if bottom > under {
		keys := pageKeysLong
		if VisibleLen(" "+keys) > cols {
			keys = pageKeysShort
		}
		if more := len(left) - st.scroll - room; more > 0 {
			keys = fmt.Sprintf("+%d below · ", more) + keys
		}
		lines[rows-bottom] = PadCell(v.fg("dim", " "+Truncate(keys, cols-1)), cols)
	}
	copy(lines[rows-under:], status)
	if !v.unicode() {
		return v.ascii(lines, cols)
	}
	return lines
}

// pageTabs is row 1 of a page: the four pages with their keys, the open
// one marked: bold, in the accent and underlined, or in brackets where
// there is no colour to show it.
func (v boardVisual) pageTabs(page string, cols int) string {
	plain := v.theme == nil || v.theme.Mode == ThemeNoColor || v.theme.Mode == ThemeMonochrome
	var parts []string
	for _, p := range homePageNames {
		s := p.key + " " + p.name
		switch {
		case p.page != page:
			s = v.fg("dim", s)
		case plain:
			s = v.bold("[" + s + "]")
		default:
			s = "\x1b[4m" + v.bold(v.fg("accent", s)) + "\x1b[24m"
		}
		parts = append(parts, s)
	}
	return Truncate(" "+strings.Join(parts, "   "), cols)
}

// expandLines turns the rows that depend on their width (fill) into the
// rows that fit w cells, the first keeping the row's id.
func (v boardVisual) expandLines(lines []pageLine, w, screen int) []pageLine {
	out := make([]pageLine, 0, len(lines))
	for _, l := range lines {
		if l.fill == nil && l.fillIn == nil {
			out = append(out, l)
			continue
		}
		lead := 1
		if l.id != "" {
			lead = 3
		}
		var rows []string
		if l.fillIn != nil {
			rows = l.fillIn(max(1, w-lead), screen < activityColsMin)
		} else {
			rows = l.fill(max(1, w-lead))
		}
		if len(rows) == 0 {
			rows = []string{""}
		}
		for i, r := range rows {
			n := pageLine{text: r, id: l.id}
			if i > 0 {
				n.id, n.cont = "", l.id != ""
			}
			out = append(out, n)
		}
	}
	return out
}

// pageRow is one body row, w cells wide; the selected row is marked.
func (v boardVisual) pageRow(l pageLine, sel string, w int) string {
	if w <= 0 {
		return ""
	}
	if l.sect != "" {
		return " " + v.sectionHead(l.sect, l.count, max(0, w-2))
	}
	lead := " "
	if l.id != "" || l.cont {
		lead = "   "
		if l.id != "" && l.id == sel {
			lead = " " + v.fg("accent", "▸") + " "
		}
	}
	return Truncate(lead+l.text, w)
}

// section is a heading row without a count.
func (v boardVisual) section(name string) pageLine {
	return pageLine{sect: name, count: -1}
}

// sectionN is a heading row with the number of rows under it.
func (v boardVisual) sectionN(name string, n int) pageLine {
	return pageLine{sect: name, count: n}
}

// dim is the quiet text row: empty states, hints.
func (v boardVisual) dimLine(s string) pageLine {
	return pageLine{text: s, fill: func(w int) []string {
		var out []string
		for _, r := range wrapWords(s, w) {
			out = append(out, v.fg("dim", r))
		}
		return out
	}}
}

// joinItems joins styled items with the dim separator.
func (v boardVisual) joinItems(items []string) string {
	return strings.Join(items, v.fg("dim", " · "))
}

// flowItems packs items, joined by the dim separator, into rows of at most
// w cells, breaking between items; an item longer than a row is cut.
func (v boardVisual) flowItems(items []string, w int) []string {
	sep := v.fg("dim", " · ")
	var out []string
	line := ""
	for _, it := range items {
		if it = strings.TrimSpace(it); it == "" {
			continue
		}
		if VisibleLen(it) > w {
			// Longer than a row: wrapped at its words, quiet.
			if line != "" {
				out = append(out, line)
				line = ""
			}
			for _, p := range wrapWords(StripANSI(it), w) {
				out = append(out, v.fg("dim", Truncate(p, w)))
			}
			continue
		}
		switch {
		case line == "":
			line = it
		case VisibleLen(line)+3+VisibleLen(it) <= w:
			line += sep + it
		default:
			out = append(out, line)
			line = it
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

// itemsLine is a row of items that flows onto more rows in a narrow pane.
func (v boardVisual) itemsLine(items ...string) pageLine {
	var plain []string
	for _, it := range items {
		if it = strings.TrimSpace(StripANSI(it)); it != "" {
			plain = append(plain, it)
		}
	}
	return pageLine{text: strings.Join(plain, " · "), fill: func(w int) []string { return v.flowItems(items, w) }}
}

// labelItems is a dim label before items that flow under it.
func (v boardVisual) labelItems(label string, items []string) pageLine {
	l := v.itemsLine(items...)
	l.text = label + " " + l.text
	l.fill = func(w int) []string {
		rows := v.flowItems(items, max(1, w-7))
		for i, r := range rows {
			if i == 0 {
				rows[i] = v.labelled(label, 7, r)
			} else {
				rows[i] = strings.Repeat(" ", 7) + r
			}
		}
		return rows
	}
	return l
}

// labelled is a dim label, padded to width, before value.
func (v boardVisual) labelled(label string, width int, value string) string {
	return v.fg("dim", label+strings.Repeat(" ", max(1, width-len(label)))) + value
}

// stageMark is a stage's mark: done, skipped, current, not started.
func (v boardVisual) stageItem(s vm.Stage) string {
	uni := v.unicode()
	pick := func(u, a string) string {
		if uni {
			return u
		}
		return a
	}
	name := strings.TrimSpace(s.Name + " " + s.Note)
	switch s.State {
	case "done":
		return v.fg("done", pick("✓", "v")) + " " + name
	case "skipped":
		return v.fg("dim", pick("–", "-")+" "+name)
	case "cancelled":
		return v.fg("waiting", name)
	case "current":
		return v.bold(v.fg("accent", pick("▸", ">")+" "+name))
	}
	return v.fg("dim", pick("○", ".")+" "+name)
}

// runWorkLines is the Run view's work: stages, progress, lanes and tasks.
func runWorkLines(v boardVisual, b vm.Board, now time.Time) []pageLine {
	pl := b.Plan
	var out []pageLine
	if len(b.CommandWaits) > 0 {
		out = append(out, v.section("SAVED COMMANDS"))
		for _, line := range b.CommandWaits {
			out = append(out, v.dimLine(line))
		}
		out = append(out, pageLine{})
	}
	out = append(out, v.section("STAGES"))
	if len(pl.Stages) == 0 {
		out = append(out, v.dimLine("no plan stages yet"))
	} else {
		var plain []string
		for _, s := range pl.Stages {
			mark := ""
			switch s.State {
			case "done":
				mark = "✓ "
			case "skipped":
				mark = "– "
			case "current":
				mark = "▸ "
			}
			plain = append(plain, strings.TrimSpace(mark+s.Name+" "+s.Note))
		}
		stages := pl.Stages
		out = append(out, pageLine{text: strings.Join(plain, " · "), fill: func(w int) []string {
			// Three spaces between stages, broken between two of them.
			var rows []string
			line := ""
			for _, s := range stages {
				it := v.stageItem(s)
				switch {
				case line == "":
					line = it
				case VisibleLen(line)+3+VisibleLen(it) <= w:
					line += "   " + it
				default:
					rows = append(rows, Truncate(line, w))
					line = it
				}
			}
			if line != "" {
				rows = append(rows, Truncate(line, w))
			}
			return rows
		}})
	}
	if t := joinDot(pl.Title, pl.Accepted); t != "" {
		out = append(out, v.itemsLine(pl.Title, pl.Accepted))
	}
	eta := "ETA unknown"
	if pl.ETA > 0 {
		eta = "ETA " + compactDur(pl.ETA)
	}
	doneText, _ := b.Top.DoneCounts(pl.Done, pl.Total)
	stats := []string{
		doneText,
		b.Top.WorkCounts(),
		fmt.Sprintf("%d waiting", pl.Waiting),
		eta,
		fmt.Sprintf("%d merged/h", pl.MergedPerHr),
		fmt.Sprintf("%d reworked", pl.Reworked),
	}
	if pl.TokensKnown || pl.Tokens > 0 {
		stats = append(stats, compactTokens(pl.Tokens)+" tokens")
	}
	out = append(out, v.itemsLine(append(stats, sparkline(pl.Throughput, v.unicode()))...))
	if b.Waiting != nil {
		out = append(out, v.itemsLine("run waits: "+waitText(*b.Waiting, now)))
	}

	out = append(out, pageLine{}, v.sectionN("LANES", len(b.Lanes.Items)))
	if len(b.Lanes.Items) == 0 {
		out = append(out, v.dimLine("no build lanes"))
	}
	if b.Lanes.Limits != "" {
		out = append(out, v.labelItems("limit", strings.Split(strings.TrimPrefix(b.Lanes.Limits, "limit "), " · ")))
	}
	for _, l := range b.Lanes.Items {
		l := l
		line := pageLine{id: "lane:" + l.Name, text: laneText(boardVisual{}, l, now)}
		line.fill = func(w int) []string { return v.flowItems(laneItems(v, l, now), w) }
		out = append(out, line)
	}

	out = append(out, pageLine{}, v.sectionN("TASKS", len(b.Tasks)))
	if len(b.Tasks) == 0 {
		out = append(out, v.dimLine("no tasks yet"))
	} else if strings.EqualFold(b.Top.WorkMode, "manual") {
		var workers []string
		for _, task := range b.Tasks {
			if task.Writer != "" && task.State != "dropped" && task.State != "cancelled" {
				name := marshalDisplayName(task.Writer)
				if !slices.Contains(workers, name) {
					workers = append(workers, name)
				}
			}
		}
		if len(workers) > 0 {
			out = append(out, v.itemsLine("Task workers", strings.Join(workers, ", ")))
		}
	}
	idW, stW := taskColumns(b.Tasks)
	for _, t := range b.Tasks {
		t := t
		out = append(out, pageLine{id: "task:" + t.ID, text: joinDot(terminalTaskID(t.ID), t.State, t.Title), fill: func(w int) []string {
			return v.taskRows(t, now, idW, stW, w)
		}})
	}
	earlierIDs := make([]string, 0, len(b.EarlierRuns))
	for _, run := range b.EarlierRuns {
		earlierIDs = append(earlierIDs, run.ID)
	}
	earlierShort := shortRunIDs(earlierIDs)
	for k, run := range b.EarlierRuns {
		names := make([]string, 0, len(run.Tasks))
		for _, task := range run.Tasks {
			names = append(names, strings.TrimSpace(task.ID+" "+firstLine(task.Title)))
		}
		// The run's short id and the key hint wrap onto the next row instead of
		// being cut at the edge.
		items := []string{"Earlier run: " + strings.Join(names, ", "), countOf(len(run.Tasks), "task"), earlierShort[k], "Enter to view"}
		out = append(out, pageLine{
			id:   "earlier-run:" + run.ID,
			text: joinDot(items...),
			fill: func(w int) []string { return v.flowItems(items, w) },
		})
	}
	return out
}

// Run covers Home, so the mounted Console may be absent. Check the
// configured attachment on each paint without changing the shared Web rows.
func terminalWorkerRates(b vm.Board, palette *CommandPalette) vm.Board {
	if palette != nil && palette.consoleStatus != nil {
		return b
	}
	for i, lane := range b.Lanes.Items {
		if lane.Rate != nil {
			b.Lanes.Items = slices.Clone(b.Lanes.Items)
			for j := i; j < len(b.Lanes.Items); j++ {
				b.Lanes.Items[j].Rate = nil
			}
			break
		}
	}
	return b
}

// laneItems is one lane as items: worker, provider and model, task, step,
// elapsed, last signal and why it waits.
func laneItems(v boardVisual, l vm.Lane, now time.Time) []string {
	signal := "signal " + firstSet(l.Signal.Label, l.Signal.State)
	if l.LastSignal > 0 {
		signal += " " + compactDur(l.LastSignal) + " ago"
	}
	if l.Stale {
		signal += " " + v.fg("failed", "STALE")
	}
	who := strings.TrimSpace(strings.Trim(l.Provider+"/"+l.Model, "/") + " " + l.Effort)
	items := []string{v.strong(l.Name), who, l.Task, l.Step, compactDur(l.Elapsed), v.fg("dim", signal)}
	if l.Signal.State == vm.SignalNone && l.LastSignal == 0 && !l.Stale {
		// A worker window has no heartbeat to read: that is no news to the owner.
		items = slices.Delete(items, 5, 6)
	}
	if rate := vm.RateFigure(l.Rate); rate != nil && l.Step == "idle" && !l.Reviewing && !l.Stale {
		speed := fmt.Sprint(*rate)
		if *rate == 0 {
			speed = "<1"
		}
		items = append(items, "last task "+speed+" t/s")
	}
	activity := l.LaneActivity
	if l.Waiting != nil {
		items = append(items, "waits: "+waitText(*l.Waiting, now))
		if activity.RetryAt != nil {
			activity.RetryAt, activity.Notice = nil, "" // said in why it waits
		}
	}
	items = append(items, activity.Words(now)...)
	if l.Waiting == nil && l.Note != "" {
		items = append(items, l.Note)
	}
	return items
}

// laneText is one lane: worker, provider and model, task, step, elapsed,
// last signal and why it waits.
func laneText(v boardVisual, l vm.Lane, now time.Time) string {
	var parts []string
	for _, it := range laneItems(v, l, now) {
		if it = strings.TrimSpace(it); it != "" {
			parts = append(parts, it)
		}
	}
	return v.joinItems(parts)
}

// taskState is a task row's state as the mark's model state, the word shown
// and any second mark: a task sent back keeps its building mark and gains
// "sent back N×".
func taskState(t vm.Task) (st model.TaskState, word, extra string) {
	switch t.State {
	case "merged":
		return model.TaskMerged, firstSet(t.Note, "merged"), ""
	case "review":
		return model.TaskReview, "in review", ""
	case "building":
		if n, ok := strings.CutPrefix(t.Note, "rework "); ok {
			return model.TaskWorking, "building", "sent back " + n + "×"
		}
		return model.TaskWorking, "building", ""
	case "cancelled", "dropped":
		return model.TaskCancelled, t.State, ""
	case "waiting":
		if t.Note == doesNotCompileWord || t.Note == checkFailedWord || t.Note == checkNotRunWord {
			return "needs", t.Note, ""
		}
		if strings.HasPrefix(t.Note, "stuck") {
			return "needs", "needs you", ""
		}
		if t.Note != "" {
			return model.TaskQueued, t.Note, ""
		}
		return model.TaskQueued, "queued", ""
	}
	return model.TaskQueued, t.State, ""
}

// taskColumns is the width of the id and state-word columns for tasks.
// terminalTaskID shows the task portion of a retained run's qualified ID.
// The title beside it carries the short run ID and the selection keeps the full ID.
func terminalTaskID(id string) string {
	if run, task, ok := strings.Cut(id, "/"); ok {
		if _, numeric := runIDDigits(run); numeric {
			return task
		}
	}
	return id
}

func taskColumns(tasks []vm.Task) (idW, stW int) {
	for _, t := range tasks {
		idW = min(max(idW, VisibleLen(terminalTaskID(t.ID))), maxTaskIDWidth)
		_, word, _ := taskState(t)
		stW = max(stW, VisibleLen(word))
	}
	return idW, stW
}

// taskColor is the colour of a task's mark and state word.
func taskColor(st model.TaskState) string {
	if st == "cancelled" {
		return "dim"
	}
	return boardStateColor(st)
}

func taskPeople(t vm.Task) string {
	var writer, reviewer string
	if who := t.WriterWords(); who != "" {
		writer = "by " + who
	}
	if t.Reviewer != "" {
		reviewer = "review " + t.Reviewer
	}
	return joinDot(writer, reviewer)
}

// taskRows is one task as rows of w cells: glyph, id, state word, title and,
// quieter, who writes and reviews and why it waits. The title wraps under
// itself and the quiet columns move to a row of their own before anything is
// cut.
func (v boardVisual) taskRows(t vm.Task, now time.Time, idW, stW, w int) []string {
	st, word, extra := taskState(t)
	color := taskColor(st)
	mark := st
	if st == "cancelled" {
		mark = model.TaskParked
	}
	head := v.fg(color, v.glyph(mark)) + " " + v.strong(PadCell(terminalTaskID(t.ID), idW)) + " " + v.fg(color, PadCell(word, stW))
	headW := VisibleLen(head) + 2
	var tail []string
	if extra != "" {
		tail = append(tail, v.fg("waiting", v.uniOr("▲", "^")+" "+extra))
	}
	if people := taskPeople(t); people != "" {
		tail = append(tail, v.fg("dim", people))
	}
	switch {
	case t.Waiting != nil:
		tail = append(tail, v.fg("dim", taskWaitText(*t.Waiting, now)))
	case t.Note != "" && st != model.TaskQueued && st != "needs" && extra == "":
		tail = append(tail, v.fg("dim", t.Note))
	}
	if t.Check != "" && (t.Waiting == nil || !strings.Contains(t.Waiting.Label, t.Check)) {
		tail = append(tail, v.fg("waiting", t.Check))
	}
	title := strings.TrimSpace(t.Title)
	room := max(1, w-headW)
	titles := wrapWords(title, room)
	if len(titles) == 0 {
		titles = []string{""}
	}
	indent := strings.Repeat(" ", headW)
	rows := []string{head + "  " + titles[0]}
	for _, tl := range titles[1:] {
		rows = append(rows, indent+tl)
	}
	// The quiet columns join the last title row when they fit, else flow
	// under it.
	whole := v.joinItems(tail)
	last := rows[len(rows)-1]
	switch {
	case len(tail) == 0:
	case VisibleLen(last)+2+VisibleLen(whole) <= w:
		rows[len(rows)-1] = last + "  " + whole
	default:
		for _, r := range v.flowItems(tail, room) {
			rows = append(rows, indent+r)
		}
	}
	if t.ReviewQueued {
		rows = append(rows, indent+marshal.ManualReviewQueued)
	}
	if t.ReviewWait != nil {
		if t.ReviewWait.Historical {
			for _, line := range wrapWords(t.ReviewWait.Description, room) {
				rows = append(rows, indent+line)
			}
		}
		for _, action := range reviewWaitOptions(t) {
			for _, line := range wrapWords(action, room) {
				rows = append(rows, indent+line)
			}
		}
	}
	for i, r := range rows {
		rows[i] = Truncate(r, w)
	}
	return rows
}

func reviewWaitOptions(t vm.Task) []string {
	if t.ReviewWait.Historical {
		return nil
	}
	var actions []string
	for _, provider := range t.ReviewWait.Providers {
		actions = append(actions, "Switch to "+provider+": /marshal settings review-provider "+provider)
	}
	if t.ReviewWait.Again {
		actions = append(actions, "Review it again: /marshal review "+t.ID)
	} else if len(actions) == 0 {
		actions = append(actions, "No other enabled review provider has room.")
	}
	if t.ReviewWait.Merge {
		actions = append(actions, "Merge on your own checks: /marshal merge "+t.ID)
	}
	return actions
}

// uniOr is u in a Unicode theme, a in an ASCII one.
func (v boardVisual) uniOr(u, a string) string {
	if v.unicode() {
		return u
	}
	return a
}

// taskWaitText keeps the task's waiting reason in the owner's words.
func taskWaitText(w vm.Waiting, now time.Time) string {
	if w.Code == vm.WaitReviewProvider || w.Source == vm.SourceHandInReview {
		return w.Label
	}
	if w.Code == vm.WaitOwner && w.Label != "" {
		if strings.Contains(w.Label, "waits for you: ") {
			return w.Label
		}
		return "waits: " + w.Label
	}
	return "waits: " + waitText(w, now)
}

// waitText is why something waits: the reason, its code, what blocks it
// and until when.
func waitText(w vm.Waiting, now time.Time) string {
	s := firstSet(w.Label, w.Code)
	var more []string
	if w.Code != "" && w.Label != "" {
		more = append(more, w.Code)
	}
	if w.BlockerID != "" {
		more = append(more, "on "+w.BlockerID)
	}
	if !w.RetryAt.IsZero() {
		more = append(more, "until "+w.RetryAt.Local().Format("15:04")+" (in "+compactDur(w.RetryAt.Sub(now))+")")
	}
	if len(more) > 0 {
		s += " (" + strings.Join(more, ", ") + ")"
	}
	return s
}

// runSideLines is the Run view's other half: Activity, the Marshal, its
// steps and requests, and the chat's health.
func runSideLines(v boardVisual, b vm.Board, now time.Time) []pageLine {
	out := []pageLine{v.section("ACTIVITY")}
	if b.ManualAttemptRunning {
		out = append(out, pageLine{text: manualStopKeyHint})
	}
	if len(b.Activity) == 0 {
		out = append(out, v.dimLine("nothing yet"))
	}
	// The six latest: Activity is newest first (flowActivity).
	for _, e := range b.Activity[:min(len(b.Activity), 6)] {
		out = append(out, v.eventLine(e))
	}
	out = append(out, pageLine{}, v.section("MARSHAL"))
	out = append(out, v.marshalLine(b.Marshal))
	if b.Marshal.Doing != "" {
		out = append(out, pageLine{text: "doing  " + b.Marshal.Doing, fill: func(w int) []string {
			return v.labelledWrap("doing", 7, b.Marshal.Doing, w)
		}})
	}
	st := b.Steps
	var steps []string
	if st.Model != "" {
		steps = append(steps, "planning on "+st.Model)
	}
	if st.Quiet > 0 {
		steps = append(steps, v.fg("dim", "quiet "+compactDur(st.Quiet)))
	}
	out = append(out, pageLine{text: joinDot(append([]string{"steps"}, steps...)...), fill: func(w int) []string {
		return v.labelledWrap("steps", 7, strings.Join(steps, " · "), w)
	}})
	for _, s := range st.Items[max(0, len(st.Items)-4):] {
		out = append(out, v.columnLine(clock(s.At), s.Kind, "", s.Text, false))
	}
	if len(b.Requests) > 0 {
		out = append(out, v.dimLine("requests"))
	}
	for _, r := range b.Requests[max(0, len(b.Requests)-4):] {
		ans := r.Answer
		if r.Latency > 0 {
			ans += " in " + compactDur(r.Latency)
		}
		out = append(out, v.columnLine(clock(r.Sent), r.What, "", "→ "+ans, false))
	}
	out = append(out, v.chatLine(b.Chat, now))
	return out
}

func laneAdmissionRowID(e vm.Event) string {
	return fmt.Sprintf("lane-admission:%d:%s", e.At.UnixNano(), e.Text)
}

func laneAdmissionLines(v boardVisual, activity []vm.Event) []pageLine {
	var lines []pageLine
	for _, e := range activity {
		if e.Kind == marshal.CodeLaneAdmission && e.Detail != "" {
			if len(lines) == 0 {
				lines = append(lines, v.section("LANE ADMISSION NOTICES"))
			}
			lines = append(lines, pageLine{id: laneAdmissionRowID(e), text: e.Text})
		}
	}
	return lines
}

// Activity columns: the time (5 cells), two spaces, the kind (8 cells) and
// the text. Below activityColsMin cells a row keeps the " · " chain, so
// the text is not squeezed out.
const (
	activityTimeW   = 5
	activityKindW   = 8
	activityColsMin = 64
)

// eventKindColor is the colour of an Activity kind: only a signal or a
// failure is coloured; the rest is quiet.
func eventKindColor(kind string) string {
	switch kind {
	case "error", "failed", "failure":
		return "failed"
	case "signal", "refused", app.TaskNoticeReviewReturned:
		return "waiting"
	}
	return "dim"
}

func eventKindWords(kind string) string {
	if kind == app.TaskNoticeReviewReturned {
		return "returned"
	}
	if kind == "review_note" {
		return "review note"
	}
	if kind == "chat-order" {
		return "order"
	}
	return kind
}

// eventClock is the time an Activity line shows: a repeated note shows when it
// last happened, so the time moves while its count grows.
func eventClock(e vm.Event) string {
	if e.Count > 1 && !e.Last.IsZero() {
		return clock(e.Last)
	}
	return clock(e.At)
}

// eventText is one Activity line as plain words.
func eventText(e vm.Event) string {
	s := joinDot(eventClock(e), eventKindWords(e.Kind), strings.ReplaceAll(e.Text, "\n", " "))
	if e.Count > 1 {
		s += fmt.Sprintf(" ×%d", e.Count)
	}
	return s
}

// eventWraps reports that an Activity line wraps at the words instead of being
// cut: a Manual attempt's rows, the Marshal's start notes, a draft refusal and
// a drop's answer, whose last words say what happened to the owner's branch.
func eventWraps(e vm.Event) bool {
	return e.Kind == "manual" || e.Kind == "chat-order" || e.Kind == "refused" || e.Kind == app.TaskNoticeReviewReturned || e.Kind == "review_note" || strings.Contains(e.Text, marshalStartActivityPrefix) || strings.HasPrefix(e.Text, draftRefusalPrefix) ||
		strings.Contains(e.Text, " is dropped") || strings.Contains(e.Text, "your branch")
}

// eventLine is one Activity row in columns; a Manual attempt's rows and the
// Marshal's start notes wrap at the words instead of being cut.
func (v boardVisual) eventLine(e vm.Event) pageLine {
	text := e.Text
	if e.Count > 1 {
		text += fmt.Sprintf(" ×%d", e.Count)
	}
	wrap := eventWraps(e)
	l := v.columnLine(eventClock(e), eventKindWords(e.Kind), eventKindColor(e.Kind), text, wrap)
	l.text = eventText(e)
	return l
}

// eventRows is an Activity event as rows for w cells; chain is set when the
// whole screen is too narrow for columns (the home passes its own width).
func (v boardVisual) eventRows(e vm.Event, w int, chain bool) []string {
	text := e.Text
	if e.Count > 1 {
		text += fmt.Sprintf(" ×%d", e.Count)
	}
	wrap := eventWraps(e)
	return v.columnRows(eventClock(e), eventKindWords(e.Kind), eventKindColor(e.Kind), text, wrap, w, chain)
}

// columnLine is time, kind and text as columns: "14:52  note    text". The
// text is cut with an ellipsis, or wrapped under itself when wrap is set.
func (v boardVisual) columnLine(at, kind, color, text string, wrap bool) pageLine {
	return pageLine{text: joinDot(at, kind, text), fillIn: func(w int, narrow bool) []string {
		return v.columnRows(at, kind, color, text, wrap, w, narrow)
	}}
}

// columnRows is columnLine's rows for w cells; chain keeps the " · " chain
// of a pane too narrow for columns.
func (v boardVisual) columnRows(at, kind, color, text string, wrap bool, w int, chain bool) []string {
	if color == "" {
		color = "dim"
	}
	if first, rest, more := strings.Cut(text, "\n"); more {
		// A worker's "- " bullets stay lines of their own under the first.
		rows := v.columnRows(at, kind, color, first, wrap, w, chain)
		indent, room := 2, max(1, w-2)
		if !chain {
			indent = activityTimeW + 2 + max(activityKindW, len(kind)+1)
			room = max(1, w-indent)
		}
		for _, l := range strings.Split(rest, "\n") {
			for _, p := range wrapBoardDetail(l, room) {
				rows = append(rows, strings.Repeat(" ", indent)+p)
			}
		}
		return rows
	}
	if chain {
		if wrap {
			return wrapBoardDetail(joinDot(at, kind, text), w)
		}
		return boundedWrap(joinDot(at, kind, text), w, activityWrapRows)
	}
	kindW := max(activityKindW, len(kind)+1)
	lead := v.fg("dim", PadCell(at, activityTimeW)+"  ") + v.fg(color, PadCell(kind, kindW))
	room := max(1, w-activityTimeW-2-kindW)
	var parts []string
	if wrap {
		parts = wrapBoardDetail(text, room)
	} else {
		// A line too long for one row wraps under itself, up to
		// activityWrapRows rows; only prose past that is cut.
		parts = boundedWrap(text, room, activityWrapRows)
	}
	if len(parts) == 0 {
		parts = []string{""}
	}
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.Repeat(" ", activityTimeW+2+kindW) + p
	}
	out[0] = lead + parts[0]
	return out
}

// labelledWrap is a dim label before a value that wraps under itself (three
// rows at most, the last cut only when even those are not enough).
func (v boardVisual) labelledWrap(label string, width int, value string, w int) []string {
	rows := boundedWrap(StripANSI(value), max(1, w-width), 3)
	out := make([]string, len(rows))
	for i, r := range rows {
		if i == 0 {
			out[i] = v.labelled(label, width, r)
		} else {
			out[i] = strings.Repeat(" ", width) + r
		}
	}
	return out
}

// activityWrapRows is the most rows an Activity line wraps to.
const activityWrapRows = 5

// boundedWrap limits prose to most rows, while keeping commands and check
// details readable at the current width.
func boundedWrap(text string, width, most int) []string {
	parts := wrapBoardDetail(text, width)
	if len(parts) == 0 {
		return []string{""}
	}
	if len(parts) <= most {
		return parts
	}
	return cutKeepingCommand(text, width, most)
}

// cutKeepingCommand gives the command or check at the end of a message
// room to wrap. Extra rows are used only if that detail needs them.
func cutKeepingCommand(s string, width, most int) []string {
	at := boardDetailStart(s)
	if at < 0 {
		return cutBoardRows(wrapBoardDetail(s, width), width, most)
	}
	tail := wrapBoardDetail(s[at:], width)
	head := wrapBoardDetail(s[:at], width)
	room := most - len(tail)
	if room <= 0 || len(head) == 0 {
		return tail
	}
	return append(cutBoardRows(head, width, room), tail...)
}

func boardDetailStart(s string) int {
	command, check := strings.Index(s, "/marshal "), strings.Index(s, "Check: ")
	if command < 0 {
		return check
	}
	if check < 0 {
		return command
	}
	return min(command, check)
}

func cutBoardRows(rows []string, width, most int) []string {
	if len(rows) <= most {
		return rows
	}
	rows[most-1] = Truncate(strings.Join(rows[most-1:], " "), width)
	return rows[:most]
}

func wrapBoardDetail(text string, width int) []string {
	var lines []string
	for _, line := range wrapWords(cleanBoard(text), width) {
		lines = append(lines, wrapMemoryReviewLine(line, width)...)
	}
	return lines
}

// lowLimit is the share of a limit below which its number is drawn as a
// warning.
const lowLimit = 25

// pctTone is the colour of a limit's percent left: waiting when it runs low.
func (v boardVisual) pctTone(s string, pct int) string {
	if pct >= 0 && pct < lowLimit {
		return v.fg("waiting", s)
	}
	return s
}

// marshalItems is the Marshal's identity, context and quota as items.
func (v boardVisual) marshalItems(m vm.Marshal) []string {
	ctx := "context unknown"
	if m.ContextPct >= 0 {
		ctx = fmt.Sprintf("context %d%%", m.ContextPct)
		if m.ContextWindow > 0 {
			ctx += fmt.Sprintf(" (%s/%s)", compactTokens(int64(m.ContextUsed)), compactTokens(int64(m.ContextWindow)))
		}
	}
	var h5, wk string
	if m.Limit5hPct < 0 {
		h5 = "5h unknown"
	} else {
		h5 = "5h " + v.pctTone(fmt.Sprintf("%d%% left", m.Limit5hPct), m.Limit5hPct)
	}
	if m.WeeklyPct < 0 {
		wk = "weekly unknown"
	} else {
		wk = "weekly " + v.pctTone(fmt.Sprintf("%d%% left", m.WeeklyPct), m.WeeklyPct)
	}
	return []string{m.Provider, marshalModelWords(m.Model, m.ModelDefault), m.Effort, ctx, h5, wk}
}

// marshalLine is the Marshal's identity, context and quota.
func (v boardVisual) marshalLine(m vm.Marshal) pageLine {
	if m.Provider == "" {
		return v.dimLine("no Marshal chat yet")
	}
	items := v.marshalItems(m)
	l := v.itemsLine(items...)
	return l
}

// chatLine is the chat's health: bound, stage, answers, restarts and
// rebinds.
func (v boardVisual) chatLine(c vm.Chat, now time.Time) pageLine {
	text := func(items ...string) pageLine {
		var plain []string
		for _, it := range items {
			if it != "" {
				plain = append(plain, it)
			}
		}
		return pageLine{text: strings.Join(plain, " · "), fill: func(w int) []string {
			rows := v.flowItems(items, max(1, w-7))
			for i, r := range rows {
				if i == 0 {
					rows[i] = v.labelled("chat", 7, r)
				} else {
					rows[i] = strings.Repeat(" ", 7) + r
				}
			}
			return rows
		}}
	}
	if c.Stage == "failed" {
		return text(v.fg("failed", v.uniOr("✕", "x")+" chat failed"), c.Error, "Enter on Board to retry")
	}
	bound := v.fg("dim", v.uniOr("○", ".")+" not bound")
	if c.Bound {
		bound = v.fg("done", v.uniOr("●", "*")) + " bound"
	} else if c.Stage == chatCheckingBinding {
		bound = ""
	}
	input := ""
	if c.InputKnown {
		input = "input waiting"
		if c.InputClear {
			input = "input clear"
		}
	}
	rebound := ""
	if !c.ReboundAt.IsZero() {
		rebound = "rebound " + clock(c.ReboundAt)
	}
	quiet := func(s string) string { return v.fg("dim", s) }
	return text(bound, c.Stage, quiet(fmt.Sprintf("%d answered", c.Answered)), quiet(fmt.Sprintf("%d restarts", c.Restarts)), quiet(rebound), quiet(fmt.Sprintf("%d resent", c.Resent)), quiet(input))
}

// inboxPageLines is everything waiting for the owner: the From-you line,
// the decision and paused cards, every queued inbox item, the approvals
// with their age and expiry, and what each waiting task waits for.
func inboxPageLines(v boardVisual, b vm.Board, now time.Time) []pageLine {
	out := []pageLine{v.section("FROM YOU")}
	if b.NowLine.FromYou == "" {
		out = append(out, v.dimLine("nothing"))
	} else if slices.Contains(b.Inbox.Lines, b.NowLine.FromYou) {
		// The queue below already holds this sentence: it is said once.
		out = append(out, v.dimLine("queued below"))
	} else {
		out = append(out, wrapLine(b.NowLine.FromYou))
	}
	if d := b.Decision; d != nil {
		out = append(out, v.itemsLine(v.fg("needs", "decision"), d.Kind, d.Title, d.Summary))
	}
	if p := b.Paused; p != nil {
		resets := ""
		if p.Resets != "" {
			resets = "resets " + p.Resets
		}
		out = append(out, v.itemsLine(v.fg("needs", "paused"), p.Kind, p.Title, resets, p.Cause))
	}
	out = append(out, pageLine{}, v.sectionN("QUEUED", max(b.Inbox.Count, len(b.Inbox.Lines))))
	if len(b.Inbox.Lines) == 0 {
		out = append(out, v.dimLine("nothing waiting"))
	}
	for i, l := range b.Inbox.Lines {
		line := wrapLine(l)
		line.id = fmt.Sprintf("inbox:%d:%s", i, l)
		out = append(out, line)
	}
	if b.Inbox.Next != "" && !slices.Contains(b.Inbox.Lines, b.Inbox.Next) && b.Inbox.Next != b.NowLine.FromYou {
		out = append(out, pageLine{text: "next: " + b.Inbox.Next, fill: func(w int) []string {
			return v.labelledWrap("next", 5, b.Inbox.Next, w)
		}})
	}
	if len(b.Approvals) > 0 {
		out = append(out, pageLine{}, v.sectionN("APPROVALS", len(b.Approvals)))
	}
	for _, a := range b.Approvals {
		age := ""
		if !a.CreatedAt.IsZero() {
			age = "waiting " + compactDur(now.Sub(a.CreatedAt))
		}
		exp := ""
		if !a.ExpiresAt.IsZero() {
			exp = "expires " + a.ExpiresAt.Local().Format("15:04") + " (in " + compactDur(a.ExpiresAt.Sub(now)) + ")"
		}
		var keys []string
		for _, k := range a.Actions {
			keys = append(keys, k.Key+" "+k.Label)
		}
		items := []string{v.strong(a.ID), a.TaskID, v.fg("needs", "awaiting "+a.Awaiting), a.Status, v.fg("dim", age), v.fg("dim", exp), a.Reason, strings.Join(keys, ", ")}
		if a.Waiting != nil {
			items = append(items, waitText(*a.Waiting, now))
		}
		line := v.itemsLine(items...)
		line.id = "approval:" + a.ID
		out = append(out, line)
	}
	var waits []pageLine
	for _, t := range b.Tasks {
		if t.Waiting != nil {
			line := v.itemsLine(v.strong(t.ID) + " " + taskWaitText(*t.Waiting, now))
			line.id = "task:" + t.ID
			waits = append(waits, line)
		}
	}
	if b.Waiting != nil {
		waits = append([]pageLine{v.itemsLine("run waits: " + waitText(*b.Waiting, now))}, waits...)
	}
	if len(waits) > 0 {
		out = append(out, pageLine{}, v.section("WAITING"))
		out = append(out, waits...)
	}
	if b.Decision != nil || b.Paused != nil {
		out = append(out, pageLine{}, v.dimLine("Select one and press o to decide it here, or decide on the Web Board (w)."))
	}
	return out
}

// wrapLine is plain text that wraps at the words under itself.
func wrapLine(s string) pageLine {
	return pageLine{text: s, fill: func(w int) []string {
		parts := wrapWords(cleanBoard(s), w)
		if len(parts) == 0 {
			parts = []string{""}
		}
		return parts
	}}
}

// readyMark is a check's mark and its colour.
func (v boardVisual) readyMark(mark string) (string, string) {
	switch mark {
	case "ok":
		return v.uniOr("✓", "v"), "done"
	case "warn":
		return v.uniOr("▲", "!"), "waiting"
	case "bad":
		return v.uniOr("✕", "x"), "failed"
	}
	return mark, ""
}

// consoleLimitLines uses the Board's account order and the driving window
// chosen by dispatch. The account key is only for joining the readings.
func consoleLimitLines(v boardVisual, b vm.Board, now time.Time) []pageLine {
	var newest time.Time
	for _, a := range b.Accounts {
		if a.ReadAt.After(newest) && !a.ReadAt.After(now) {
			newest = a.ReadAt
		}
	}
	updated := ""
	if !newest.IsZero() {
		updated = "Updated " + hostAgo(now.Sub(newest))
	}
	out := []pageLine{v.itemsLine(v.strong("LIMITS"), v.fg("dim", updated))}
	for _, a := range b.Accounts {
		i := slices.IndexFunc(b.Limits, func(l vm.ProviderLimits) bool {
			return l.Provider == a.Provider && l.Account == a.Account
		})
		if i < 0 {
			continue
		}
		l := b.Limits[i]
		heading := []string{v.strong(a.Provider), cleanBoard(firstSet(a.Plan, "Plan unknown")), cleanBoard(a.Label)}
		if a.Label != "" && a.Label != a.Email {
			heading = append(heading, cleanBoard(a.Email))
		}
		if a.Dispatch && a.Label != "" {
			heading = append(heading, "Dispatch")
		}
		if l.Provider != "agy" {
			heading = append(heading, cleanBoard(l.Model))
		}
		heading = append(heading, consoleLimitState(a, l, now))
		if a.ResetsNext {
			heading = append(heading, v.fg("accent", "Resets next"))
		}
		parts := []pageLine{v.itemsLine(heading...)}
		comparable := 0
		for _, r := range l.Rows {
			if !r.OtherModel && currentLimitFigure(r, now) {
				comparable++
			}
		}
		for _, r := range l.Rows {
			if r.OtherModel && l.Provider != "agy" {
				continue
			}
			mark := comparable >= 2 && r.Drives && !r.OtherModel && a.State != vm.RoomUnknown
			parts = append(parts, consoleWindowLine(v, r, now, mark))
		}
		if a.Provider == "codex" && !a.Stale {
			if credits := vm.ResetCreditsText(a.ResetCredits); credits != "" {
				parts = append(parts, v.dimLine(credits))
			}
		}
		var text []string
		for _, part := range parts {
			text = append(text, part.text)
		}
		out = append(out, pageLine{id: fmt.Sprintf("limit:%d", i), text: strings.Join(text, "\n"), fill: func(w int) []string {
			var rows []string
			for _, part := range parts {
				rows = append(rows, part.fill(w)...)
			}
			return rows
		}})
	}
	if len(out) == 1 {
		out = append(out, v.dimLine("Limits unknown"))
	}
	return append(out, pageLine{})
}

func consoleLimitState(a vm.AccountRoom, l vm.ProviderLimits, now time.Time) string {
	switch {
	case a.State == vm.RoomAvailable:
		return "Has room now"
	case a.State == vm.RoomLimited:
		if !a.ReturnsAt.IsZero() {
			return vm.LimitReached + " · back " + consoleResetTime(a.ReturnsAt, now)
		}
		return vm.LimitReached
	case a.Stale:
		if !a.ReadAt.IsZero() && !a.ReadAt.After(now) {
			return "Unknown: stale, read " + hostAgo(now.Sub(a.ReadAt))
		}
		return "Unknown: stale"
	case l.State == vm.LimitNotSignedIn || l.State == vm.LimitNotChecked:
		return "Unknown: " + string(l.State)
	default:
		return "Unknown: awaiting new reading"
	}
}

func consoleResetTime(at, now time.Time) string {
	return resetClock(at, now) + " (in " + vm.Left(at, now) + ")"
}

func currentLimitFigure(r vm.LimitRow, now time.Time) bool {
	return r.PercentLeft >= 0 && r.PercentLeft <= 100 && !r.NotStarted && (r.ResetsAt.IsZero() || r.ResetsAt.After(now))
}

func consoleWindowLine(v boardVisual, r vm.LimitRow, now time.Time, mark bool) pageLine {
	label := cleanBoard(strings.TrimSpace(r.Family + " " + r.Window))
	switch {
	case r.NotStarted && r.ResetsAt.IsZero() || !r.ResetsAt.IsZero() && !r.ResetsAt.After(now):
		return v.itemsLine(label, "Reset passed", "awaiting new reading")
	case r.NotStarted:
		return v.itemsLine(label, "Not started")
	case !currentLimitFigure(r, now):
		return v.itemsLine(label, "Unknown", cleanBoard(r.Source))
	}
	used := 100 - r.PercentLeft
	parts := []string{fmt.Sprintf("%s %s %d%% used", label, limitBar(used, v.unicode()), used)}
	if !r.ResetsAt.IsZero() && r.ResetsAt.Year() <= 9999 {
		parts = append(parts, "Resets "+consoleResetTime(r.ResetsAt, now))
	}
	if mark {
		parts = append(parts, v.fg("waiting", "Runs out first"))
	}
	return v.itemsLine(parts...)
}

// readyPageLines is the readiness checklist, the providers with their
// limits and caps, and the host.
func readyPageLines(v boardVisual, b vm.Board, now time.Time) []pageLine {
	r := b.Ready
	checked := "providers are checked when a plan first uses them"
	if !r.Checked.IsZero() {
		checked = "checked " + clock(r.Checked)
	}
	tele := "telemetry off"
	if r.TelemetryOn {
		tele = "telemetry on"
	}
	out := []pageLine{v.section("READINESS"), v.itemsLine(fmt.Sprintf("%d/%d ready", r.Ready, r.Total), v.fg("dim", checked), v.fg("dim", tele))}
	labelW := 0
	for _, c := range r.Checks {
		labelW = max(labelW, min(VisibleLen(c.Label), 16))
	}
	for i, c := range r.Checks {
		c := c
		glyph, color := v.readyMark(c.Mark)
		mark := glyph
		if glyph == "" {
			mark = c.Mark
		}
		plain := firstSet(map[string]string{"ok": "✓", "warn": "▲", "bad": "×"}[c.Mark], c.Mark) + " " + joinDot(c.Label, c.Text, c.Tag)
		// Several rows share a label (one Workers row per provider): the
		// position keeps each row's id its own, so one row is selected.
		out = append(out, pageLine{id: checkRowID(i, c), text: plain, fill: func(w int) []string {
			head := v.fg(color, mark) + " " + v.strong(PadCell(c.Label, labelW)) + "  "
			headW := 2 + labelW + 2
			room := max(1, w-headW)
			var rows []string
			for j, p := range wrapWords(joinDot(c.Text), room) {
				if j == 0 {
					p = head + p
				} else {
					p = strings.Repeat(" ", headW) + p
				}
				rows = append(rows, p)
			}
			if len(rows) == 0 {
				rows = []string{head}
			}
			if c.Tag != "" {
				last := rows[len(rows)-1]
				if tag := v.fg("dim", " · "+c.Tag); VisibleLen(last)+VisibleLen(c.Tag)+3 <= w {
					rows[len(rows)-1] = last + tag
				} else {
					rows = append(rows, strings.Repeat(" ", headW)+v.fg("dim", c.Tag))
				}
			}
			return rows
		}})
		if c.Hint != "" {
			hint := c.Hint
			out = append(out, pageLine{text: "    " + hint, fill: func(w int) []string {
				var rows []string
				for _, p := range wrapWords(hint, max(1, w-4)) {
					rows = append(rows, "    "+v.fg("dim", p))
				}
				return rows
			}})
		}
	}
	if len(r.Actions) > 0 {
		var keys []string
		for _, k := range r.Actions {
			keys = append(keys, v.strong(k.Key)+" "+k.Label)
		}
		out = append(out, v.itemsLine(append([]string{v.fg("dim", "actions")}, keys...)...))
	}
	if len(r.Defaults) > 0 {
		out = append(out, pageLine{}, v.section("DEFAULTS"))
		for _, d := range r.Defaults {
			d := d
			out = append(out, pageLine{text: d[0] + ": " + d[1], fill: func(w int) []string {
				return v.labelledWrap(d[0], 14, d[1], w)
			}})
		}
	}
	out = append(out, pageLine{}, v.section("PROVIDERS"))
	if b.Lanes.Limits != "" {
		out = append(out, v.labelItems("caps", strings.Split(strings.TrimPrefix(b.Lanes.Limits, "limit "), " · ")))
	}
	for _, w := range b.Workers {
		left := ""
		if w.LeftPct >= 0 && w.Tag != "at limit" {
			left = v.pctTone(fmt.Sprintf("%d%% left", w.LeftPct), w.LeftPct)
		}
		out = append(out, v.itemsLine(v.strong(w.Provider), w.Tag, w.Detail, left, w.Reason))
	}
	for _, l := range b.Limits {
		var rows []string
		for _, row := range l.Rows {
			if row.OtherModel && l.Provider != "agy" {
				continue
			}
			label := strings.TrimSpace(row.Family + " " + row.Window)
			var text string
			switch {
			case row.PercentLeft >= 0:
				left := float64(row.PercentLeft)
				if row.ExactLeft != nil {
					left = *row.ExactLeft
				}
				text = v.pctTone(limitPercent(left)+" left", row.PercentLeft)
			case label == "" || row.Source == usage.ReasonDisabled:
				text = firstSet(row.Source, "unknown")
			default:
				text = "unknown"
			}
			if row.NotStarted {
				text += " · not started"
			} else if !row.ResetsAt.IsZero() {
				text += " resets " + readinessResetClock(row.ResetsAt, now)
			}
			rows = append(rows, strings.TrimSpace(label+" "+text))
		}
		who := l.Provider
		if account := cleanBoard(accountLine(l.Provider, firstSet(l.Label, l.Account), l.Plan, l.Email)); account != "" {
			who += " " + account
		}
		model := l.Model
		if l.Provider == "agy" {
			model = "" // The rows cover every group on the account.
		}
		heading := []string{"", strings.Trim(who+" "+model, " "), string(l.State), l.Reason}
		if l.Provider == "codex" && l.Stale {
			heading = append(heading, v.fg("dim", "stale"))
		}
		if l.Provider == "agy" && len(rows) > 1 {
			// Several families and dates won't fit side by side on a terminal row.
			out = append(out, v.labelItems("limits", heading[1:]))
			for _, row := range rows {
				row := row
				out = append(out, pageLine{text: "    " + StripANSI(row), fill: func(w int) []string { return []string{"   " + Truncate(row, max(1, w-4))} }})
			}
		} else {
			out = append(out, v.labelItems("limits", append(heading[1:], rows...)))
		}
	}
	out = append(out, pageLine{}, v.section("HOST"), v.itemsLine(strings.Split(hostText(b.System), " · ")...))
	return out
}

func readinessResetClock(at, now time.Time) string {
	if until := at.Sub(now); until >= 0 && until < 24*time.Hour {
		return at.In(now.Location()).Format("15:04")
	}
	return providerUntil(at, now)
}

// hostText shows the host's state and points to the Host and MCP palette
// actions and the update install command.
func hostText(s vm.System) string {
	temp := "temp n/a"
	if s.TempC >= 0 {
		temp = fmt.Sprintf("%d°C", s.TempC)
	}
	parts := []string{fmt.Sprintf("cpu %s · memory %s · disk %s · %s (Ctrl+K, Host)", hostPercent(s.CPUPct), hostPercent(s.MemPct), hostPercent(s.DiskPct), temp)}
	if s.ThermalGuard {
		g := "thermal guard"
		if s.ThermalCap > 0 {
			g += fmt.Sprintf(" caps lanes at %d", s.ThermalCap)
		}
		parts = append(parts, g)
	}
	if s.LowDisk {
		parts = append(parts, "low disk")
	}
	if s.UpdateAvailable != "" {
		parts = append(parts, "update "+s.UpdateAvailable+" (/update install)")
	}
	if s.MCPFailed {
		parts = append(parts, "MCP failed (Ctrl+K, MCP)")
	}
	return strings.Join(parts, " · ")
}

func hostPercent(pct int) string {
	if pct < 0 {
		return "n/a"
	}
	return fmt.Sprintf("%d%%", pct)
}

// hostAbnormal summarizes host and MCP warnings when they need attention.
func hostAbnormal(s vm.System) string {
	if s.Notice == "" && !s.ThermalGuard && !s.LowDisk && !s.MCPFailed {
		return ""
	}
	notice := strings.TrimPrefix(s.Notice, "host: ")
	parts := []string{notice}
	if s.ThermalGuard && !strings.Contains(notice, "thermal") {
		parts = append(parts, "thermal guard")
	}
	if s.ThermalCap > 0 {
		parts = append(parts, fmt.Sprintf("lanes capped at %d", s.ThermalCap))
	}
	if s.LowDisk && !strings.Contains(notice, "disk") {
		parts = append(parts, "low disk "+hostPercent(s.DiskPct))
	}
	if s.MCPFailed {
		parts = append(parts, "MCP failed (Ctrl+K, MCP)")
	}
	return joinDot(append(parts, "Ctrl+K, Host")...)
}

// homeWork reports live workers and tasks waiting to run.
func homeWork(b vm.Board) string {
	s := b.Top.WorkCounts()
	if b.Plan.Waiting > 0 {
		s += fmt.Sprintf(" · %d waiting", b.Plan.Waiting)
	}
	return s
}

// homeCompact is up to the items that fit in room cells, then "+N more",
// joined by sep.
func homeCompact(items []string, room int, sep string) string {
	s := ""
	for i, it := range items {
		next := it
		if s != "" {
			next = s + sep + it
		}
		rest := ""
		if left := len(items) - i - 1; left > 0 {
			rest = fmt.Sprintf("%s+%d more", sep, left)
		}
		if s != "" && VisibleLen(next+rest) > room {
			return s + fmt.Sprintf("%s+%d more", sep, len(items)-i)
		}
		s = next
	}
	return s
}

// homeLanes is the home's compact lane line.
func homeLanes(b vm.Board) []string {
	var out []string
	for _, l := range b.Lanes.Items {
		// The task's id only ("T03", "review T02"): the Run view has its title.
		task := strings.Fields(l.Task)
		if len(task) > 2 || len(task) == 2 && task[0] != "review" {
			task = task[:1+min(1, len(task)-1)*boolInt(task[0] == "review")]
		}
		s := strings.Join(append(append([]string{l.Name}, task...), strings.Fields(compactDur(l.Elapsed))...), " ")
		if l.Stale {
			s += " STALE"
		}
		out = append(out, s)
	}
	return out
}

// homeTaskTitleCells is how many cells of a task's title the home row shows.
const homeTaskTitleCells = 28

// homeTasks is the home's compact task line: tasks not merged yet, each
// with its state mark and word.
func (v boardVisual) homeTasks(b vm.Board) []string {
	var out []string
	for _, t := range b.Tasks {
		if t.State == "merged" {
			continue
		}
		st, word, extra := taskState(t)
		color := taskColor(st)
		mark := st
		if st == "cancelled" {
			mark = model.TaskParked
		}
		s := v.fg(color, v.glyph(mark)) + " " + v.strong(t.ID)
		if title := strings.Join(strings.Fields(cleanBoard(strings.ReplaceAll(firstLine(t.Title), "`", ""))), " "); title != "" {
			// What the task is, cleaned of control characters and bounded so
			// the row keeps its state word.
			s += " " + v.fg("dim", Truncate(title, homeTaskTitleCells))
		}
		s += "  " + v.fg(color, word)
		if extra != "" {
			s += " " + v.fg("waiting", v.uniOr("▲", "^")+" "+extra)
		}
		if t.Note == doesNotCompileWord || t.Note == checkFailedWord || t.Note == checkNotRunWord {
			// The word says it whole: no "(owner)" after it.
		} else if t.Waiting != nil {
			s += " " + v.fg("dim", "("+firstSet(t.Waiting.Code, t.Waiting.Label)+")")
		} else if t.Note != "" && st != model.TaskQueued && st != "needs" && extra == "" {
			s += " " + v.fg("dim", "("+t.Note+")")
		}
		if who := t.WriterWords(); who != "" {
			// Who works on it: the worker's CLI, model and effort.
			s += v.fg("dim", " · by "+who)
		}
		if t.Provider != "" {
			s += v.fg("dim", " · "+t.Provider)
		}
		out = append(out, s)
	}
	return out
}

// homeMarshal is the home's Marshal line: who it is, its context and its
// quota left, in short; a quota under a quarter is drawn as a warning.
func (v boardVisual) homeMarshal(m vm.Marshal) string {
	ctx := ""
	if m.ContextPct >= 0 {
		ctx = fmt.Sprintf("context %d%%", m.ContextPct)
	}
	quota := func(w string, p int) string {
		if p < 0 {
			return ""
		}
		prefix := ""
		if m.LimitsStale {
			prefix = "~"
		}
		return w + " " + v.pctTone(fmt.Sprintf("%s%d%% left", prefix, p), p)
	}
	model := marshalModelWords(m.Model, m.ModelDefault)
	return v.joinItems(nonEmpty(strings.Join(nonEmpty(m.Provider, model, m.Effort), " "), ctx, quota("5h", m.Limit5hPct), quota("weekly", m.WeeklyPct)))
}

// nonEmpty is the parts that are not blank.
func nonEmpty(parts ...string) []string {
	var out []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return out
}

// homeActivityRows is the most rows the home's Activity line wraps to.
const homeActivityRows = 3

// homeActivity is the Activity row of the home: the latest event, in
// columns when the row is wide enough, else as a " · " chain. The Marshal's
// start note, and any line too long for one row, wraps at the words under
// itself.
func (v boardVisual) homeActivity(e vm.Event, cols int) []string {
	rows := v.eventRows(e, max(1, cols-12), cols < activityColsMin)
	if len(rows) == 1 && cols >= activityColsMin {
		// A line too long for the row (a provider's failure reason, a moved
		// review) wraps under itself instead of being cut: up to
		// homeActivityRows rows, the last one cut only when even those are
		// not enough.
		text := e.Text
		if e.Count > 1 {
			text += fmt.Sprintf(" ×%d", e.Count)
		}
		if wrapped := v.columnRows(eventClock(e), eventKindWords(e.Kind), eventKindColor(e.Kind), text, true, max(1, cols-12), false); len(wrapped) > 1 {
			if boardDetailStart(text) < 0 {
				wrapped = cutBoardRows(wrapped, max(1, cols-12), homeActivityRows)
			}
			rows = wrapped
		}
	}
	// A worker's bullets are separate rows, but never more than the first
	// line's wrap and its few bullets.
	if boardDetailStart(e.Text) < 0 {
		rows = cutBoardRows(rows, max(1, cols-12), homeActivityRows+noteActivityBullets)
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		if i == 0 {
			out[i] = v.fg("dim", homeHead("Activity")) + r
		} else {
			out[i] = strings.Repeat(" ", 12) + r
		}
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func firstTime(ts ...time.Time) time.Time {
	for _, t := range ts {
		if !t.IsZero() {
			return t
		}
	}
	return time.Now()
}

func clock(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("15:04")
}

// compactDur is "12s", "4m", "1h05m", "" for none.
func compactDur(d time.Duration) string {
	switch {
	case d <= 0:
		return ""
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return fmt.Sprintf("%dh%02dm", int(d/time.Hour), int(d%time.Hour/time.Minute))
}

// compactTokens is "820", "34k", "1.2M".
func compactTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprint(n)
}

// sparkline is the throughput as bars, ASCII ones without Unicode.
func sparkline(xs []int, unicode bool) string {
	if len(xs) == 0 {
		return ""
	}
	bars := []rune("▁▂▃▄▅▆▇█")
	if !unicode {
		bars = []rune("_.-=+*#@")
	}
	top := slices.Max(xs)
	var sb strings.Builder
	for _, x := range xs {
		i := 0
		if top > 0 {
			i = min(7, max(0, x*7/top))
		}
		sb.WriteRune(bars[i])
	}
	return sb.String()
}

// checkRowID is a readiness row's page id: its position and label.
func checkRowID(i int, c vm.Check) string {
	return fmt.Sprintf("check:%d:%s", i, c.Label)
}

// handleHomePageKey is a key while a page is open: Esc and 1 go back to the
// home, j k and the arrows move the selection, PgUp PgDn a page, and r i c
// switch pages. Enter shows the selected row in full and never opens the
// chat from a page; v on the Readiness page says providers are checked when
// a plan first uses them. Any other key goes on to the home's keys.
func (w *Workspace) handleHomePageKey(event KeyEvent) bool {
	ui := &w.boardUI
	if ui.homePage == "" {
		return false
	}
	st := &ui.homePageState
	move := func(n int) {
		if len(st.ids) == 0 {
			st.scroll = max(0, st.scroll+n)
			return
		}
		st.selIdx = min(max(st.selIdx+n, 0), len(st.ids)-1)
		st.sel = st.ids[st.selIdx]
	}
	switch {
	case event.Type == KeyEsc, event.Type == KeyRune && event.Rune == '1':
		ui.homePage = ""
	case event.Type == KeyDown, event.Type == KeyRune && event.Rune == 'j':
		move(1)
	case event.Type == KeyUp, event.Type == KeyRune && event.Rune == 'k':
		move(-1)
	case event.Type == KeyPgDn:
		move(max(1, st.room))
	case event.Type == KeyPgUp:
		move(-max(1, st.room))
	case event.Type == KeyEnter:
		w.enterPageRow(ui.homePage, st.sel)
	case event.Type == KeyRune && event.Rune == 'v' && ui.homePage == homePageReady:
		w.checkReadinessRow(st.sel)
	default:
		return false
	}
	return true
}

// enterPageRow is Enter on a page: the selected row in full, as an answer
// the owner closes with Esc. Before, Enter on a page opened the Marshal chat
// with nothing on the page changing, so the next key was typed into the
// chat unseen.
func (w *Workspace) enterPageRow(page, sel string) {
	if worker, lane := strings.CutPrefix(sel, "lane:"); lane && w.openLane(worker) {
		return
	}
	b := w.boardV2()
	if page == homePageRun {
		b = terminalWorkerRates(b, w.palette)
	}
	if text := pageRowDetails(b, sel, time.Now()); text != "" {
		w.boardUI.taskDropCard, w.boardUI.taskDropTarget = "", ""
		if kind, id, _ := strings.Cut(sel, ":"); kind == "task" {
			var attempts []marshal.ManualAttempt
			if i := slices.IndexFunc(b.Tasks, func(t vm.Task) bool { return t.ID == id }); i >= 0 {
				attempts = b.Tasks[i].ManualAttempts
			}
			if d, ok := w.taskDetailFor(id, attempts); ok {
				text += "\n" + strings.Join(d.lines(time.Now()), "\n")
				w.boardUI.taskDropTarget = d.dropTarget
				w.boardUI.taskDropCard = cardWithoutBackticks(text)
			}
			text = cardWithoutBackticks(text)
		}
		w.setOutput(text, false)
		return
	}
	if page == homePageRun || page == homePageInbox {
		w.setOutput("Enter: no row is selected here; j k select one. Esc goes home, where Enter opens the Marshal chat.", true)
		return
	}
	w.setOutput("Enter: nothing to open here. Esc goes home, where Enter opens the Marshal chat.", true)
}

// pageRowDetails is the selected row of a page in full, "" when sel names
// nothing the board holds.
func pageRowDetails(b vm.Board, sel string, now time.Time) string {
	kind, id, _ := strings.Cut(sel, ":")
	var lines []string
	switch kind {
	case "limit":
		for _, row := range consoleLimitLines(boardVisual{}, b, now) {
			if row.id == sel {
				return row.text
			}
		}
		return ""
	case "lane-admission":
		for _, e := range b.Activity {
			if e.Kind == marshal.CodeLaneAdmission && laneAdmissionRowID(e) == sel {
				return e.Text + "\n\n" + e.Detail
			}
		}
		return ""
	case "earlier-run":
		i := slices.IndexFunc(b.EarlierRuns, func(run vm.RunTasks) bool { return run.ID == id })
		if i < 0 {
			return ""
		}
		run := b.EarlierRuns[i]
		lines = append(lines, ownerWords("Earlier run "+run.ID))
		for _, task := range run.Tasks {
			lines = append(lines, joinDot(task.ID, task.State, task.Title))
			if task.ReviewWait != nil {
				lines = append(lines, task.ReviewWait.Description)
				task.ID = run.ID + "/" + task.ID
				lines = append(lines, reviewWaitOptions(task)...)
			}
		}
	case "task":
		i := slices.IndexFunc(b.Tasks, func(t vm.Task) bool { return t.ID == id })
		if i < 0 {
			return ""
		}
		t := b.Tasks[i]
		broken := t.State == "waiting" && (t.Note == doesNotCompileWord || t.Note == checkFailedWord || t.Note == checkNotRunWord)
		if broken {
			// The list's own words: it does not compile (or its check
			// failed), so it is not waiting, not in review and not built.
			lines = append(lines, "Task "+joinDot(terminalTaskID(t.ID), t.Note))
		} else {
			lines = append(lines, "Task "+joinDot(terminalTaskID(t.ID), t.State))
		}
		if t.Title != "" {
			lines = append(lines, t.Title)
		}
		if broken {
			if t.Writer != "" {
				lines = append(lines, "by "+t.WriterWords())
			}
		} else if people := taskPeople(t); people != "" {
			lines = append(lines, people)
		}
		if t.Files != "" {
			lines = append(lines, "files: "+t.Files)
		}
		switch {
		case t.Waiting != nil:
			lines = append(lines, taskWaitText(*t.Waiting, now))
		case t.Note != "" && !broken:
			lines = append(lines, t.Note)
		}
		if t.Provider != "" {
			lines = append(lines, t.Provider)
		}
		if t.ReviewQueued {
			lines = append(lines, marshal.ManualReviewQueued)
		}
		if t.ReviewWait != nil {
			if t.ReviewWait.Historical {
				lines = append(lines, t.ReviewWait.Description)
			}
			lines = append(lines, reviewWaitOptions(t)...)
		}
	case "lane":
		i := slices.IndexFunc(b.Lanes.Items, func(l vm.Lane) bool { return l.Name == id })
		if i < 0 {
			return ""
		}
		lines = append(lines, "Worker "+laneText(boardVisual{}, b.Lanes.Items[i], now))
	case "approval":
		i := slices.IndexFunc(b.Approvals, func(a vm.Approval) bool { return a.ID == id })
		if i < 0 {
			return ""
		}
		a := b.Approvals[i]
		lines = append(lines, "Approval "+joinDot(a.ID, a.TaskID, "awaiting "+a.Awaiting, a.Status), a.Reason, "o decides it here, or w on the Web Board.")
	case "check":
		c, ok := readinessCheck(b, sel)
		if !ok {
			return ""
		}
		lines = append(lines, joinDot(c.Label, c.Text, c.Tag))
		if c.Hint != "" {
			lines = append(lines, c.Hint)
		}
	default:
		return ""
	}
	lines = slices.DeleteFunc(lines, func(s string) bool { return strings.TrimSpace(s) == "" })
	return strings.Join(lines, "\n")
}

// readinessCheck is the readiness row sel selects.
func readinessCheck(b vm.Board, sel string) (vm.Check, bool) {
	for i, c := range b.Ready.Checks {
		if checkRowID(i, c) == sel {
			return c, true
		}
	}
	return vm.Check{}, false
}

// readinessProvider is the provider the selected readiness row names to
// check, "" when the row names none. No readiness row offers a check any
// more: MARSHAL checks a provider the first time a plan uses it.
func readinessProvider(b vm.Board, sel string) string {
	c, ok := readinessCheck(b, sel)
	if !ok || c.Tag != "check" {
		return ""
	}
	provider, _, _ := strings.Cut(strings.TrimSpace(c.Text), " ")
	if !slices.Contains(v2ProviderOrder, provider) {
		return ""
	}
	return provider
}

// checkReadinessRow is v on the Readiness page. The page offers no check by
// key: a provider is checked when a plan first uses it, and the typed
// /provider check <name> checks one now (it runs the same check).
func (w *Workspace) checkReadinessRow(sel string) {
	w.setOutput("Providers are checked when a plan first uses them. To check one now, type /provider check <name>.", false)
}

// openHomePage opens page over the home, or the home again when it is
// open already. A new page starts at its top.
func (w *Workspace) openHomePage(page string) {
	ui := &w.boardUI
	if ui.homePage == page {
		ui.homePage = ""
		return
	}
	w.dropDecisionFocus()
	ui.homePage = page
	ui.homePageState = pageState{consoleLimits: page == homePageReady && w.palette != nil && w.palette.consoleStatus != nil}
	if page == homePageRun {
		ui.homePageState.runPalette = w.palette
	}
}

// homePageKey is the page a home key opens, "" for none.
func homePageKey(r rune) string {
	switch r {
	case 'r':
		return homePageRun
	case 'i':
		return homePageInbox
	case 'c':
		return homePageReady
	}
	return ""
}
