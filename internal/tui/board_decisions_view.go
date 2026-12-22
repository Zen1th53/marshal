package tui

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// The decision pane: the waiting decision or paused card drawn in full on
// the terminal Home and acted on from explicit decision focus (o). It reads
// the same decision state the Web Board reads (decisionChoices,
// decisionRevision), shows every choice, what it does, when a limit
// resets and which tasks and evidence stay, and binds each key to the card
// it showed: when the card changes, the pane closes instead of acting on
// the new one. Enter opens the chat on the Home and acts only here. Keys
// are routed in this order: the editor, an inbox confirmation, an armed
// reply or stop, the card's own keys, then the global keys.

// The cards decision focus rests on.
const (
	focusDecision = "decision"
	focusPaused   = "paused"
)

const architectureWebBoardLine = "Accept it in the Web Board · o opens Architecture"

// pausedRevision is the identity of paused card z a key is bound to: its
// cause, the tasks it names, what y does (wait or move, where, the
// commands) and its reset, not the text that fills in later.
func pausedRevision(z v2Pause) string {
	var ids []string
	for _, t := range z.tasks {
		ids = append(ids, t.PlanTaskID)
	}
	slices.Sort(ids)
	act := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%t|%s|%d|%q|%s|%q|%+v", z.runID, z.noticeID, z.wait, z.target, z.until.Unix(), z.enter.commands, z.card.Binding, z.card.Cause, z.enter.amendment)))
	return "paused:" + z.cause + ":" + strings.Join(ids, ",") + "#" + hex.EncodeToString(act[:16])
}

// decisionFocusTarget is the card to focus: want when it is shown, else
// the decision, else the paused card; with its bound revision.
func (w *Workspace) decisionFocusTarget(want string) (kind, rev string, ok bool) {
	now := time.Now()
	d, dok := w.focusedDecisionNow(now)
	z, zok := w.v2PauseNow(now)
	if w.preferredDecision() == "" && want != focusDecision {
		b := w.boardV2()
		if zok && b.Paused != nil {
			return focusPaused, pausedRevision(z), true
		}
		if b.Decision == nil {
			return "", "", false
		}
	}
	if zok && (want == focusPaused || !dok) {
		return focusPaused, pausedRevision(z), true
	}
	if dok {
		return focusDecision, w.decisionRevision(d), true
	}
	return "", "", false
}

// openDecisionFocus puts decision focus on the waiting card.
func (w *Workspace) openDecisionFocus(want string) bool {
	return w.openDecisionFocusOn(want, "")
}

// openDecisionFocusOn puts decision focus on the card of decision key when
// it waits ("" for the first in line), so o acts on the item the owner
// selected rather than whatever comes first.
func (w *Workspace) openDecisionFocusOn(want, key string) bool {
	w.setPreferredDecision(key)
	kind, rev, ok := w.decisionFocusTarget(want)
	if !ok {
		w.setOutput("Nothing waits for you in a card.", true)
		return false
	}
	ui := &w.boardUI
	ui.homePage = ""
	ui.decisionFocus, ui.decisionRev, ui.decisionStop = kind, rev, false
	ui.decisionScroll = 0
	ui.decisionKey = ""
	if d, ok := w.focusedDecisionNow(time.Now()); ok && kind == focusDecision {
		ui.decisionKey = d.key
		w.prepareArchitectureLink(d)
	}
	w.requestRepaint()
	return true
}

// prepareArchitectureLink makes the review of an architecture card ready,
// so the card can offer the browser link. Preparing a review of
// the pending project contract needs no model turn (ensureArchitectureReview).
func (w *Workspace) prepareArchitectureLink(d v2Decision) {
	if d.kind != decisionArchitecture {
		return
	}
	w.ensureArchitectureReview(d.gate, true)
}

// dropDecisionFocus leaves focus without touching a confirmation; a key sent
// from the palette or a click acts as itself, not on the focused card.
func (w *Workspace) dropDecisionFocus() {
	ui := &w.boardUI
	ui.decisionFocus, ui.decisionRev, ui.decisionStop = "", "", false
	w.setPreferredDecision("")
}

// setPreferredDecision makes key the decision the card shows while it waits.
func (w *Workspace) setPreferredDecision(key string) {
	s := w.v2CardState()
	s.mu.Lock()
	s.preferred = key
	s.mu.Unlock()
}

// focusedCardGone reports whether decision focus rests on a card the Board
// no longer has: it was settled (in the browser, by the Marshal, on the Web
// Board) or stepped aside.
func focusedCardGone(focus string, b vm.Board) bool {
	switch focus {
	case focusDecision:
		return b.Decision == nil
	case focusPaused:
		return b.Paused == nil
	}
	return false
}

// cardGoneNote is the footer once the Board left a card that was settled.
const cardGoneNote = "That card is settled; back on Home."

// closeDecisionFocus leaves decision focus and cancels what it armed.
func (w *Workspace) closeDecisionFocus() {
	ui := &w.boardUI
	ui.decisionFocus, ui.decisionRev, ui.decisionStop = "", "", false
	w.setPreferredDecision("")
	if w.inboxView.Confirming() {
		w.inboxView.Cancel()
	}
	w.v2CardState().mu.Lock()
	w.v2CardState().planArmed = ""
	w.v2CardState().mu.Unlock()
	// Keys armed on a card die with the focus.
	w.guardDisarm()
	w.requestRepaint()
}

// bindInboxCard points the inbox's selection at the request the card names,
// so a key acts on what the card showed and not on whatever the inbox
// selects; it reports false when that request no longer waits.
func (w *Workspace) bindInboxCard(d v2Decision) bool {
	item, ok := w.inboxItemFor(d.key)
	if !ok {
		return false
	}
	v := &w.inboxView
	v.Update(w.boardInbox())
	if v.Confirming() {
		cur, ok := v.Current()
		return ok && cur.Request.Key() == item.Request.Key()
	}
	return v.Select(item.Request.Key())
}

// handleDecisionFocusKey is a key while decision focus is on. It reports
// whether it took the key; a key the card does not document goes on to the
// global keys.
func (w *Workspace) handleDecisionFocusKey(event KeyEvent) bool {
	ui := &w.boardUI
	ctx := w.workers.context()
	kind, rev, ok := w.decisionFocusTarget(ui.decisionFocus)
	if !ok || kind != ui.decisionFocus || rev != ui.decisionRev {
		w.closeDecisionFocus()
		w.reofferOwnerCard()
		return true
	}
	now := time.Now()
	if kind == focusDecision {
		d, _ := w.focusedDecisionNow(now)
		if d.kind == decisionInbox && !w.bindInboxCard(d) {
			w.closeDecisionFocus()
			w.setOutput("That request is no longer pending.", true)
			return true
		}
		if w.inboxView.Confirming() {
			// The confirmation is modal: Esc cancels it first, and only its
			// own keys type into it.
			w.handleBoardInboxKey(ctx, event)
			return true
		}
		if w.v2PlanArmed() != "" {
			w.handleV2DecisionKey(event, d)
			return true
		}
		if (event.Type == KeyRune || event.Type == KeyEnter) && w.cardTooNew(event) {
			return true
		}
		switch {
		case event.Type == KeyEsc:
			w.closeDecisionFocus()
			return true
		case event.Type == KeyTab:
			if _, ok := w.v2PauseNow(now); ok {
				w.guardDisarm()
				w.openDecisionFocus(focusPaused)
			}
			return true
		case d.kind == decisionInbox && !d.settingRaise && !d.readOnce && isRune(event, 'r'):
			w.inboxView.Begin('r')
			return true
		}
		return w.handleV2DecisionKey(event, d)
	}
	z, _ := w.v2PauseNow(now)
	if ui.decisionStop {
		// The armed stop takes the next key first (handleV2PauseKey).
		w.handleV2PauseKey(event, z)
		return true
	}
	if (event.Type == KeyRune || event.Type == KeyEnter) && w.cardTooNew(event) {
		return true
	}
	switch {
	case scrollablePause(z.cause) && event.Type == KeyUp:
		ui.decisionScroll = max(0, ui.decisionScroll-1)
		return true
	case scrollablePause(z.cause) && event.Type == KeyDown:
		ui.decisionScroll++
		return true
	case event.Type == KeyEsc:
		w.closeDecisionFocus()
		return true
	case event.Type == KeyTab:
		if d, ok := w.v2DecisionNow(now); ok {
			w.guardDisarm()
			w.openDecisionFocusOn(focusDecision, d.key)
		}
		return true
	}
	return w.handleV2PauseKey(event, z)
}

func (w *Workspace) focusedDecisionNow(now time.Time) (v2Decision, bool) {
	if w.preferredDecision() != "" {
		return w.v2DecisionNow(now)
	}
	return w.v2HomeDecisionNow(now)
}

// paintDecisionPane is the pane of the focused card in cols x rows.
func (w *Workspace) paintDecisionPane(v boardVisual, b vm.Board, cols, rows int) []string {
	ui := &w.boardUI
	// A different card now shown (the Marshal put the next one on the Board
	// while this one was in focus) takes the focus: its keys are bound to
	// the card drawn here, so a key acts on what the owner sees. The same
	// card changing under the owner's eyes keeps its old binding, and a key
	// meant for it is refused (handleDecisionFocusKey).
	var review archReviewState
	if ui.decisionFocus == focusDecision && b.Decision != nil {
		d, ok := w.focusedDecisionNow(time.Now())
		if ok && d.key != ui.decisionKey && w.decisionRevision(d) == b.Decision.Revision {
			ui.decisionKey, ui.decisionRev = d.key, b.Decision.Revision
		}
		if ok && d.kind == decisionArchitecture && b.Decision.Kind == decisionArchitecture {
			// The open architecture card gets its review prepared whatever
			// brought it here (o, the card before it being settled, a new
			// revision), and says how far that is. The preparation runs in
			// the background; this only starts it.
			w.ensureArchitectureReview(d.gate, false)
			review = w.architectureReviewState(d.gate)
			if w.decisionRevision(d) == b.Decision.Revision {
				card := *b.Decision
				if d.gate.summary != "" && d.gate.summary != card.Summary {
					card.Summary, card.ChangedNote = d.gate.summary, joinDot(card.Summary, card.ChangedNote)
				}
				b.Decision = &card
			}
		}
	}
	shown := boardCard{}
	switch {
	case ui.decisionFocus == focusDecision && b.Decision != nil:
		shown.decision = b.Decision.Revision
	case ui.decisionFocus == focusPaused && b.Paused != nil:
		shown.pause = b.Paused.Revision
	}
	w.cardPainted(shown)
	var body []string
	switch {
	case ui.decisionFocus == focusDecision && b.Decision != nil:
		d := b.Decision
		body = decisionPaneLinesFor(*d, w.inboxView.Confirming(), review)
		if w.preferredDecision() == "" && (d.Resume || d.Kind == decisionRequirements) {
			ui.shownContinue.decision = d.Revision
		}
		if b.Decision.Kind == decisionInbox && w.inboxView.Confirming() {
			body = slices.Insert(body, min(1, len(body)), w.inboxView.Prompt())
			v.inboxPrompt = ""
		}
	case ui.decisionFocus == focusPaused && b.Paused != nil:
		body = pausedPaneLines(*b.Paused, ui.decisionRev, ui.decisionStop)
		ui.shownContinue.pause = b.Paused.Revision
	default:
		// paintHome leaves a settled card for Home before it draws; this
		// stays for a card that went between that check and this line.
		body = []string{cardGoneNote}
	}
	both := b.Decision != nil && b.Paused != nil
	keys := "Esc back"
	if both {
		keys = "Tab other card   Esc back"
	}
	scroll := ui.decisionFocus == focusPaused && b.Paused != nil && scrollablePause(b.Paused.Kind)
	if scroll {
		keys = "↑↓ scroll   " + keys
	}
	var content []string
	content = append(content, v.homeHeader(inboxTop(b), cols), "")
	for _, l := range body {
		for _, p := range wrapWords(l, max(8, cols-2)) {
			// A link the owner must copy is never cut: a word longer than
			// the pane continues on the next line.
			for _, piece := range hardWrap(p, max(8, cols-2)) {
				content = append(content, " "+piece)
			}
		}
		if l == "" {
			content = append(content, "")
		}
	}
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
	room := max(0, rows-bottom)
	if scroll {
		ui.decisionScroll = min(ui.decisionScroll, max(0, len(content)-room))
		content = content[ui.decisionScroll:]
	}
	content = content[:min(len(content), room)]
	lines := make([]string, rows)
	for i := range lines {
		lines[i] = strings.Repeat(" ", cols)
	}
	for i, s := range content {
		lines[i] = PadCell(Truncate(s, cols), cols)
	}
	if bottom > under {
		lines[rows-bottom] = PadCell(v.fg("dim", " "+Truncate(keys, cols-1)), cols)
	}
	copy(lines[rows-under:], status)
	if !v.unicode() {
		return v.ascii(lines, cols)
	}
	return lines
}

func scrollablePause(kind string) bool {
	return kind == pauseFinalCheck || kind == pauseLaneAdmission || kind == pausePlanCheckFix
}

func keyLine(k vm.Key, note string) string {
	s := k.Key + "  " + k.Label
	if note != "" {
		s += "  (" + note + ")"
	}
	return s
}

// decisionPaneLinesFor formats the decision card, including its review state
// and choices.
func decisionPaneLinesFor(d vm.Decision, confirming bool, review archReviewState) []string {
	out := []string{"DECISION · " + d.Title}
	for _, s := range []string{d.Summary, d.ChangedNote, d.SelfApproval} {
		if s != "" {
			out = append(out, s)
		}
	}
	if d.Kind == decisionArchitecture {
		out = append(out, architectureWebBoardLine)
		for _, line := range d.Lines {
			if line.Label == architectureAcceptNextLabel {
				out = append(out, line.Text)
				break
			}
		}
	}
	switch {
	case d.Link != "":
		out = append(out, "Review link: "+d.Link)
	case d.Kind != decisionArchitecture || review.ready:
	case review.contract && review.failed != "":
		out = append(out, "Review link: none yet; the review could not be prepared.")
	case review.contract:
		out = append(out, "Review link: the review is being prepared; it becomes available in a moment.")
	default:
		out = append(out, "Review link: none yet; it becomes available once the review is open.")
	}
	if !d.AnswerPending {
		out = append(out, "", "CHOICES")
	}
	if len(d.Choices) > 0 && d.Choices[0].ID == settingRaiseChoice {
		for _, k := range d.Actions {
			out = append(out, keyLine(k, ""))
		}
		return out
	}
	enter := "nothing here; use a key below"
	typed := map[string]vm.Choice{}
	for _, c := range d.Choices {
		typed[c.Key] = c
	}
	approveAndResume := d.Kind == decisionPlan && d.Resume
	for _, k := range d.Actions {
		note := typed[k.Key].ID
		if d.Kind == decisionAsk || d.Kind == decisionOldWorkers || d.Kind == decisionWorkerLimit || approveAndResume {
			note = ""
		} else if c := typed[k.Key]; c.Value != "" {
			note += " " + c.Value
		}
		out = append(out, keyLine(k, note))
		if k.Key == "⏎" || k.Key == "⏎/y" {
			enter = k.Label
		}
	}
	if c, ok := typed["r"]; ok && !slices.ContainsFunc(d.Actions, func(k vm.Key) bool { return k.Key == "r" }) {
		out = append(out, keyLine(vm.Key{Key: "r", Label: c.Label}, c.ID))
	}
	if d.Kind == decisionArchitecture {
		switch {
		case review.contract && review.failed != "":
			out = append(out, "The review could not be prepared: "+strings.TrimRight(review.failed, ". ")+". Marshal tries again while this card is open.")
		case review.contract && !review.ready:
			out = append(out, "The review is being prepared.")
		}
	}
	if confirming {
		out = append(out, "", "A confirmation is open: Enter confirms, Esc cancels.")
	} else if d.Kind != decisionArchitecture && d.Kind != decisionAsk && !approveAndResume {
		out = append(out, "", "Enter: "+enter)
	}
	for _, l := range d.Lines {
		if d.Kind == decisionArchitecture && (l.Text == autoArchitectureReviewLine || l.Label == architectureAcceptNextLabel) {
			continue // The terminal card puts its review instruction above the link.
		}
		out = append(out, strings.TrimSpace(strings.Join([]string{l.Key, l.Label, l.Text, l.Note}, " ")))
	}
	if p := d.Plan; p != nil {
		out = append(out, "", fmt.Sprintf("PLAN %s v%d · digest %s", p.ID, p.Version, p.Digest))
		for _, t := range p.Tasks {
			head := t.ID + " " + t.Title
			if len(t.DependsOn) > 0 {
				head += " · after " + strings.Join(t.DependsOn, ", ")
			}
			out = append(out, head)
			for _, g := range []struct {
				name string
				list []string
			}{{"files", t.Files}, {"criteria", t.Criteria}, {"checks", t.Checks}} {
				if len(g.list) > 0 {
					out = append(out, "    "+g.name+": "+strings.Join(g.list, "; "))
				}
			}
		}
	}
	return out
}

// shownBinding is the binding rev as the pane shows it: the card and the
// first 8 hex digits of its digest, so the line stays one row on a narrow
// pane (the whole 32-digit digest wrapped onto a row a 60x20 pane cut).
// Keys still compare the whole revision.
func shownBinding(rev string) string {
	if i := strings.LastIndexByte(rev, '#'); i >= 0 && len(rev)-i > 9 {
		return rev[:i+9]
	}
	return rev
}

// pausedPaneLines is the paused card in full.
func pausedPaneLines(p vm.Paused, rev string, stopArmed bool) []string {
	out := []string{"PAUSED · " + strings.TrimPrefix(p.Title, "Paused · ")}
	if p.Cause != "" {
		out = append(out, p.Cause)
	}
	if p.Resets != "" {
		out = append(out, "Resets at "+p.Resets)
	}
	out = append(out, "", "WHAT Y DOES", strings.ReplaceAll(p.Will, "\n", " "), "", "CHOICES")
	for _, k := range p.Actions {
		label := k.Label
		if k.Key == "x" {
			label += " (asks again; work and branches are kept)"
		}
		out = append(out, keyLine(vm.Key{Key: k.Key, Label: label}, ""))
	}
	if stopArmed {
		out = append(out, "", "Press Enter in a moment to confirm Stop. Any other key cancels.")
	}
	out = append(out, "", "Bound to "+shownBinding(rev))
	if len(p.Tasks) > 0 {
		out = append(out, "", "AFFECTED TASKS")
		for _, t := range p.Tasks {
			out = append(out, strings.TrimSpace(t.Title+" · "+t.Progress+" · kept: "+t.Kept))
		}
	}
	if p.Room != "" {
		out = append(out, "Providers: "+p.Room)
	}
	if p.Run != "" {
		out = append(out, "Run: "+p.Run)
	}
	return out
}

// homeDecideKey is o on Home or on a page: decision focus on the card of the
// selected Inbox row, else on the first waiting card; with no card, it says
// so instead of typing the letter into the say line.
func (w *Workspace) homeDecideKey() {
	ui := &w.boardUI
	if !w.boardVisible() || w.anyBodyView() {
		w.setOutput("o decides a card on the Board; this view has none.", true)
		return
	}
	key := ""
	if ui.homePage == homePageInbox {
		key = w.selectedInboxDecision()
	}
	// The chosen row's decision is the card first, so its card is there
	// even where another one (the chat's question) would come first.
	w.setPreferredDecision(key)
	if _, _, ok := w.decisionFocusTarget(""); !ok {
		w.setPreferredDecision("")
		w.setOutput(noCardNote(w.boardV2()), true)
		return
	}
	w.openDecisionFocusOn("", key)
}

// noCardNote says why o has no card to open: what waits instead, if
// anything does.
func noCardNote(b vm.Board) string {
	n := b.NowLine
	if !n.FromYouOK && n.FromYou != "" && !n.ChatAsked {
		return "Nothing to decide on a card. Waiting: " + n.FromYou + "."
	}
	if n.ChatAsked {
		return "The Marshal asked you something in its chat: Enter opens it."
	}
	return "Nothing waits for you to decide."
}

// selectedInboxDecision is the decision key of the Inbox row the owner
// selected, "" when the row names no decision card.
func (w *Workspace) selectedInboxDecision() string {
	row, ok := strings.CutPrefix(w.boardUI.homePageState.sel, "inbox:")
	index, line, found := strings.Cut(row, ":")
	i, err := strconv.Atoi(index)
	if !ok || !found || err != nil {
		return ""
	}
	b := w.boardV2()
	if i < 0 || i >= len(b.Inbox.Lines) || b.Inbox.Lines[i] != line {
		// A readiness update can insert a row ahead of the selection.
		i = slices.Index(b.Inbox.Lines, line)
		if i >= 0 && slices.Contains(b.Inbox.Lines[i+1:], line) {
			return ""
		}
	}
	if i < 0 || i >= len(b.Inbox.Refs) {
		return ""
	}
	return w.inboxDecisionKey(b.Inbox.Refs[i])
}

func (w *Workspace) inboxDecisionKey(ref string) string {
	switch {
	case strings.HasPrefix(ref, v2RefOwner):
		return strings.TrimPrefix(ref, v2RefOwner)
	case strings.HasPrefix(ref, v2RefGate):
		return strings.TrimPrefix(ref, v2RefGate)
	case strings.HasPrefix(ref, v2RefInbox):
		want := strings.TrimPrefix(ref, v2RefInbox)
		for _, it := range w.boardInbox() {
			if it.Request.Key() == want {
				return inboxDecision(it).key
			}
		}
	}
	return ""
}

// hardWrap splits s into pieces of at most width cells, so a long unbroken
// word (a link) wraps instead of being truncated. Text that fits is returned
// as is.
func hardWrap(s string, width int) []string {
	if width < 1 || VisibleLen(s) <= width {
		return []string{s}
	}
	var out []string
	cur, n := []rune{}, 0
	for _, r := range s {
		if n >= width {
			out = append(out, string(cur))
			cur, n = cur[:0], 0
		}
		cur = append(cur, r)
		n++
	}
	if len(cur) > 0 {
		out = append(out, string(cur))
	}
	return out
}
