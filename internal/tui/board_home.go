package tui

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// The terminal home is one quiet screen: a header line, a faint rule, Now
// (what is happening), From you (the one thing needed from the owner) and one
// key line on the second-last row; the status or composer row is last. The
// host, update, work, lanes, tasks, Marshal and Activity rows are not drawn
// here: the Run, Inbox and Readiness pages (board_run_view.go, opened from
// the Ctrl+K palette) and the Web Board show them; the cards and their
// decisions are the Web Board's (internal/webboard).
//
//	 MARSHAL · demo · Auto         ● RUNNING · 3 building · 1 reviewing · inbox 0 · 5h 80% · weekly 60% · 14:05
//	 ──────────────────────────────────────────────────────────────────────────────────────────────────────
//
//	 Now        3 building · 1 reviewing · 9 queued (4/12 done)
//
//	 From you   nothing
//
//	            ⏎ chat   w web   s say   ^X stop   q quit                                          ^K more
//	 <status or composer>
//
// Enter opens the Marshal chat, or answers the From-you card (⏎ or y yes,
// n no). Only a safe continue-type action (retry, continue, move and
// continue, resume, confirm the requirements) gets a key, y, named on the
// From-you line. Everything else (Run, Inbox, Readiness, the views, the
// architecture, deciding a card) is in the Ctrl+K palette.

// homeYesQuiet is how long a second y does nothing after the first: one
// action per press, no queue of repeats.
const homeYesQuiet = 2 * time.Second

// homeKeyRow is the key line: the keys centred, the dim "^K more"
// right-aligned. "^X stop" shows only while workers build or review (the
// rest re-centres). answers is the number of choices of a From-you card
// that waits (0 for none): then Enter and n answer it. It is 3 for a pause,
// 4 for a card under a box, which takes no key, and 5 for a card that takes w
// itself. The spacing narrows and then
// "^K more" goes before the keys are cut.
func (v boardVisual) homeKeyRow(cols int, stopping bool, answers int) string {
	enter := "⏎"
	if !v.unicode() {
		enter = "Enter"
	}
	type item struct{ key, label string }
	items := []item{{enter, "chat"}, {"w", "web"}, {"s", "say"}}
	switch answers {
	case 1:
		items = []item{{enter, "yes"}, {"s", "say"}}
	case 2:
		items = []item{{enter, "yes"}, {"n", "no"}, {"s", "say"}}
	case 3:
		items = []item{{enter, "continue"}, {"w", "web"}, {"s", "say"}}
	case 4:
		items = []item{{"Esc", "show the card that waits"}, {"s", "say"}}
	case 5:
		items = []item{{enter, "chat"}, {"s", "say"}}
	}
	if stopping {
		items = append(items, item{"^X", "stop"})
	}
	items = append(items, item{"q", "quit"})
	more := "^K more"
	for _, gap := range []int{3, 2, 1} {
		sep := strings.Repeat(" ", gap)
		var plain, shown []string
		for _, it := range items {
			plain = append(plain, it.key+" "+it.label)
			shown = append(shown, it.key+" "+v.fg("dim", it.label))
		}
		width := VisibleLen(strings.Join(plain, sep))
		start := max(1, (cols-width)/2)
		// The right-aligned note needs its own cells and a cell before it.
		if end := start + width; end+2+VisibleLen(more) <= cols {
			rest := cols - end - VisibleLen(more) - 1
			return strings.Repeat(" ", start) + strings.Join(shown, sep) + strings.Repeat(" ", rest) + v.fg("dim", more) + " "
		}
		if gap == 1 {
			if 1+width <= cols {
				return strings.Repeat(" ", start) + strings.Join(shown, sep)
			}
			return " " + Truncate(strings.Join(plain, sep), cols-1)
		}
	}
	return ""
}

// homePrimary is the safe action y runs now, "" for none: its words for
// the From-you line and what it does.
type homePrimary struct {
	label string
	kind  string // paused, requirements, retry, telemetry, manual
	task  string // the task a retry retries
	// manual is the Manual run's next command y runs (kind manual).
	manual *manualTurn
	// leads is unused since Home stopped offering a provider check.
	leads bool
}

// homeIn is what the home screen's From you reads besides the view model:
// the stuck task a retry would retry. verify and mustCheck are never set:
// Home no longer offers to check a provider (MARSHAL checks it when a plan
// first uses it).
type homeIn struct {
	retry, verify string
	mustCheck     string
	// manual is the owner's next command in a Manual run with nothing
	// running, nil for none (marshal_manual_turn.go).
	manual *manualTurn
	// leading is the provider the live Marshal chat runs on, "" when no
	// chat is live: working as the Marshal, it is never offered as "not
	// checked yet".
	leading string
}

// homePrimaryOf is b's safe action: the paused card's y (retry, move
// and continue, resume), the requirements card's Enter (confirm them), or,
// with no card, the retry of the stuck task the Web Board would offer.
// A decision with authority has none.
func homePrimaryOf(b vm.Board, in homeIn) homePrimary {
	if b.Paused != nil && pausePrimaryLabel(b.Paused.Actions) == retryDeliveryLabel {
		return homePrimary{label: retryDeliveryLabel, kind: "delivery"}
	}
	switch {
	case b.Decision != nil:
		if b.Decision.Kind == decisionRequirements {
			return homePrimary{label: firstSet(cardEnterLabel(b.Decision.Actions), "confirm the requirements"), kind: decisionRequirements}
		}
		return homePrimary{}
	case b.Paused != nil:
		if in.manual != nil && in.manual.afterPause {
			// The task's explicit build or merge can resolve this pause.
			return homePrimary{label: in.manual.label(), kind: "manual", task: in.manual.task, manual: in.manual}
		}
		if l := pausePrimaryLabel(b.Paused.Actions); l != "" {
			return homePrimary{label: l, kind: "paused"}
		}
		return homePrimary{}
	case in.retry != "" && b.NowLine.FromYouOK:
		return homePrimary{label: "retry " + in.retry, kind: "retry", task: in.retry}
	case in.manual != nil && !b.NowLine.ChatAsked && (b.NowLine.FromYou == homeAskLine(in.manual.ask()) || in.manual.broken != "" && b.NowLine.FromYou == homeAskLine(brokenAsk(in.manual.broken))):
		// The From-you line is the Manual run's next command: y runs it.
		// (A provider is never a step of its own here: MARSHAL checks it by
		// itself when the build first uses it.)
		return homePrimary{label: in.manual.label(), kind: "manual", task: in.manual.task, manual: in.manual}
	case !b.NowLine.FromYouOK || b.NowLine.ChatAsked:
		return homePrimary{}
	case b.Ready.TelemetryAsk:
		return homePrimary{label: "keep them on · t turns them off", kind: "telemetry"}
	}
	return homePrimary{}
}

// homeSignIn is the provider that waits for its sign-in, "" for none: g runs
// its own program in this terminal (openSignIn).
func homeSignIn(b vm.Board) string {
	for _, k := range b.Ready.Actions {
		if k.Key == "g" {
			return strings.TrimPrefix(k.Label, "sign in to ")
		}
	}
	return ""
}

// pausePrimaryLabel is the paused card's y action.
func pausePrimaryLabel(keys []vm.Key) string {
	for _, k := range keys {
		if k.Key == "y" {
			return strings.TrimSpace(k.Label)
		}
	}
	return ""
}

// cardEnterLabel is the label of a card's Enter action, "" for none.
func cardEnterLabel(keys []vm.Key) string {
	for _, k := range keys {
		if k.Key == "⏎" || k.Key == "⏎/y" || strings.EqualFold(k.Key, "enter") {
			return strings.TrimSpace(k.Label)
		}
	}
	return ""
}

// homeNow is the Now line: one sentence of what is happening.
func homeNow(b vm.Board) string {
	if b.NowLine.ChatStartup != "" {
		return b.NowLine.ChatStartup
	}
	if b.NowLine.StallWaiting != "" {
		return b.NowLine.StallWaiting
	}
	if b.NowLine.ManualDelivered {
		return b.NowLine.Work
	}
	if b.LastRun {
		return b.NowLine.Work + " · tell the Marshal a new goal"
	}
	if b.Top.State == "CONTINUING" {
		return marshal.ArchitectureContinuing
	}
	if b.NowLine.NotDelivered != "" {
		return b.NowLine.Work
	}
	if b.Top.Run != "" {
		s := firstSet(b.NowLine.Work, "nothing running")
		if pl := b.Plan; pl.Total > 0 {
			doneText, _ := b.Top.DoneCounts(pl.Done, pl.Total)
			s += " (" + doneText + ")"
		}
		if b.Paused != nil {
			s = "paused · " + s
		}
		return s
	}
	doing := b.NowLine.Marshal
	if _, after, ok := strings.Cut(doing, " · "); ok {
		doing = after
	} else {
		doing = "waiting for a goal"
	}
	if doing == "waiting for a goal" {
		return doing
	}
	// Some states already read as a whole sentence ("the architecture is
	// ready for you to accept"); do not prefix those.
	if strings.HasPrefix(doing, "the ") || strings.Contains(doing, " is ") || strings.Contains(doing, " are ") {
		return doing
	}
	return "the Marshal is " + doing
}

const architectureReviewNext = "The project architecture needs your acceptance. " + architectureAcceptHint

// homeFromYou is the From-you line and whether it needs the owner.
func homeFromYou(b vm.Board, p homePrimary, chatFocus ...bool) (string, bool) {
	chatKeys := len(chatFocus) > 0 && chatFocus[0]
	key := func(k string) string {
		if chatKeys {
			return "F11 to the Board, then " + k
		}
		return k
	}
	if p.kind == "delivery" {
		return b.Paused.Cause + " " + b.Paused.Will + " Press " + key("y") + " to retry delivery.", true
	}
	n := b.NowLine
	if n.VerificationNext != "" && n.FromYou == n.VerificationNext {
		return n.VerificationNext, !n.FromYouOK
	}
	what := firstSet(n.FromYou, "nothing")
	if what == architectureReviewNext {
		what = "The project architecture needs your acceptance."
		if b.Decision != nil && b.Decision.Kind == decisionArchitecture {
			return what + " " + key("a") + " opens the review in the Web Board", true
		}
		return what + " " + key("^K architecture") + " opens the review.", true
	}
	if n.FromYouOK {
		// Nothing on a card: the line says what the key is for.
		switch p.kind {
		case "telemetry":
			return "anonymous usage counts are on (docs/telemetry.md) — " + key("y") + " " + p.label, true
		case "retry":
			return p.task + " is stuck — " + key("y") + " " + p.label, true
		case "":
			if provider := homeSignIn(b); provider != "" {
				return provider + " is not signed in — " + key("g") + " signs in here", true
			}
		}
	}
	switch {
	case n.ChatAsked:
		if chatKeys {
			return what, true
		}
		return what + " — ⏎ open chat", true
	case p.kind == "paused":
		if b.Paused.AmendedPlanReady {
			what = "Amended plan ready. Merged work stays on this run."
		} else if b.Paused.Kind == pauseNewPlan {
			return what + " — " + key("y") + " opens chat to request a plan change", true
		}
		return what + " — " + key("⏎ or y") + " " + p.label, true
	case p.kind == decisionRequirements:
		return what + " — " + key("⏎ or y") + " confirms all · " + key("s") + " types a correction", true
	case p.kind == "manual" && p.manual.broken != "":
		return what + " — tell the Marshal to send it back or drop it", true
	case p.kind == "manual" && p.manual.checkFailed != "":
		return what, true
	case p.kind == "manual" && p.manual.failed:
		return what, true
	case p.label != "":
		return what + " — " + key("y") + " " + p.label, true
	case !n.FromYouOK && b.Decision != nil && (b.Decision.Title == reducedPlanTitle || b.Decision.Title == planChangeTitle):
		return b.Decision.Title + " — " + key("^K decide") + ", then y to approve, n to decline", true
	case n.FromYouArchitecture:
		if b.Decision != nil && b.Decision.Kind == decisionArchitecture {
			return what + " — " + key("a") + " opens the review in the Web Board", true
		}
		return what + " — " + key("^K architecture") + " opens Architecture in the Web Board", true
	case !n.FromYouOK && (b.Decision != nil || b.Paused != nil):
		return what + " — " + key("^K decide") + " opens it here · w opens the web", true
	case !n.FromYouOK:
		// Nothing on a card to decide: o has nothing to open, so the line
		// does not promise it.
		return what, true
	}
	return what, false
}

// homeWeb is the Web line. It never holds the Web Board's private link.
func homeWeb(web vm.Web) string {
	switch {
	case web.LinkReused:
		return "This Board link was used before. Press w for a new one, type /marshal web, or run marshal board."
	case web.NoDisplay:
		return "no display here: /marshal web copy copies a link"
	case web.Opened:
		return "opened in your browser (w opens it again)"
	}
	return "open with w"
}

// homeLine is one labelled row: " Label      value", the value cut to fit.
func (v boardVisual) homeLine(label, value string, cols int, tone string) string {
	return v.homeLines(label, value, cols, tone, 1)[0]
}

// homeCommand is a /marshal command as a line names it: the command word and
// up to six words after it, never past a bracket, a "·" or a comma.
var homeCommand = regexp.MustCompile(`/marshal(?: [^\s()·,;]+){1,6}`)

// homeGlue stands in for the spaces of a command while a line is wrapped. It
// is one column wide (like the space it replaces) and is not white space, so
// the wrap measures the command at its real width and never splits it.
const homeGlue = "‿"

// homeLines wraps a labelled value under its first row. A positive limit
// clips the last row so other Board content keeps its place.
func (v boardVisual) homeLines(label, value string, cols int, tone string, most int) []string {
	head := homeHead(label)
	room := cols - VisibleLen(head)
	if room <= 0 {
		return []string{v.fg("dim", Truncate(head, cols))}
	}
	if !v.unicode() {
		// Wrapped in the cells it is drawn in: "⏎" becomes "Enter".
		value = asciiText(value)
	}
	// A command is a word to the wrapping: it moves to the next row whole.
	protected := homeCommand.ReplaceAllStringFunc(value, func(c string) string {
		if VisibleLen(c) > room {
			return c
		}
		return strings.ReplaceAll(c, " ", homeGlue)
	})
	parts := wrapBoardDetail(protected, room)
	for i := range parts {
		parts[i] = strings.ReplaceAll(parts[i], homeGlue, " ")
	}
	if len(parts) == 0 {
		parts = []string{""}
	}
	if most > 0 && len(parts) > most {
		parts = cutKeepingCommand(value, room, most)
	}
	out := make([]string, len(parts))
	for i, p := range parts {
		if tone != "" {
			p = v.fg(tone, p)
		}
		lead := strings.Repeat(" ", VisibleLen(head))
		if i == 0 {
			lead = v.fg("dim", head)
		}
		out[i] = lead + p
	}
	return out
}

// homeHead is a row's label column: a gutter, the label and spaces up to
// the value at column 12, so every value starts in the same place.
func homeHead(label string) string {
	head := " " + label
	return head + strings.Repeat(" ", max(1, 12-VisibleLen(head)))
}

// homeRow is a labelled row whose value carries its own styling: the label
// in dim, the value cut to fit the row.
func (v boardVisual) homeRow(label, value string, cols int) string {
	head := homeHead(label)
	room := cols - VisibleLen(head)
	if room <= 0 {
		return v.fg("dim", Truncate(head, cols))
	}
	return v.fg("dim", head) + Truncate(value, room)
}

// statusMost is how many rows a question or an answer may take at least at the
// bottom of the home, its pages and a focused card (a third of a tall screen).
const statusMost = 3

// statusRows is the status line as the rows it takes at the bottom of a
// screen cols wide and rows high: wrapped at words onto at most statusMost
// rows (fewer on a short screen), so the key a question names is never cut
// off. The line being typed stays one row, where its cursor is. nil for no
// status.
func (v boardVisual) statusRows(cols, rows int) []string {
	status := v.status
	if status == "" {
		status = v.inboxPrompt
	}
	if status == "" || cols <= 1 {
		return nil
	}
	if v.statusInput && v.status != "" {
		return []string{PadCell(" "+Truncate(status, cols-1), cols)}
	}
	return v.wrapRows(StripANSI(status), v.statusTone, cols, rows)
}

// wrapRows is text wrapped for the bottom of a cols x rows screen, in tone:
// at most statusMost rows, the last cut to fit, and never more than leave
// the header, one row of the body and the key bar in view.
func (v boardVisual) wrapRows(text, tone string, cols, rows int) []string {
	// A long answer (a close that names its branch and the withdrawn
	// revision) may take up to a third of the screen, so it is read whole.
	most := max(1, min(max(statusMost, rows/3), rows-3))
	parts := wrapWords(text, cols-1)
	if len(parts) > most {
		parts = append(parts[:most-1], strings.Join(parts[most-1:], " "))
	}
	out := make([]string, len(parts))
	for i, p := range parts {
		p = Truncate(p, cols-1)
		if tone != "" {
			p = v.fg(tone, p)
		}
		out[i] = PadCell(" "+p, cols)
	}
	return out
}

// homeStopRows is the stopped or waiting run's notice at the bottom of the
// home: what happened, wrapped. It names no key: on the home Enter opens
// the chat, and the From-you line names the key that moves the run on.
func (v boardVisual) homeStopRows(cols, rows int) []string {
	s, ok := v.stopNotice()
	if !ok {
		return nil
	}
	tone, word := "failed", "stopped"
	if s.waiting {
		tone, word = "waiting", "waits for you"
	}
	return v.wrapRows("▮ "+word+" · "+s.reason, tone, cols, rows)
}

// toneColor is a view-model tone as the theme's colour name.
func toneColor(t vm.Tone) string {
	switch t {
	case vm.ToneOK:
		return "merged"
	case vm.ToneWarn:
		return "waiting"
	case vm.ToneBad:
		return "failed"
	case vm.ToneInfo, vm.ToneVio:
		return "accent"
	case vm.ToneMuted:
		return "dim"
	}
	return ""
}

// lastIndex is the index of the last row equal to want, -1 for none.
func lastIndex(rows []string, want string) int {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i] == want {
			return i
		}
	}
	return -1
}

// stateGlyph is the mark and colour of the run-level state word in the
// header: a filled dot for a run in motion, a diamond when only the owner
// can act, a cross when it stopped.
func (v boardVisual) stateGlyph(t vm.TopBar) (mark, color string) {
	uni := v.unicode()
	pick := func(u, a string) string {
		if uni {
			return u
		}
		return a
	}
	switch {
	case t.State == "YOUR TURN":
		return pick("◆", ">"), "needs"
	case t.StateTone == vm.ToneBad:
		return pick("✕", "x"), "failed"
	case t.StateTone == vm.ToneWarn:
		return pick("▲", "!"), "waiting"
	case t.StateTone == vm.ToneMuted:
		return pick("○", "."), "dim"
	case t.StateTone == vm.ToneVio:
		return pick("◐", "~"), "review"
	case t.StateTone == vm.ToneInfo:
		return pick("●", "*"), "working"
	}
	return pick("●", "*"), toneColor(t.StateTone)
}

// inboxTop counts the queue once, plus the separate approvals the owner
// can still answer. The decision card repeats a queue entry.
func inboxTop(b vm.Board) vm.TopBar {
	t := b.Top
	t.Inbox = max(t.Inbox, b.Inbox.Count, len(b.Inbox.Lines))
	for _, a := range b.Approvals {
		if a.Awaiting == "owner" && (a.Status == "requested" || a.Status == "pending") {
			t.Inbox++
		}
	}
	return t
}

// homeHeader is row 0: the brand, project and mode on the left; the run
// state with its glyph, the worker count (or the Marshal's own step), the
// inbox count and the clock on the right. When the two halves do not fit
// side by side the row flows left to right, dropping its last parts first.
func (v boardVisual) homeHeader(t vm.TopBar, cols int) string {
	sep := v.fg("dim", " · ")
	left := []string{v.bold(v.fg("accent", "MARSHAL"))}
	if t.Project != "" {
		left = append(left, t.Project)
	}
	switch {
	case t.ChooseWorkMode:
		// A new project has no mode until the owner picks one.
		left = append(left, v.fg("waiting", "choose mode"))
	case t.WorkMode == "auto":
		left = append(left, "Auto")
	case t.WorkMode == "manual":
		left = append(left, "Manual")
	}
	if t.ProviderHomeNotice != "" {
		left = append(left, v.fg("needs", t.ProviderHomeNotice))
		if VisibleLen(strings.Join(left, sep)) >= cols-2 {
			return " " + Truncate(strings.Join(left, sep), cols-1)
		}
	}
	var right []string
	if t.State != "" {
		mark, color := v.stateGlyph(t)
		right = append(right, v.fg(color, mark)+" "+v.bold(v.fg(color, t.State)))
	}
	if t.Run != "" || t.Workers > 0 || t.Reviewing > 0 {
		right = append(right, t.WorkCounts())
	}
	right = append(right, v.inboxHeaderPart(t.Inbox).text)
	if !t.Clock.IsZero() {
		right = append(right, v.fg("dim", t.Clock.Local().Format("15:04")))
	}
	l := " " + strings.Join(left, sep)
	r := strings.Join(right, sep)
	if gap := cols - VisibleLen(l) - VisibleLen(r) - 1; gap >= 2 {
		return l + strings.Repeat(" ", gap) + r + " "
	}
	parts := append(left, right...)
	line := " " + strings.Join(parts, sep)
	for len(parts) > 2 && VisibleLen(line) > cols {
		parts = parts[:len(parts)-1]
		line = " " + strings.Join(parts, sep)
	}
	return Truncate(line, cols)
}

// homeLimit is one of the Marshal's limits for the header: "5h 80%", the
// label dim. ok is false while the percent left is unknown.
func (v boardVisual) homeLimit(label string, pct int) (string, bool) {
	if pct < 0 {
		return "", false
	}
	return v.fg("dim", label+" ") + fmt.Sprintf("%d%%", pct), true
}

// homeScreenHeader is the home screen's row 0. Left: MARSHAL (the one
// accent), the project and the mode. Right, in order: the state's glyph and
// word (bold, not coloured), the building and reviewing counts while a run
// is on, the inbox, the Marshal's 5h and weekly limits and the clock. When
// the halves do not fit side by side the right half gives up its last part
// first: the clock, then weekly, then 5h.
func (v boardVisual) homeScreenHeader(b vm.Board, cols int) string {
	t := inboxTop(b)
	sep := v.fg("dim", " · ")
	left := []string{v.bold(v.fg("accent", "MARSHAL"))}
	if t.Project != "" {
		left = append(left, t.Project)
	}
	switch {
	case t.ChooseWorkMode:
		// A new project has no mode until the owner picks one.
		left = append(left, "choose mode")
	case t.WorkMode == "auto":
		left = append(left, "Auto")
	case t.WorkMode == "manual":
		left = append(left, "Manual")
	}
	if t.ProviderHomeNotice != "" {
		left = append(left, v.fg("needs", t.ProviderHomeNotice))
	}
	var right []string
	if t.State != "" {
		mark, _ := v.stateGlyph(t)
		right = append(right, v.bold(mark+" "+t.State))
	}
	if t.Run != "" || t.Workers > 0 || t.Reviewing > 0 {
		right = append(right, t.WorkCounts())
	}
	right = append(right, v.fg("dim", "inbox ")+fmt.Sprint(t.Inbox))
	if m := b.Marshal; m.Provider != "" {
		if s, ok := v.homeLimit("5h", m.Limit5hPct); ok {
			right = append(right, s)
		}
		if s, ok := v.homeLimit("weekly", m.WeeklyPct); ok {
			right = append(right, s)
		}
	}
	if !t.Clock.IsZero() {
		right = append(right, v.fg("dim", t.Clock.Local().Format("15:04")))
	}
	l := " " + strings.Join(left, sep)
	for n := len(right); n >= 1; n-- {
		r := strings.Join(right[:n], sep)
		if gap := cols - VisibleLen(l) - VisibleLen(r) - 1; gap >= 2 {
			return l + strings.Repeat(" ", gap) + r + " "
		}
	}
	if t.ProviderHomeNotice != "" {
		return Truncate(l, cols)
	}
	// Not even the first part fits beside the left half: one row, flowing.
	parts := append(left, right[0])
	line := " " + strings.Join(parts, sep)
	for len(parts) > 2 && VisibleLen(line) > cols {
		parts = parts[:len(parts)-1]
		line = " " + strings.Join(parts, sep)
	}
	return Truncate(line, cols)
}

// paintHome draws the home screen in cols x rows: the header, the rule, Now,
// From you, the key line on the second-last row and, on the last row, the
// status or composer line. It draws down to any size, dropping the blank
// rows and then the lower rows first; nothing is ever half drawn.
//
// It is called without w.mu held: the collectors read the workspace state
// through its own locked accessors (GetUIState, marshalPanel).
func (w *Workspace) paintHome(v boardVisual, cols, rows int) []string {
	if w.consoleMount != nil && (w.palette == nil || w.palette.consoleStatus != w.consoleMount) {
		w.mountConsole(nil)
	}
	if cols <= 0 || rows <= 0 {
		if w.consoleMount != nil {
			w.consoleMount.closeFirstUse()
			w.consoleMount.blurAttention()
		}
		return nil
	}
	b := w.boardV2()
	w.boardUI.shownContinue = boardContinueTarget{}
	// The title over the chat is the MARSHAL CHAT strip.
	w.noteDockStrip(b)
	// The Web Board offers r only while it would retry a task; it is noted
	// here, on the loop (webboard_act.go).
	w.noteWebRetry()
	if b.Top.Clock.IsZero() {
		b.Top.Clock = v.now
	}
	if w.noteFromYou(b.NowLine.FromYou) && w.footerShowsAnswer() {
		// The step changed: the footer said something about the old one.
		v.status = ""
	}
	if w.boardUI.decisionFocus == focusDecision {
		b.Decision = nil
		if d, ok := w.focusedDecisionNow(time.Now()); ok {
			b.Decision = w.boardDecisionCard(d, w.ownerGates(w.workFlowPanel(w.GetUIState())))
		}
	}
	if ui := &w.boardUI; ui.decisionFocus != "" && focusedCardGone(ui.decisionFocus, b) {
		// The focused card was settled or went away: the Board goes back
		// to Home by itself and says so, never leaving the owner on an
		// empty card.
		w.closeDecisionFocus()
		w.memoryAnswer(cardGoneNote, false)
		v.status = cardGoneNote
	}
	// The legacy footer normally gives a draft priority over a one-line
	// reply. A pending Stop must still show the confirmation in its place.
	if v.statusInput && w.stopQuestionOpen(time.Now()) &&
		w.palette != nil && w.palette.consoleStatus != nil && w.palette.consoleStatus.focus != nil {
		v.status, v.statusInput = w.stopQuestion(), false
	}
	if c := w.mountedConsole(); c != nil && (v.quit == "" || c.focus != nil) && v.inboxPrompt == "" &&
		(v.status == "" || c.focus != nil) {
		if c.focus != nil {
			c.keys = c.focus.keys && !w.composing()
			text := []rune(w.composer.Text())
			at := min(len(text), w.composer.CursorPos())
			c.draft, c.after = string(text[:at]), string(text[at:])
			if c.keys {
				c.draft, c.after = c.focus.text, ""
			}
		}
		// A legacy card that is no longer drawn cannot take an answer.
		w.boardUI.decisionRev, w.boardUI.homePauseRev = "", ""
		w.cardPainted(boardCard{})
		w.typing.deliveryRev, w.typing.manualShown = "", manualTurn{}
		// Continue in the palette acts on what this Console shows.
		if b.Paused != nil {
			w.boardUI.shownContinue.pause = b.Paused.Revision
		}
		if b.Decision != nil && (b.Decision.Resume || b.Decision.Kind == decisionRequirements) {
			w.boardUI.shownContinue.decision = b.Decision.Revision
		}
		if w.screen != nil {
			w.screen.clock = headerClock{}
		}
		w.mountConsole(c)
		lines := ungluedRows(c.render(v, b, cols, rows))
		if m := v.theme; m == nil || m.Mode != ThemeNoColor && m.Mode != ThemeMonochrome {
			for i := range lines {
				lines[i] = PadRight(lines[i], cols)
			}
			console.Finish(lines, m != nil && m.Mode == ThemeLight, truecolorTerm())
		}
		return lines
	}
	if w.consoleMount != nil {
		w.consoleMount.closeFirstUse()
		w.consoleMount.blurAttention()
	}
	if w.screen != nil {
		// Cache only the header inputs. Neither an elapsed second nor a
		// minute rollover should cause a second read of the run.
		top := inboxTop(b)
		header := boardVisual{theme: v.theme}
		m := b.Marshal
		page := w.boardUI.decisionFocus != "" || w.boardUI.homePage != ""
		w.screen.clock = newHeaderClock(top.Clock, time.Minute, func(now time.Time) string {
			t := top
			t.Clock = now
			if page {
				return header.homeHeader(t, cols)
			}
			return header.homeScreenHeader(vm.Board{Top: t, Marshal: m}, cols)
		})
	}
	if ui := &w.boardUI; ui.decisionFocus != "" {
		return w.paintDecisionPane(v, b, cols, rows)
	} else if ui.homePage != "" {
		ui.decisionRev = ""
		w.cardPainted(boardCard{})
		return renderHomePage(v, b, ui.homePage, &ui.homePageState, cols, rows)
	}
	v.pauseConfirm = w.typing.ask != nil && w.typing.ask.pauseBound
	v.covered = w.boxOverBoard()
	// With no decision pane focused, bind Home's keys to the rendered card.
	p := homePrimaryOf(b, w.homeIn())
	w.typing.manualShown = manualTurn{}
	if p.manual != nil {
		w.typing.manualShown = *p.manual
	}
	var revision, pauseRevision string
	lines := renderHome(v, b, p, cols, rows, &revision, &pauseRevision)
	// Enter alone still opens the chat; y asks first.
	w.typing.deliveryRev = ""
	if p.kind == "delivery" {
		w.typing.deliveryRev, pauseRevision = pauseRevision, ""
	}
	// Continue in the palette acts on the card in view, also while the chat has
	// the keys. The card's own keys answer it only while the Board has them.
	w.boardUI.shownContinue.pause = pauseRevision
	if b.Decision != nil && (b.Decision.Resume || b.Decision.Kind == decisionRequirements) {
		w.boardUI.shownContinue.decision = revision
	}
	if v.chatKeys {
		revision, pauseRevision, w.typing.deliveryRev = "", "", ""
	}
	w.boardUI.homePauseRev = pauseRevision
	if revision != w.boardUI.decisionRev {
		w.boardUI.decisionRev = revision
		w.boardUI.homeYesAt = time.Now()
	}
	w.cardPainted(boardCard{decision: revision, pause: pauseRevision, delivery: w.typing.deliveryRev, manual: w.typing.manualShown})
	return lines
}

// renderHome is the home screen of b in cols x rows, p its safe action. It
// reads nothing but its arguments.
func renderHome(v boardVisual, b vm.Board, p homePrimary, cols, rows int, shown ...*string) []string {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	from, needs := homeFromYou(b, p, v.chatKeys)
	fromTone := ""
	if needs {
		// Only the owner can act: the one accent besides MARSHAL.
		fromTone = "accent"
	}
	// content holds the rows under the header. An empty row is a blank one;
	// a short screen gives the blanks up first, then the rule.
	content := []string{v.homeScreenHeader(b, cols)}
	hasRule := cols >= 4
	if hasRule {
		content = append(content, " "+v.rule(cols-2), "")
	}
	// Allow room for startup guidance and the branch of a closed run.
	nowMost := 1
	if b.NowLine.NotDelivered != "" || b.NowLine.ChatStartup != "" {
		nowMost = 2
	}
	if b.NowLine.SaysCheckNotRun() {
		nowMost = 0 // the reason is said whole
	}
	if b.Top.ProviderHomeNotice != "" && !strings.Contains(StripANSI(content[0]), b.Top.ProviderHomeNotice) {
		content = append(content, v.homeLines("Provider homes", b.Top.ProviderHomeNotice, cols, "needs", 0)...)
	}
	content = append(content, v.homeLines("Now", homeNow(b), cols, "", nowMost)...)
	if b.Paused == nil {
		for _, check := range b.Ready.Checks {
			if check.Label == "Git identity" && check.Mark == "bad" {
				content = append(content, v.homeLines(check.Label, check.Text+". See Readiness for commands.", cols, "accent", 0)...)
				break
			}
		}
	}
	if b.Paused != nil && strings.HasPrefix(b.Paused.Cause, app.NoStrongModel) {
		content = append(content, v.homeLines("Model choice", b.Paused.Cause, cols, "accent", 0)...)
	}
	for _, task := range b.Tasks {
		if task.ReviewQueued {
			content = append(content, v.homeLines("Review", task.ID+" · "+marshal.ManualReviewQueued, cols, "", 0)...)
		}
		if task.ReviewWait == nil {
			continue
		}
		label := "Review"
		if strings.Contains(task.ReviewWait.Description, app.NoStrongModel) {
			label = "Model choice"
		}
		content = append(content, v.homeLines(label, task.ID+" "+task.ReviewWait.Description, cols, "accent", 0)...)
		for _, action := range reviewWaitOptions(task) {
			content = append(content, v.homeLines("", action, cols, "", 0)...)
		}
	}
	for i, line := range b.CommandWaits {
		label := ""
		if i == 0 {
			label = "Saved commands"
		}
		content = append(content, v.homeLines(label, line, cols, "", 0)...)
	}
	content = append(content, "")
	fromMost := 3
	fromLabel := "From you"
	if b.NowLine.VerificationNext != "" && b.NowLine.FromYou == b.NowLine.VerificationNext {
		// The delivered-without-check notice wraps whole instead of clipping.
		fromMost = 0
		if from == app.ManualDeliveryNoFinalCheck {
			fromLabel = "Delivery"
		}
	}
	if p.kind == "delivery" || p.kind == "paused" || p.kind == decisionRequirements {
		fromMost = 0
	}
	cardEnd, cardAnswers := "", 0
	if d := b.Decision; fromYouCard(d) {
		// The card is one line (its title, then its summary while it fits)
		// and its keys line: "⏎ or y <yes> n <no>".
		most, keyRows := 1, 1
		if d.Kind == decisionDelivery {
			// What is delivered, and the keys that answer, can be read in a
			// narrow half beside the chat too.
			most, keyRows = 4, 2
		}
		line := d.Title
		if d.Summary != "" {
			line += " — " + d.Summary
		}
		if d.Kind == decisionProviderHomes {
			content = append(content, v.homeLines("From you", line, cols, "accent", 0)...)
			for _, change := range d.Lines {
				content = append(content, v.homeLines(change.Label, change.Text, cols, "", 0)...)
			}
		} else {
			content = append(content, v.homeLines("From you", line, cols, "accent", most)...)
		}
		enter := "⏎"
		if !v.unicode() {
			enter = "Enter"
		}
		actions := enter + " or y " + d.Actions[0].Label
		cardAnswers = 1
		if len(d.Actions) == 2 {
			actions += " n " + d.Actions[1].Label
			cardAnswers = 2
		}
		if _, report := homeReportRef(b, p); report {
			actions += " · " + reportThisHint
		}
		if v.chatKeys {
			actions = "F11 to the Board, then " + actions
		}
		actionRows := v.homeLines("", actions, cols, "accent", keyRows)
		cardEnd = actionRows[len(actionRows)-1]
		content = append(content, actionRows...)
	} else if d != nil && (d.Kind == decisionOldWorkers || d.Kind == decisionWorkerLimit) {
		title, rows := d.Title+" ", 1
		if d.Kind == decisionWorkerLimit {
			title, rows = d.Title+". ", 2 // three choices, all of them in view
		}
		content = append(content, v.homeLines("From you", title+d.Summary, cols, "accent", 2)...)
		var actions []string
		for _, k := range d.Actions {
			actions = append(actions, k.Key+" "+k.Label)
		}
		line := strings.Join(actions, " · ")
		if v.chatKeys {
			line = "F11 to the Board, then " + line
		}
		actionRows := v.homeLines("", line, cols, "accent", rows)
		cardEnd = actionRows[len(actionRows)-1]
		cardAnswers = -1 // Enter stays the chat's key
		if slices.ContainsFunc(d.Actions, func(k vm.Key) bool { return k.Key == "w" }) {
			cardAnswers = 5
		}
		content = append(content, actionRows...)
		content = append(content, v.homeLines("", d.ChangedNote, cols, "dim", rows+1)...)
		for _, l := range d.Lines {
			content = append(content, v.homeLines("", strings.TrimSpace(l.Label+"  "+l.Text), cols, "dim", 1)...)
		}
	} else if d != nil && d.AnswerPending {
		content = append(content, v.homeLines("Marshal asks", strings.TrimPrefix(d.Title, "Marshal asks · "), cols, "", 2)...)
		content = append(content, v.homeLines("", d.Summary, cols, "", 2)...)
		for _, line := range d.Lines {
			if line.Label != "" {
				content = append(content, v.homeLines(line.Label, line.Text, cols, "", 2)...)
			}
		}
	} else if p.kind == "manual" && p.manual.failed && from == b.NowLine.FromYou {
		content = append(content, v.homeLines("From you", from, cols, fromTone, 3)...)
		if file := scopeRefusedFile(p.manual.refused); file != "" && p.manual.task != "" {
			// Building again fails the same way: the task must be widened.
			content = append(content, v.homeLines("", "widen the task: /marshal files "+p.manual.task+" "+file+" · or y builds again · tell the Marshal to drop it · "+reportThisHint, cols, fromTone, 3)...)
		} else {
			content = append(content, v.homeLines("", "y builds again · tell the Marshal to drop it · "+reportThisHint, cols, fromTone, 2)...)
		}
	} else if b.Top.ChooseWorkMode {
		// The work-mode question is the From-you line; a usage-counts or
		// crash-report ask waits beneath it.
		content = append(content, v.homeLines("From you", v.workModePrompt(), cols, "accent", 3)...)
		if needs {
			content = append(content, v.homeLines("", from, cols, "accent", 2)...)
		}
	} else {
		shown := from
		if _, report := homeReportRef(b, p); report && b.Paused != nil && !v.chatKeys {
			shown += " · " + reportThisHint
		}
		content = append(content, v.homeLines(fromLabel, shown, cols, fromTone, fromMost)...)
		if p.kind == "paused" || p.kind == "delivery" || p.kind == decisionRequirements {
			cardEnd = content[len(content)-1]
		}
	}
	if prompt := b.NowLine.ChatPrompt; prompt != "" && prompt != from {
		content = append(content, v.homeLines("From you", prompt, cols, "accent", 2)...)
	}
	if firstRunOpen(b) {
		// The first-run screen: each provider's sign-in state and how to fix
		// it, beneath the usage counts question on the From-you line above.
		content = append(content, v.firstRunLines(firstRunRowsOf(b.Workers), cols)...)
	}
	if b.Top.WorkMode == "manual" && !b.Top.ChooseWorkMode && !b.NowLine.ChatAsked {
		say := "Say “Review order-12, then merge it, then build order-13.” on one line. The build is optional. See Activity."
		if !marshal.ManualSafeguardsOptional {
			// The governed chat only reads; it takes no orders.
			say = "Ask the Marshal about the work. You give the orders yourself: type /marshal build <task>, then review and merge it the same way."
		}
		content = append(content, v.homeLines("Chat", say, cols, "dim", 2)...)
	}
	// The Next, Web, Host, Update, Work, Lanes, Tasks, Marshal and Activity
	// rows are not drawn on Home (homeWork, homeLanes, homeTasks, homeMarshal
	// and homeActivity stay for the Run page); the Web Board shows them.
	var keys string
	if v.chatKeys {
		// Keys typed now reach the docked chat, not these.
		dash := "—"
		if !v.unicode() {
			dash = "-"
		}
		keys = v.chatKeysNote(dash)
		if b.Top.Run != "" {
			keys = "F11 to the Board, then ^K for more"
		}
	}
	// The status rows: a question or an answer, wrapped so its keys stay in
	// view; else the stopped run's notice; else the run's note.
	status := v.statusRows(cols, rows)
	if status == nil {
		status = v.homeStopRows(cols, rows)
	}
	if status == nil {
		if lead := strings.TrimSpace(v.footerLead(cols)); lead != "" {
			status = []string{PadCell(" "+Truncate(lead, cols-1), cols)}
			if VisibleLen(" "+lead) > cols {
				if _, stopped := v.stopNotice(); !stopped {
					// A long note wraps instead of being cut, so a branch
					// name in it is never cut in the middle.
					if note := strings.TrimSpace(cleanBoard(v.note)); note != "" {
						status = v.wrapRows("› "+StripANSI(v.quietNote(note)), "dim", cols, rows)
					}
				}
			}
		}
	}
	if len(status) > 1 {
		// The key line stays on the second-last row, so a status that wraps
		// takes the one last row, cut to fit.
		parts := make([]string, len(status))
		for i, s := range status {
			parts[i] = strings.TrimSpace(s)
		}
		status = []string{PadCell(" "+Truncate(strings.Join(parts, " "), cols-1), cols)}
	}
	under := max(1, len(status)) // the status row
	bottom := under
	if rows >= 4 {
		bottom++ // and the key line, the second-last row
	}
	if v.quit != "" && rows >= 2 {
		// The quit question is the key bar's own line, the last row,
		// highlighted: no status row under it where it is easily missed.
		status = v.quitRows(cols, rows)
		under, bottom = len(status), len(status)
	}
	if room := rows - bottom; len(content) > room {
		// Blank rows go first, the lowest first, then the rule under the
		// header; what is left is cut from the bottom.
		for len(content) > room {
			i := lastIndex(content, "")
			if i < 0 {
				break
			}
			content = slices.Delete(content, i, i+1)
		}
		if len(content) > room && hasRule {
			content = slices.Delete(content, 1, 2)
		}
		content = content[:max(0, min(len(content), room))]
	}
	cardVisible := cardEnd != "" && slices.Contains(content, cardEnd)
	if cardVisible {
		if len(shown) > 0 && b.Decision != nil {
			*shown[0] = b.Decision.Revision
		}
		if len(shown) > 1 && b.Paused != nil {
			*shown[1] = b.Paused.Revision
		}
	}
	lines := make([]string, rows)
	for i := range lines {
		lines[i] = strings.Repeat(" ", cols)
	}
	for i, s := range content {
		lines[i] = PadCell(s, cols)
	}
	if bottom > under {
		var keyLine string
		switch {
		case v.pauseConfirm:
			keyLine = v.strong(" Enter confirms · Esc cancels")
		case v.chatKeys:
			keyLine = v.strong(" " + Truncate(keys, cols-1))
		default:
			// While a From-you card is drawn and its keys are bound, Enter
			// and n answer it; ^X stops only while workers build or review.
			answers := 0
			if cardVisible && cardAnswers != 0 {
				answers = cardAnswers
			} else if cardVisible {
				answers = 3
			}
			if cardVisible && v.covered {
				answers = 4
			}
			stopping := b.Top.Workers > 0 || b.Top.Reviewing > 0
			keyLine = v.homeKeyRow(cols, stopping, answers)
		}
		lines[rows-bottom] = PadCell(keyLine, cols)
	}
	copy(lines[rows-under:], status)
	if !v.unicode() {
		return v.ascii(lines, cols)
	}
	return lines
}

// homeStrayRune is a key that no longer acts bare on Home: r, i and c (the
// Run, Inbox and Readiness pages), o (decide a card),
// the shortcuts for body views. The palette can still dispatch an
// action using its existing Board handler.
func homeStrayRune(r rune) bool {
	switch r {
	case 'r', 'i', 'c', 'o', '2', '3', '4', '7', '8', 'b', 'h':
		return true
	}
	return false
}

// handleHomeKey is a key on the home screen; it reports whether it took it.
// Enter opens the Marshal chat from the home itself (a page shows its
// selected row instead) or answers the From-you card; y asks about the
// action named on the From-you line; w opens the Web Board; s writes to the
// Marshal; q quits. Run, Inbox, Readiness, the views, the architecture and
// deciding a card are the Ctrl+K palette's (homeStrayRune). A letter nothing
// takes is never typed into the line to the Marshal (strayBoardKey): no key
// acts on a card the screen does not draw.
func (w *Workspace) handleHomeKey(event KeyEvent) bool {
	ctx := context.Background()
	if w.handleHomePageKey(event) {
		return true
	}
	if c := w.homeConsoleStatus(); c != nil && !w.boardUI.paletteKey {
		c.panelHint = ""
		if c.handleKey(event) {
			c.closePanels()
			return true
		}
		if c.focus != nil && c.keys && !c.editor.Open && !event.Burst &&
			(isRune(event, 'i') || isRune(event, 's')) && w.consoleInputFree() {
			if event.Rune == 's' && w.consoleStopKey(c, event) {
				return true
			}
			w.consoleType(c)
			if event.Rune == 's' {
				w.openSay()
			}
			return true
		}
	}
	if rev := w.boardUI.decisionRev; strings.HasPrefix(rev, decisionOldWorkers+":") || strings.HasPrefix(rev, decisionWorkerLimit+":") {
		if w.cardTooNew(event) && event.Type == KeyRune && ownKeyChoice(rev, string(event.Rune)) != "" || w.handleOwnKeyCard(event, rev) {
			return true
		}
	} else if rev != "" && (event.Type == KeyEnter || isRune(event, 'y') || isRune(event, 'n')) {
		// Re-check the exact card drawn before acting, including after
		// the normal typing delay. A burst must not answer either card.
		if !event.Burst && !w.cardTooNew(event) {
			answer := func(key KeyEvent) {
				if w.boardUI.decisionRev == rev {
					w.answerCardKey(key, rev)
				} else {
					w.reofferOwnerCard()
				}
			}
			switch {
			case !w.typing.text || event.Type == KeyEnter:
				w.settleKey(event, func() { answer(event) })
			case event.Rune == 'y':
				w.askKeyStep(event, "answer yes", func() { answer(KeyEvent{Type: KeyEnter}) })
			default:
				w.askKeyStep(event, "answer no", func() { answer(event) })
			}
		}
		return true
	}
	if rev := w.boardUI.homePauseRev; rev != "" && (event.Type == KeyEnter || isRune(event, 'y')) {
		if event.Burst || w.cardTooNew(event) {
			return true
		}
		act := func() {
			if z, ok := w.currentPause(rev); ok && time.Since(w.boardUI.homeYesAt) >= homeYesQuiet {
				w.boardUI.homeYesAt = time.Now()
				w.runPauseAction("pause/continue", z)
			}
		}
		if isRune(event, 'y') && !event.At.IsZero() {
			if z, ok := w.currentPause(rev); ok {
				w.askPauseContinue(event, z, act)
			}
		} else {
			w.settleKey(event, act)
		}
		return true
	}
	// A repeated confirmation Enter belongs to the Board.
	if at := w.typing.confirmEnterAt; event.Type == KeyEnter && !at.IsZero() && !event.At.Before(at) && event.At.Sub(at) < keySettle {
		return true
	}
	if event.Type != KeyRune && w.consolePanelInput(ctx, event) {
		return true
	}
	if event.Type == KeyEnter {
		w.openChatFromBoard(ctx)
		return true
	}
	if event.Type != KeyRune {
		return false
	}
	if w.handleWorkModeKey(event) {
		return true
	}
	if !w.boardUI.paletteKey && event.Rune == 'a' {
		d, ok := w.v2DecisionNow(time.Now())
		if !ok || d.kind != decisionArchitecture {
			if w.consolePanelInput(ctx, event) {
				return true
			}
			return w.strayBoardKey(event)
		}
		w.settleKey(event, func() {
			if current, ok := w.v2DecisionNow(time.Now()); ok && current.key == d.key && current.kind == decisionArchitecture {
				w.openArchitectureGate(current.gate)
			}
		})
		return true
	}
	if isRune(event, 'r') && !w.boardUI.paletteKey {
		// r on a pause or error card opens Report a problem for it.
		if ref, ok := w.homeReportTarget(); ok {
			w.settleKey(event, func() { w.homeReportKey(ref) })
			return true
		}
	}
	if event.Rune == '?' && !event.Burst && w.consoleOwnsKeys() {
		w.openBoardHelp()
		return true
	}
	if event.Rune != 't' && w.consolePanelInput(ctx, event) {
		return true
	}
	if w.consoleFirstUseInput(event) {
		return true
	}
	if !w.boardUI.paletteKey && homeStrayRune(event.Rune) {
		// Home has five keys. These live in the Ctrl+K palette and as typed
		// commands; bare on Home each is a stray key (never typed into the
		// line to the Marshal).
		return w.strayBoardKey(event)
	}
	switch event.Rune {
	case 'y':
		if w.cardTooNew(event) {
			return true
		}
		// y waits out keySettle: in a typed word it does nothing.
		w.settleKey(event, func() {
			w.homeYesKey(ctx, event)
		})
		return true
	case 't', 'g':
		// Each acts only while its prompt is on the From-you line.
		b := w.boardV2()
		p := homePrimaryOf(b, w.homeIn())
		if !homeKeyShown(b, p, event.Rune) {
			return event.Rune == 't' && w.consolePanelInput(ctx, event)
		}
		switch event.Rune {
		case 't':
			w.settleKey(event, func() { w.chooseTelemetry(ctx, false) })
		case 'g':
			w.settleKey(event, func() { w.openSignIn() })
		}
		return true
	case 'r', 'i', 'c':
		// The Run, Inbox and Readiness pages (board_run_view.go).
		w.openHomePage(homePageKey(event.Rune))
		return true
	case 'w':
		w.settleKey(event, w.openWebBoardKey)
		return true
	case 'o':
		// Explicit decision focus: the waiting card's own keys, on the
		// Inbox row the owner selected. o is always the Board's: it never
		// types into the say line.
		w.homeDecideKey()
		if w.boardUI.decisionFocus != "" {
			w.focusedByKey(event)
		}
		return true
	case 's':
		w.openSay()
		return true
	case 'q':
		// Asks first while work runs, the Marshal chat is open or another
		// terminal shows the Board; in a typed word it does nothing.
		w.settleKey(event, func() { w.requestQuitKey(ctx, event) })
		return true
	case 'a':
		// Open a pending architecture in its Web Board review.
		w.settleKey(event, func() {
			if d, ok := w.v2DecisionNow(time.Now()); ok && d.kind == decisionArchitecture {
				w.openArchitectureGate(d.gate)
				return
			}
			if w.manualPlanningVisible() {
				w.runCommandFunc(ctx, "/marshal architecture", func(ctx context.Context) (string, error) {
					return w.marshalArchitecture(ctx, "", "")
				})
				return
			}
			response, err := w.marshalArchitecture(ctx, "", "")
			w.recordCommandResult("/marshal architecture", response, err)
		})
		return true
	}
	return w.openViewKey(event)
}

// homeIn is the stuck task y would retry (retryTarget). Home never offers to
// check a provider: MARSHAL checks it by itself the first time a plan routes
// work to it, and a failed check is a From-you card on that task.
func (w *Workspace) homeIn() homeIn {
	var in homeIn
	if id, why := retryTarget(w); why == "" {
		in.retry = id
	}
	if p := w.GetUIState().Marshal; p != nil {
		in.manual = w.manualTurnNow(p.RunID, p.run, w.stopVisual(p))
	}
	if chat := w.v2LiveChat(); chat.Live {
		in.leading = providerWorker(chat.Provider)
	}
	return in
}

// homeAskLine is an owner ask as the From-you line shows it (ownerAsks).
func homeAskLine(line string) string {
	line = strings.TrimSpace(cleanBoard(line))
	if at := boardDetailStart(line); at >= 0 {
		tail := line[at:]
		room := askCells - VisibleLen(tail) - 1
		if VisibleLen(line) <= askCells || room < 1 {
			return line
		}
		return Truncate(strings.TrimSpace(line[:at]), room) + " " + tail
	}
	return Truncate(line, askCells)
}

// askCells is how long one owner ask may be. The home wraps the From-you
// line onto up to seven rows, so a failure's reason with the commands after
// it is shown whole; 160 cells cut "change the check (/marshal edit order-4
// check …) or dro…" at 160 columns. Only an ask past this cuts, and then
// the words before its first command give way, never the command.
const askCells = 600

// homeKeyShown reports whether a home key's prompt is on the From-you line
// now: t only with the usage counts, g only with a provider's sign-in. A key whose
// prompt is not drawn does nothing.
func homeKeyShown(b vm.Board, p homePrimary, r rune) bool {
	switch r {
	case 't':
		return p.kind == "telemetry"
	case 'g':
		return p.kind == "" && b.NowLine.FromYouOK && homeSignIn(b) != ""
	}
	return false
}

// homeYesReady reports whether y has a safe action to run now.
func (w *Workspace) homeYesReady() bool {
	if !w.boardVisible() || w.anyBodyView() {
		return false
	}
	return homePrimaryOf(w.boardV2(), w.homeIn()).kind != ""
}

// homeYesKey asks about the step that From you names; Enter a moment later does
// it. A decision card keeps its own confirmation.
func (w *Workspace) homeYesKey(ctx context.Context, event KeyEvent) {
	p := homePrimaryOf(w.boardV2(), w.homeIn())
	if w.waitingAnswerNote(p.kind) {
		return
	}
	if p.kind == "paused" {
		w.reofferOwnerCard()
		return
	}
	if p.kind == "delivery" {
		if rev := w.typing.deliveryRev; !event.Burst && rev != "" {
			w.askKeyStep(event, p.label, func() {
				if z, ok := w.currentPause(rev); ok {
					w.runPauseAction("pause/continue", z)
				}
			})
		}
		return
	}
	if p.kind == decisionRequirements {
		w.reofferOwnerCard()
		return
	}
	if p.kind == "manual" {
		switch p.manual.step {
		case "close", "merge", "build":
			if event.Burst || (!event.At.IsZero() && w.typing.manualShown != *p.manual) {
				return
			}
			w.askKeyStep(event, p.label, func() {
				now := homePrimaryOf(w.boardV2(), w.homeIn())
				if now.kind != p.kind || now.manual == nil || *now.manual != *p.manual {
					w.setOutput(homeStepChangedNote, true)
					return
				}
				w.homeYesPrimary(ctx, now)
			})
			return
		}
	}
	if p.kind == "" || event.At.IsZero() {
		w.homeYes(ctx)
		return
	}
	w.askKeyStep(event, p.label, func() {
		if now := homePrimaryOf(w.boardV2(), w.homeIn()); now.kind != p.kind || now.label != p.label {
			w.setOutput(homeStepChangedNote, true)
			return
		}
		w.homeYes(ctx)
	})
}

// homeStepChangedNote answers an Enter for a step that is not offered any more.
const homeStepChangedNote = "That changed on the Board, so nothing was done; look again."

// homeYes is y: the safe action the From-you line names, once. A second y
// within homeYesQuiet does nothing more; with no safe action y says where
// the decision is made.
func (w *Workspace) homeYes(ctx context.Context) {
	w.homeYesPrimary(ctx, homePrimaryOf(w.boardV2(), w.homeIn()))
}

func (w *Workspace) homeYesPrimary(ctx context.Context, p homePrimary) {
	now := time.Now()
	ui := &w.boardUI
	if !ui.homeYesAt.IsZero() && now.Sub(ui.homeYesAt) < homeYesQuiet {
		return
	}
	switch p.kind {
	case "":
		b := w.boardV2()
		switch {
		case b.NowLine.ChatAsked:
			w.setOutput("The Marshal asked you something in its chat: Enter opens it.", true)
		case !b.NowLine.FromYouOK && (b.Decision != nil || b.Paused != nil):
			w.setOutput("Decide this here (^K, then decide) or on the Web Board (w).", true)
		case !b.NowLine.FromYouOK:
			w.setOutput(noCardNote(b), true)
		default:
			w.setOutput("Nothing waits for you.", true)
		}
		return
	case "retry":
		ui.homeYesAt = now
		w.retryAndContinue(ctx, p.task)
	case "telemetry":
		ui.homeYesAt = now
		w.chooseTelemetry(ctx, true)
	case "manual":
		ui.homeYesAt = now
		w.runManualTurn(ctx, p.manual)
	default:
		ui.homeYesAt = now
		if !w.handleV2CardKey(KeyEvent{Type: KeyEnter}) {
			w.reofferOwnerCard()
		}
	}
}

// workModePrompt is the focused first-start choice on Home.
func (v boardVisual) workModePrompt() string {
	if v.chatKeys {
		return "F11 to the Board, then " + workModeKeys()
	}
	return workModeKeys()
}

// workModeChoicePending reports whether this project still has to pick a
// work mode: no saved settings and no goal or run history. Existing
// projects never ask and stay Auto.
func (w *Workspace) workModeChoicePending(ctx context.Context) bool {
	w.mu.RLock()
	rt := w.runtime
	w.mu.RUnlock()
	if rt == nil || rt.Store() == nil {
		return false
	}
	pending, err := rt.Store().ProjectNeedsWorkModeChoice(ctx, rt.ProjectID())
	return err == nil && pending
}

// handleWorkModeKey takes either case of the letters in the work-mode
// prompt, including while the launch picker is open.
func (w *Workspace) handleWorkModeKey(event KeyEvent) bool {
	if event.Type != KeyRune {
		return false
	}
	var mode string
	switch event.Rune {
	case 'a', 'A':
		mode = "auto"
	case 'm', 'M':
		mode = "manual"
	default:
		return false
	}
	ctx := context.Background()
	if !w.workModeChoicePending(ctx) {
		// The Web Board may have answered the prompt since the last paint.
		// Never redirect a mode key to the Marshal picker or architecture.
		if !w.boardWorkModeChosen() {
			w.refreshBoardSettings(ctx)
			if event.Rune == 'a' {
				// a also answers a pending architecture decision (Accept,
				// or prepare its review again): that owner keeps the key.
				if d, ok := w.v2DecisionNow(time.Now()); ok && d.kind == decisionArchitecture {
					return false
				}
			}
			if w.refuseLockedAuto(mode) {
				return true
			}
			w.setOutput("Check the current mode in the header. To change it, use /marshal settings work-mode "+mode+".", false)
			return true
		}
		return false
	}
	w.chooseWorkMode(ctx, mode)
	return true
}

// workModeHold keeps the Marshal chat's first start until a new project's
// work mode is chosen, so the chat is briefed for the mode the owner picks
// and is never told of it afterwards as if the owner had typed it.
type workModeHold struct {
	mu      sync.Mutex
	pending []func()
}

// afterWorkModeChoice runs fn now when no work-mode choice is pending, else
// once the owner chose it.
func (w *Workspace) afterWorkModeChoice(fn func()) {
	if fn == nil {
		return
	}
	if !w.workModeChoicePending(context.Background()) {
		fn()
		return
	}
	w.workModeHold.mu.Lock()
	w.workModeHold.pending = append(w.workModeHold.pending, fn)
	w.workModeHold.mu.Unlock()
	// The choice may have been saved between the check and the queueing.
	if !w.workModeChoicePending(context.Background()) {
		w.releaseWorkModeHold()
	}
}

// releaseWorkModeHold runs what waited for the work-mode choice, once it is
// made.
func (w *Workspace) releaseWorkModeHold() {
	if w.workModeChoicePending(context.Background()) {
		return
	}
	w.workModeHold.mu.Lock()
	ready := w.workModeHold.pending
	w.workModeHold.pending = nil
	w.workModeHold.mu.Unlock()
	for _, fn := range ready {
		fn()
	}
}

// chooseWorkMode saves the owner's first-start choice through the same
// settings path as /marshal settings work-mode.
func (w *Workspace) chooseWorkMode(ctx context.Context, mode string) {
	w.saveWorkMode(ctx, mode, true)
}

func (w *Workspace) saveWorkMode(ctx context.Context, mode string, first bool) {
	if w.refuseLockedAuto(mode) {
		return
	}
	// Save the choice before another Board key can answer the same prompt.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	label := "/marshal settings work-mode " + mode
	reply, err := w.applyMarshalSettings(ctx, []string{"work-mode", mode}, first)
	if errors.Is(err, marshal.ErrWorkModeLocked) {
		err = plainSentence("Work mode is fixed for this goal. Finish or close it to choose a mode for the next goal.", err)
	}
	w.recordCommandResult(label, reply, err)
	if err == nil {
		w.addNote(reply, false)
	}
}

// archOpenHint names the Board keys for accepting a pending revision.
func archOpenHint() string { return architectureAcceptHint }
