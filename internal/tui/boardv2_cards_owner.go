package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The owner cards as Board v2 decision cards: the changed-files guard, the
// "what next?" card of a closed run, the Marshal's question, the
// requirements card and the mid-run change. Each is the classic inbox card
// (board_guard.go, board_next.go, board_ask.go, board_requirements.go,
// board_change.go) drawn over the dimmed Board: the same facts, the same
// keys and the same click actions. A key goes to the classic card's own key
// handler and a click on a chip or a line to its own click handler, so the
// card does exactly what the classic one does (handleV2OwnerKey,
// v2OwnerHit).

// Owner card kinds, after the decision kinds.
const (
	decisionGuard        = "guard"
	decisionNext         = "next"
	decisionAsk          = "ask"
	decisionRequirements = "requirements"
	decisionChange       = "change"
)

// ownerCardKind reports whether kind is one of the owner cards.
func ownerCardKind(kind string) bool {
	switch kind {
	case decisionGuard, decisionNext, decisionAsk, decisionRequirements, decisionChange:
		return true
	}
	return false
}

// ownerCardOrder is the stable Inbox order for the classic owner cards.
// The shared From-you selector separately ranks them by urgency.
var ownerCardOrder = [...]string{decisionGuard, decisionAsk, decisionRequirements, decisionChange, decisionNext}

// ownerCardsOpen is which owner cards are open, by kind.
type ownerCardsOpen struct{ guard, next, ask, req, change bool }

// kinds is the open cards' kinds in ownerCardOrder.
func (o ownerCardsOpen) kinds() []string {
	open := map[string]bool{decisionGuard: o.guard, decisionNext: o.next, decisionAsk: o.ask, decisionRequirements: o.req, decisionChange: o.change}
	var out []string
	for _, k := range ownerCardOrder {
		if open[k] {
			out = append(out, k)
		}
	}
	return out
}

// v2OwnerCards is every owner card open now, in ownerCardOrder.
func (w *Workspace) v2OwnerCards() []v2Decision {
	enter := "⏎"
	if w.boardStopWaiting() {
		// A stopped run takes Enter, as on the classic card: the button
		// is clicked, not keyed.
		enter = "click"
	}
	out := w.ownOwnerCards(enter, true)
	if w.attachedWindow() {
		for _, d := range w.attached.decisions() {
			if ownerCardKind(d.kind) {
				out = append(out, d)
			}
		}
	}
	return out
}

// ownOwnerCards are the owner cards that this Board raised itself. withUndo
// also shows the undo that is being asked about here.
func (w *Workspace) ownOwnerCards(enter string, withUndo bool) []v2Decision {
	alert, prefix, armed, undo := w.guardPaint()
	if !withUndo {
		armed, undo = false, guardUndo{}
	}
	next, ask, req, change := w.currentNext(), w.currentAsk(), w.currentReq(), w.currentChange()
	var out []v2Decision
	for _, kind := range (ownerCardsOpen{guard: alert != nil, next: next != nil, ask: ask != nil, req: req != nil, change: change != nil}).kinds() {
		switch kind {
		case decisionGuard:
			out = append(out, guardDecision(alert, prefix, armed, undo))
		case decisionNext:
			out = append(out, nextDecision(*next))
		case decisionAsk:
			out = append(out, askDecision(*ask))
		case decisionRequirements:
			out = append(out, requirementsDecision(*req, enter))
		case decisionChange:
			out = append(out, changeDecision(*change, w.changeRun(change.runID), enter))
		}
	}
	return out
}

func ownerCardKey(kind, id string, at time.Time) string {
	return kind + ":" + id + strconv.FormatInt(at.UnixNano(), 10)
}

func (c askCard) decisionKey() string {
	return "ask:" + c.ID + ":" + c.Launch + ":" + strconv.FormatInt(c.Revision, 10)
}

// ownerAction is one chip of an owner card and what a click on it reaches.
type ownerAction struct{ key, label, ref string }

func (d *v2Decision) setActions(as ...ownerAction) {
	d.card.Actions, d.card.Refs = nil, nil
	for _, a := range as {
		d.card.Actions = append(d.card.Actions, vm.Key{Key: a.key, Label: a.label})
		d.card.Refs = append(d.card.Refs, a.ref)
	}
}

// guardDecision is the changed-files alert: which files changed and who
// changed them, keep or undo; while the undo is armed, what it would do.
func guardDecision(a *guardAlert, prefix string, armed bool, u guardUndo) v2Decision {
	c := vm.Decision{Kind: decisionGuard, Title: "Guard · project files changed outside a run", Summary: "workers should implement; the Marshal was told not to"}
	if a.byMarshal {
		c.Title = "Guard · the Marshal changed project files"
		c.Summary = "only workers may change them; undo is recommended"
	}
	onlyAllowed := len(a.paths) > 0 && len(a.allowed) == len(a.paths)
	if onlyAllowed {
		c.Summary = "you allowed these files, and they changed again since; undo leaves them"
	}
	if a.answered != "" {
		c.ChangedNote = "you answered “" + cleanBoard(a.answered) + "”; nothing is undone yet"
	}
	const shown = 6
	for i, p := range a.paths {
		if i == shown {
			c.Lines = append(c.Lines, vm.CardLine{Text: fmt.Sprintf("and %d more", len(a.paths)-shown), Tone: vm.ToneMuted})
			break
		}
		note := ""
		if a.allowed[p] && !onlyAllowed {
			note = " (you allowed it; undo leaves it)"
		}
		if prefix != "" {
			p = strings.TrimPrefix(p, prefix+"/")
		}
		c.Lines = append(c.Lines, vm.CardLine{Text: cleanBoard(p) + note})
	}
	d := v2Decision{kind: decisionGuard, key: ownerCardKey(decisionGuard, "", a.at), card: c}
	if armed {
		var what []string
		if n := len(u.remove); n > 0 {
			what = append(what, fmt.Sprintf("delete %d new %s", n, plural(n, "file", "files")))
		}
		if n := len(u.restore); n > 0 {
			what = append(what, fmt.Sprintf("restore %d to HEAD", n))
		}
		d.askUndo("undo: " + strings.Join(what, ", ") + ", nothing else?")
		return d
	}
	if onlyAllowed {
		d.setActions(ownerAction{"K", "keep", "guard:K"})
		return d
	}
	undo := "undo"
	if a.byMarshal {
		undo = "undo (recommended)"
	}
	d.setActions(ownerAction{"u", undo, "guard:u"}, ownerAction{"K", "keep", "guard:K"})
	return d
}

// askUndo turns the changed-files card into the question whether to undo.
func (d *v2Decision) askUndo(question string) {
	d.card.Lines = append(slices.Clone(d.card.Lines), vm.CardLine{Text: question, Tone: vm.ToneWarn})
	d.card.Corner = "esc cancel"
	d.setActions(ownerAction{"⏎", "undo", "guard:u"}, ownerAction{"esc", "cancel", "guard:n"})
}

// nextDecision is the "what next?" card of a closed run: the runtime's
// counts and the keys for the next goal.
func nextDecision(c nextCard) v2Decision {
	d := v2Decision{kind: decisionNext, key: "next:" + c.RunID, card: vm.Decision{
		Kind: decisionNext, Title: "What next?", Corner: "run done", Summary: c.line(),
		Lines: []vm.CardLine{{Text: "Nothing starts until you give the next goal.", Tone: vm.ToneMuted}},
	}}
	d.setActions(ownerAction{"⏎", "new goal", "next:n"}, ownerAction{"d", "details on Web", "next:d"}, ownerAction{"q", "quit", "next:q"})
	return d
}

// askDecision numbers the Marshal's answers in the order they were offered.
func askDecision(c askCard) v2Decision {
	q := cleanBoard(strings.Join(strings.Fields(c.Question), " "))
	d := v2Decision{kind: decisionAsk, key: c.decisionKey(), card: vm.Decision{
		Binding: c.ID + ":" + c.Launch + ":" + strconv.FormatInt(c.Revision, 10),
		Kind:    decisionAsk, Title: "Marshal asks · " + firstLine(c.Question),
		Summary: "your answer goes to the Marshal chat as your own message",
		Lines:   []vm.CardLine{{Text: q}},
	}}
	if c.guard != nil {
		d.card.ChangedNote = "it decides the changed files"
	}
	if c.answerPending() {
		d.card.AnswerPending = true
		d.card.Summary = askAnswerWaiting
		d.card.Lines = append(d.card.Lines, vm.CardLine{Label: "Saved answer", Text: c.RequestReceipt.Label})
		return d
	}
	var as []ownerAction
	for i, ch := range c.Choices {
		as = append(as, ownerAction{string(askChoiceDigit(i)), ch.Label, "ask:" + strconv.Itoa(i)})
	}
	d.setActions(as...)
	return d
}

// requirementsDecision shows the included requirements, each with
// its source: Enter confirms all, s types a correction (or a click on the
// line corrects that one).
func requirementsDecision(c reqCard, enter string) v2Decision {
	filled, total := c.filled(), c.total()
	d := v2Decision{kind: decisionRequirements, key: ownerCardKey(decisionRequirements, "", c.At), requirements: &c, card: vm.Decision{
		Kind: decisionRequirements, Title: fmt.Sprintf("Confirm requirements · %d of %d", filled, total),
		Summary: "the Marshal filled these from the code and memory",
	}}
	if blank := total - filled; blank > 0 {
		d.card.ChangedNote = fmt.Sprintf("%d blank: it asks them one at a time", blank)
	}
	for i, l := range c.Lines[:total] {
		line := vm.CardLine{Key: l.Line, Label: reqLabels[i], Text: cleanBoard(l.Text), Note: "· " + cleanBoard(l.Source), Ref: "requirements:" + l.Line}
		if l.Text == "" {
			line.Text, line.Note, line.Tone = "—", "· (to ask)", vm.ToneMuted
		}
		d.card.Lines = append(d.card.Lines, line)
	}
	d.setActions(ownerAction{enter, "confirm all", "requirements:enter"}, ownerAction{"s", "type a correction", "requirements:edit"})
	return d
}

// changeRun is the run on the panel when it is the change card's run.
func (w *Workspace) changeRun(runID string) *marshal.Run {
	if p := w.marshalPanel(); p != nil && p.RunID == runID && p.run.PlanID != "" {
		return &p.run
	}
	return nil
}

// changeDecision is the owner's mid-run change: what the hold paused, apply
// it or keep the current goal; or the owner's own hold and its release.
func changeDecision(c changeCard, run *marshal.Run, enter string) v2Decision {
	d := v2Decision{kind: decisionChange, key: ownerCardKey(decisionChange, c.runID+":", c.at), card: vm.Decision{Kind: decisionChange}}
	switch {
	case c.ownerHold():
		d.card.Title = "Change · held by you"
		d.card.Summary = ownerHoldHeadline(c.held)
		d.setActions(ownerAction{"x", "release the hold", "change:release"})
	case c.timedOut:
		d.card.Title = "Change · the run could not pause"
		d.card.Summary = "I couldn't pause the run to apply the change. Press Enter to try again."
		d.setActions(ownerAction{enter, "try again", "change:apply"})
	case c.applying:
		d.card.Title = "Change · applying"
		d.card.Corner = "wait"
		d.card.Summary = "Applying your change…"
	default:
		d.card.Title = "Change · apply it or keep the current goal"
		d.card.Summary = changeHoldHeadline(c.tally(run))
		d.card.Lines = []vm.CardLine{{Text: changeChoiceLine(c.tally(run)), Tone: vm.ToneMuted}}
		d.setActions(ownerAction{enter, "apply this change", "change:apply"}, ownerAction{"k", "keep the current goal", "change:keep"})
	}
	return d
}

// handleV2OwnerKey is an owner card's keys: the classic card's own key
// handler takes them first; Esc it does not take puts the card off
// ("later") while it waits, and the inbox still lists it.
func (w *Workspace) handleV2OwnerKey(event KeyEvent, d v2Decision) bool {
	var took bool
	if w.attachedWindow() && carriedCard(d.kind) && w.handleHostedCardKey(event, d) {
		return true
	}
	switch d.kind {
	case decisionGuard:
		took = w.handleGuardKey(event)
	case decisionNext:
		took = w.handleNextKey(event)
	case decisionAsk:
		took = w.handleAskKey(event)
	case decisionRequirements:
		if event.Type == KeyEnter || isRune(event, 'y') {
			if !event.Burst {
				if err := w.confirmRequirementsCard(d); err != nil {
					w.sayPressFailed("", err)
				}
			}
			return true
		}
		took = w.handleRequirementsKey(event)
	case decisionChange:
		took = w.handleChangeKey(event)
	}
	if took {
		return true
	}
	if event.Type == KeyEsc {
		w.dismissV2Card(d.key)
		return true
	}
	return false
}

// v2OwnerHit is the classic region an owner card's chip or line reference
// stands for ("ask:1", "requirements:c", "guard:K"), so a click runs the
// classic card's click handler; false for none.
func v2OwnerHit(out boardHit, ref string) (boardHit, bool) {
	kind, id, ok := strings.Cut(ref, ":")
	if !ok || id == "" {
		return out, false
	}
	switch kind {
	case decisionAsk:
		out.kind = hitAsk
	case decisionRequirements:
		out.kind = hitRequirements
	case decisionChange:
		out.kind = hitChange
	case decisionNext:
		out.kind = hitNext
	case decisionGuard:
		out.kind, out.action = hitGuard, rune(id[0])
		id = "guard"
	default:
		return out, false
	}
	out.id = id
	return out, true
}
