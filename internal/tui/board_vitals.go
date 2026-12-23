package tui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/hostwatch"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/model"
	"github.com/Zen1th53/marshal/internal/usage"
)

// boardWithLiveReviews supplies the same run projection to the terminal top
// bar and the Board, including which Manual reviews are actually running.
func (w *Workspace) boardWithLiveReviews(p *MarshalPanel) model.Board {
	if p == nil {
		return model.Board{}
	}
	b := p.Board
	b.ManualReviewing, b.ManualReviewCount = w.runningManualReviews(p)
	b.CheckFailed = nil
	for _, t := range manualCheckFailedTasks(p.run) {
		if b.CheckFailed == nil {
			b.CheckFailed = map[string]bool{}
		}
		b.CheckFailed[t.PlanTaskID] = true
	}
	if b.Run.State == marshal.Merging && !w.mergeRunning(p, p.run, boardNow()) {
		// The record keeps "merging" after a merge has ended (settleRunState).
		b.Run.State = marshal.Dispatching
	}
	return b
}

// boardWorkCounts is the common source for the vitals, Board header and Run view.
func boardWorkCounts(b model.Board) vm.TopBar {
	var counts vm.TopBar
	for _, lane := range b.Lanes {
		if liveLane(lane) {
			counts.Workers++
		}
	}
	counts.Reviewing = max(len(b.ManualReviewing), b.ManualReviewCount)
	for _, task := range b.Tasks {
		if b.Run.PauseCode == marshal.CodePlanCheckFix && b.Run.PauseTask == task.ID {
			continue
		}
		if task.State == model.TaskReview && b.ManualReviewing == nil {
			counts.Reviewing++
		} else if (task.State == model.TaskReview || task.State == model.TaskAccepted) && b.ManualReviewing != nil && !b.ManualReviewing[task.ID] {
			// Manual: built, no review running, waiting for the owner (the
			// same set countBoardTasks calls the owner's). A task whose check
			// failed is counted apart.
			if b.CheckFailed[task.ID] {
				counts.Failed++
			} else {
				counts.Built++
			}
		}
	}
	return counts
}

// vitalsData is what the vitals row paints, gathered off the paint path.
type vitalsData struct {
	quotas    []usage.Quota // last reading; nil before the first
	read      bool
	installed map[string]bool // nil until loadFirstUse has run
	models    v2MarshalIn
}

// liveLanes is the number of lanes doing work: the run's own count when it
// reports one, otherwise the lanes that are neither idle nor parked. The
// header and the vitals row show the same figure.
func (v boardVisual) liveLanes() int {
	if v.board.Run.ActiveLanes > 0 {
		return v.board.Run.ActiveLanes
	}
	n := 0
	for _, l := range v.board.Lanes {
		if l.State != model.LaneIdle && l.State != model.LaneParked && l.State != model.LaneLost {
			n++
		}
	}
	return n
}

// vitalsLeft is one provider's piece of the vitals row's left block. state is
// 0 full, 1 without the reset, 2 short (glyph and percent), 3 dropped;
// unavail groups the unavailable and not-read parts, which give way before
// the known ones and have no reset to drop (mid is full).
type vitalsLeft struct {
	id               string // "limit:<provider>"
	full, mid, short string
	unavail          bool
	state            int
}

// text is the part as its state paints it, "" once dropped.
func (p vitalsLeft) text() string {
	switch p.state {
	case 0:
		return p.full
	case 1:
		return p.mid
	case 2:
		return p.short
	}
	return ""
}

var compactLimitReason = strings.NewReplacer("limits not reported", "no limits", " to Claude", "", "OpenCode ", "", "limit read", "read", "limits reported", "report")

// vitalsQuota is the display reading shared by the vitals row and launch picker.
func (v boardVisual) vitalsQuota(provider string) (usage.Quota, bool) {
	q, found := quotaForDisplay(v.vitals.quotas, provider, v.now)
	if found && provider == "codex" {
		// Signed out is the reason that its limits cannot be read.
		q = quotaAfterCodexAuth(q, v.vitals.models.Checks[provider], v.now)
	}
	return providerRowQuota(q, v.vitals.models.providerRowModel(provider)), found
}

func vitalsLimit(q usage.Quota, now time.Time) (usage.Window, bool) {
	win, known := tightestLimit(q, now)
	return win, known && (win.LeftPercent != 0 || win.ResetsAt.After(now))
}

// vitalsLine paints the vitals row w cells wide and where each part landed:
// "limit:<provider>", "host", "lanes".
func (v boardVisual) vitalsLine(w int) (string, []headerSpan) {
	sep := v.fg("dim", " · ")
	ellip, degC := "…", "°C"
	if !v.unicode() {
		ellip, degC = ".", "C"
	}

	// Left block: each installed, profiled or read provider's glyph and usage.
	var left []vitalsLeft
	for _, p := range []string{"claude", "codex", "agy", "opencode"} {
		q, found := v.vitalsQuota(p)
		win, known := vitalsLimit(q, v.now)
		if !v.vitals.installed[p] && v.health[p] == "" && !known {
			continue
		}
		glyphColor := providerStateColour[v.health[p]]
		if glyphColor == "" {
			glyphColor = "dim"
		}
		mk := v.mark(p, glyphColor)
		account := ""
		if label := codexAccountName(q.Label); label != "" && severalAccounts(v.vitals.quotas, p) {
			account = " " + label
		}
		compact := mk + v.fg("dim", strings.TrimSpace(account))
		if account != "" {
			compact += " "
		}
		switch {
		case !found || q.Reason == usage.CheckingLimits:
			short := "checking" + ellip
			full := mk + v.fg("dim", p+account+" "+short)
			left = append(left, vitalsLeft{"limit:" + p, full, full, compact + v.fg("dim", short), true, 0})
		case !known && found && len(q.Offer) > 0 && q.Reason != usage.ReasonDisabled:
			text, short, colour := offerText(q)
			if colour == "" {
				colour = "dim"
			}
			full := mk + v.fg("dim", p+account) + " " + v.fg(colour, text)
			left = append(left, vitalsLeft{"limit:" + p, full, full, compact + v.fg(colour, short), false, 0})
		case !known:
			label := q.UnknownLabel()
			short := compactLimitReason.Replace(label)
			if label == "limit read failed" {
				// Say which provider's limits could not be read.
				label = p + " " + label
				short = p + " limit read failed"
			}
			full := mk + v.fg("dim", label+account)
			if q.Err != "" {
				full += v.fg("dim", " · "+cleanBoard(q.Err))
			}
			left = append(left, vitalsLeft{"limit:" + p, full, full, compact + v.fg("dim", short), true, 0})
		default:
			fig, pct, _ := limitFigure(q, v.now)
			bar := limitBar(pct, v.unicode())
			figColor := limitColour(pct)
			barColor := figColor
			var details []string
			age := limitAge(q, v.now)
			if age != "" {
				details = append(details, age)
			}
			badge := ""
			if quotaStale(q, v.now) {
				figColor, barColor = "dim", "dim"
				badge = v.fg("dim", " · Stale")
			}
			if q.Err != "" {
				details = append(details, cleanBoard(q.Err))
			}
			suffix := badge
			if len(details) > 0 {
				suffix += v.fg("dim", " · "+strings.Join(details, " · "))
			}
			name := p
			if plan := cleanBoard(q.Plan); plan != "" {
				name += " " + plan
			}
			name += account
			label := cleanBoard(windowName(win.Label))
			full := mk + v.fg("dim", name) + " " + v.fg(barColor, bar) + " " + v.fg(figColor, label+" "+fig)
			for _, other := range additionalLimitWindows(q, win, v.now) {
				text := cleanBoard(windowName(other.Label)) + " " + limitPercent(other.LeftPercent) + " left"
				if q.WindowNotStarted(other, v.now) {
					text += " · not started"
				}
				full += v.fg("dim", " / "+text)
			}
			full += suffix
			// The narrower forms keep the "left" label: the reset goes
			// first, then the name and the bar, so a narrow row still says
			// which quantity it shows.
			shortFig, _, _ := strings.Cut(fig, " ·")
			mid := mk + v.fg("dim", name) + " " + v.fg(figColor, label+" "+shortFig) + badge
			short := compact + v.fg(figColor, label+" "+shortFig) + badge
			left = append(left, vitalsLeft{"limit:" + p, full, mid, short, false, 0})
		}
	}

	// Right block: cpu, temperature, ram, disk and the running count.
	var cpuTxt, tempTxt, ramTxt, diskTxt string
	tempKnown, tempGuard, diskLow, ramHigh := false, false, false, false
	if v.host != nil {
		cpuTxt = v.fg("dim", "cpu n/a")
		if pct, ok := v.host.cpuBusy(); ok {
			col := ""
			switch {
			case pct >= 90:
				col = "failed"
			case pct >= 70:
				col = "waiting"
			}
			cpuTxt = v.fg("dim", "cpu ") + v.fg(col, fmt.Sprintf("%.0f%%", pct))
		}
		c := v.host.chip()
		if c.TempKnown {
			tempKnown = true
			tempTxt = v.fg(tempColor(c.Temp), fmt.Sprintf("%.0f%s", c.Temp, degC))
			if c.Guard {
				tempGuard = true
				tempTxt += " " + v.fg("failed", "GUARD")
			}
		}
		ramTxt = v.fg("dim", "ram n/a")
		if last, ok := v.host.memorySample(); ok {
			pct := math.Round(float64(last.MemTotalBytes-last.MemAvailableBytes) / float64(last.MemTotalBytes) * 100)
			col := ""
			low := hostwatch.DefaultPolicy().MemoryLow(last.MemTotalBytes, last.MemAvailableBytes)
			switch {
			case low:
				col = "failed"
			case pct >= 80:
				col = "waiting"
			}
			ramHigh = low || pct >= 80
			ramTxt = v.fg("dim", "ram ") + v.fg(col, fmt.Sprintf("%.0f%%", pct))
		}
		diskPct := -1
		if c.DiskKnown {
			diskPct, diskLow = c.DiskPct, c.LowDisk
		}
		col := "dim"
		if diskLow {
			col = "waiting"
		}
		diskTxt = v.fg(col, "disk "+hostPercent(diskPct))
	}
	work := v.fg("dim", boardWorkCounts(v.board).WorkCounts())

	// rseg is one right-block segment with the span group it belongs to.
	type rseg struct {
		group string // "host" or "lanes"
		text  string
	}
	dropRam, dropDisk, dropTemp := false, false, false
	rightSegs := func() []rseg {
		var out []rseg
		if v.host != nil {
			out = append(out, rseg{"host", cpuTxt})
			if tempKnown && !dropTemp {
				out = append(out, rseg{"host", tempTxt})
			}
			if !dropRam {
				out = append(out, rseg{"host", ramTxt})
			}
			if !dropDisk {
				out = append(out, rseg{"host", diskTxt})
			}
		}
		return append(out, rseg{"lanes", work})
	}

	joinLeft := func() string {
		var parts []string
		for _, p := range left {
			if t := p.text(); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, sep)
	}
	joinRight := func() string {
		segs := rightSegs()
		texts := make([]string, len(segs))
		for i, s := range segs {
			texts[i] = s.text
		}
		return strings.Join(texts, sep)
	}
	fits := func() bool {
		ll, rl := VisibleLen(joinLeft()), VisibleLen(joinRight())
		if ll == 0 {
			return 2+rl <= w
		}
		return 1+ll+2+rl+1 <= w
	}
	// reduce applies one give-way step, most-expendable first; it returns
	// false when nothing else can give way (the line is then cut to w).
	// The order is the rule a narrow terminal follows (100 columns keeps
	// every limit): unavailable names, then each known limit's reset, the
	// temperature, each known limit's name and bar, the unavailable parts,
	// the disk (kept while low), the ram (kept from 80%
	// used), and last the known limits right to left, the first always kept.
	shift := func(unavail bool, from, to int) bool {
		for i := len(left) - 1; i >= 0; i-- {
			if left[i].unavail == unavail && left[i].state >= from && left[i].state < to {
				left[i].state = to
				return true
			}
		}
		return false
	}
	// The unavailable parts give way together, so every provider whose
	// limit cannot be read reads the same at any width.
	shiftAll := func(from, to int) bool {
		moved := false
		for i := range left {
			if left[i].unavail && left[i].state >= from && left[i].state < to {
				left[i].state, moved = to, true
			}
		}
		return moved
	}
	reduce := func() bool {
		if shiftAll(0, 2) || shift(false, 0, 1) { // 1-2. unavailable names, resets
			return true
		}
		if tempKnown && !dropTemp && !tempGuard { // 3. temperature, unless GUARD
			dropTemp = true
			return true
		}
		if shift(false, 1, 2) || shiftAll(2, 3) { // 4-5. bars, unavailable parts
			return true
		}
		if v.host != nil && !dropDisk && !diskLow { // 6. disk, unless low
			dropDisk = true
			return true
		}
		if v.host != nil && !dropRam && !ramHigh { // 7. ram, unless high
			dropRam = true
			return true
		}
		kept := 0 // 8. drop known right to left, keeping the first
		for _, p := range left {
			if p.state != 3 {
				kept++
			}
		}
		if kept > 1 {
			for i := len(left) - 1; i >= 0; i-- {
				if !left[i].unavail && left[i].state != 3 {
					left[i].state = 3
					return true
				}
			}
		}
		return false
	}
	for !fits() && reduce() {
	}
	// A wide part that gave way last can leave more room than was missing:
	// what still fits comes back, the most telling first.
	giveBack := func(set, undo func()) {
		if set(); !fits() {
			undo()
		}
	}
	grow := func(unavail bool, from, to int) {
		for i := range left {
			if p := &left[i]; p.unavail == unavail && p.state == from {
				giveBack(func() { p.state = to }, func() { p.state = from })
			}
		}
	}
	growAll := func(from, to int) {
		before := slices.Clone(left)
		giveBack(func() {
			for i := range left {
				if left[i].unavail && left[i].state == from {
					left[i].state = to
				}
			}
		}, func() { copy(left, before) })
	}
	grow(false, 3, 2)
	for _, dropped := range []*bool{&dropRam, &dropDisk} {
		if *dropped {
			giveBack(func() { *dropped = false }, func() { *dropped = true })
		}
	}
	growAll(3, 2)
	grow(false, 2, 1)
	if dropTemp {
		giveBack(func() { dropTemp = false }, func() { dropTemp = true })
	}
	grow(false, 1, 0)
	growAll(2, 0)

	leftStr := joinLeft()
	segs := rightSegs()
	rightStr := joinRight()
	ll, rl := VisibleLen(leftStr), VisibleLen(rightStr)
	rx := w - 1 - rl

	// Assemble: one leading space, the left block, the gap, the right block
	// flush right, one trailing space. The gap is at least two cells.
	var line string
	if ll == 0 {
		line = strings.Repeat(" ", max(0, rx)) + rightStr + " "
	} else {
		gap := max(2, w-2-ll-rl)
		line = " " + leftStr + strings.Repeat(" ", gap) + rightStr + " "
	}

	var spans []headerSpan
	x := 1
	first := true
	for _, p := range left {
		t := p.text()
		if t == "" {
			continue
		}
		if !first {
			x += VisibleLen(sep)
		}
		first = false
		n := VisibleLen(t)
		spans = append(spans, headerSpan{p.id, x, x + n})
		x += n
	}
	hostX0, hostX1 := -1, -1
	sx := rx
	for i, s := range segs {
		if i > 0 {
			sx += VisibleLen(sep)
		}
		n := VisibleLen(s.text)
		if s.group == "host" {
			if hostX0 < 0 {
				hostX0 = sx
			}
			hostX1 = sx + n
		} else {
			spans = append(spans, headerSpan{"lanes", sx, sx + n})
		}
		sx += n
	}
	if hostX0 >= 0 {
		spans = append(spans, headerSpan{"host", hostX0, hostX1})
	}
	return PadCell(line, w), spans
}
