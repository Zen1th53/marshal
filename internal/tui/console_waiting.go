package tui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// What waits for the owner without being a decision card: a pause, the next
// Manual step, and inbox lines that are answered somewhere else. The Console
// shows them in the same queue as the decisions, so its count is what the
// arrows reach.
const (
	waitsPause  = "pause"
	waitsManual = "manual"
	waitsNotice = "notice"

	pauseKeepChoice     = "pause.keep"
	pauseContinueChoice = "pause.continue"
	manualTurnChoice    = "manual.turn"
	manualStepChoice    = "manual.step"
)

const (
	whereDecide = "Ctrl+K, then decide, opens it."
	whereManual = "Ctrl+K lists Build, Review, Merge and Return for each task."
	whereChat   = "F11 opens the Marshal chat."
	wherePause  = "Ctrl+K, then decide, shows every choice."
)

func whereReturn(task string) string {
	return "Return " + task + " for rework here or from Ctrl+K, or tell the Marshal to drop it."
}

// waitingIdentity binds a card to the exact words and revision it shows.
func waitingIdentity(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

func (q *attentionQueue) add(w *Workspace, card vm.Decision, where string) {
	q.addTree(w, card, where, "")
}

// addTree adds a card about the hand-in tree, whose diff the card can open.
func (q *attentionQueue) addTree(w *Workspace, card vm.Decision, where, tree string) {
	w.cleanAttentionCard(&card)
	q.ways = append(q.ways, plainCard(&card)...)
	it := console.AttentionItem{Card: card, Where: w.redactedLabel(where), Tree: tree,
		Offer: card.Kind == waitsManual || card.Kind == waitsNotice}
	if q.has(it.ID()) {
		return
	}
	q.decisions[it.ID()] = v2Decision{kind: card.Kind, key: card.Revision, card: card}
	q.items = append(q.items, it)
}

func (q *attentionQueue) has(id console.AttentionID) bool {
	_, ok := q.decisions[id]
	return ok
}

// addWaiting appends what b says waits beside the decisions already queued,
// and puts the item From you names first.
func (w *Workspace) addWaiting(q *attentionQueue, in flowIn, b vm.Board) {
	said := map[string]bool{}
	first := -1
	turn := in.manualTurn
	if b.Paused != nil {
		if z, ok := w.v2PauseFrom(in.now, in.panel, in.v); ok {
			q.pause = z
			card := vm.Decision{Kind: waitsPause, Revision: waitsPause + ":" + z.enter.binding,
				Title: b.Paused.Title, Summary: b.Paused.Cause, ChangedNote: b.Paused.Will}
			if b.Paused.Resets != "" {
				card.Lines = append(card.Lines, vm.CardLine{Text: b.Paused.Resets, Tone: vm.ToneMuted})
			}
			for _, t := range b.Paused.Tasks {
				if t.Kept != "" {
					card.Lines = append(card.Lines, vm.CardLine{Label: t.Title, Text: t.Kept, Tone: vm.ToneMuted})
				}
			}
			if turn != nil && turn.afterPause {
				// The task's own build or merge settles this pause.
				q.turn = *turn
				card.Revision += ":" + w.manualTurnIdentity(in, turn)
				card.Lines = append(card.Lines, vm.CardLine{Text: turn.ask()})
				card.Choices = []vm.Choice{{ID: manualTurnChoice, Key: "y", Label: turn.label()}}
			} else if b.Paused.Kind == pauseRework {
				for _, k := range b.Paused.Actions {
					card.Choices = append(card.Choices, vm.Choice{ID: "pause.rework", Key: k.Key, Label: k.Label})
				}
			} else if label := pausePrimaryLabel(b.Paused.Actions); label != "" {
				for _, action := range z.card.Actions {
					if z.checkers[action.Key] != "" {
						card.Choices = append(card.Choices, vm.Choice{ID: pauseContinueChoice, Value: "pause/check-" + action.Key, Key: action.Key, Label: action.Label})
					}
				}
				primary := vm.Choice{ID: pauseContinueChoice, Key: "y", Label: label}
				if z.checkers != nil {
					primary.Value = "pause/continue"
				}
				card.Choices = append(card.Choices, primary)
			}
			for _, action := range z.card.Actions {
				if action.Key == "b" {
					card.Choices = append(card.Choices, vm.Choice{ID: pauseKeepChoice, Key: "b", Label: action.Label})
				}
			}
			if b.Decision == nil {
				first = len(q.items)
			}
			where := wherePause
			if b.Paused.Kind == pauseRework || z.checkers != nil {
				where = ""
			}
			q.add(w, card, where)
			// The inbox repeats the pause in one line when nothing else waits.
			said[in.pauseAsk()] = true
		}
	}
	if turn != nil {
		said[homeAskLine(turn.ask())] = true
		if turn.broken != "" {
			said[homeAskLine(brokenAsk(turn.broken))] = true
		}
		if !turn.afterPause {
			q.turn = *turn
			card := vm.Decision{Kind: waitsManual, Revision: waitsManual + ":" + w.manualTurnIdentity(in, turn), Title: turn.ask()}
			where := ""
			if turn.broken != "" || turn.checkFailed != "" {
				where = whereReturn(turn.task)
			} else {
				card.Choices = []vm.Choice{{ID: manualTurnChoice, Key: "y", Label: turn.label()}}
			}
			if first < 0 && b.Decision == nil && said[b.NowLine.FromYou] {
				first = len(q.items)
			}
			if turn.cut && turn.refused == "" && len(card.Choices) == 1 {
				card.Choices[0].Label = "Continue"
				card.Summary = "Restart the interrupted build of " + turn.task + "."
			}
			if turn.cut && turn.refused == "" {
				for _, line := range turn.cutOff.Lines() {
					card.Lines = append(card.Lines, vm.CardLine{Text: line, Tone: vm.ToneMuted})
				}
			}
			if turn.unreviewed != "" && turn.broken == "" && turn.checkFailed == "" {
				card.Choices = []vm.Choice{{ID: manualTurnChoice, Value: "review", Key: "r", Label: "Review again"}}
				if turn.step == "merge" {
					card.Choices = append(card.Choices, vm.Choice{ID: manualTurnChoice, Key: "m", Label: turn.label()})
				}
			} else if turn.built && len(card.Choices) == 1 {
				card.Choices = append(card.Choices, vm.Choice{ID: manualTurnChoice, Value: "review", Key: "r", Label: "review " + turn.task})
			}
			if digest := returnableDigest(in, turn); digest != "" {
				q.turnDigest = digest
				card.Choices = append(card.Choices, vm.Choice{ID: manualTurnChoice, Value: "return", Key: "n", Label: "Return with a note"})
			}
			q.addTree(w, card, where, in.manualTree(turn))
		}
	}
	keys := map[string]bool{}
	for _, d := range q.decisions {
		keys[d.key] = true
	}
	plan := slices.ContainsFunc(q.items, func(it console.AttentionItem) bool { return it.Card.Kind == decisionPlan })
	covered := map[string]bool{}
	for _, d := range q.decisions {
		// A checked delivery is not among the pending requests of the inbox.
		covered[v2RefInbox+d.request.Key()] = true
	}
	for _, item := range in.v.board.Inbox {
		if plan && coveredByPlanCard(item) {
			covered[v2RefInbox+item.Request.Key()] = true
		}
	}
	notice := func(line, where string) {
		if first < 0 && b.Decision == nil && line == b.NowLine.FromYou {
			first = len(q.items)
		}
		said[line] = true
		tree := ""
		for _, t := range in.run.Tasks {
			if in.hasRun && t.ResultCommit != "" && strings.HasPrefix(line, t.PlanTaskID+mergeWaits) {
				tree = t.ResultCommit
			}
		}
		q.addTree(w, vm.Decision{Kind: waitsNotice, Revision: waitsNotice + ":" + waitingIdentity(line, tree), Title: line}, where, tree)
	}
	choosing := false
	step, stepping := manualStepCard(in)
	if stepping = stepping && b.Decision == nil && b.Paused == nil; stepping {
		// The card asks what this line says, and it has the answers.
		said[in.milestone.Now], said[homeAskLine(in.milestone.Now)] = true, true
	}
	for i, line := range b.Inbox.Lines {
		ref := ""
		if i < len(b.Inbox.Refs) {
			ref = b.Inbox.Refs[i]
		}
		switch {
		case ref == "readiness":
			card, ok := w.plannerCard(in.now)
			if !ok {
				notice(line, "")
				break
			}
			if first < 0 && b.Decision == nil && line == b.NowLine.FromYou {
				first = len(q.items)
			}
			said[line], choosing = true, true
			q.add(w, card, "")
		case ref != "":
			if key := w.inboxDecisionKey(ref); !covered[ref] && !keys[key] {
				notice(line, whereDecide)
			}
		case !said[line]:
			where := ""
			if in.hasRun && !b.Inbox.Fallback && line != homeAskLine(in.signInExpired) {
				where = whereManual
			}
			notice(line, where)
		}
	}
	if !choosing && (w.plannerAsked().asked || w.marshalStartWhy.Load() != nil) {
		// The saved Marshal cannot work now; the inbox has no line for that.
		if card, ok := w.plannerCard(in.now); ok {
			q.add(w, card, "")
		}
	}
	if stepping {
		if first < 0 {
			first = len(q.items)
		}
		q.add(w, step, "")
	}
	if from := strings.TrimSpace(b.NowLine.FromYou); from != "" && !b.NowLine.FromYouOK && b.Decision == nil && b.Paused == nil && !said[from] {
		where := ""
		if b.NowLine.ChatAsked {
			where = whereChat
		}
		notice(from, where)
	}
	if first > 0 {
		it := q.items[first]
		q.items = slices.Insert(slices.Delete(q.items, first, first+1), 0, it)
	}
}

// manualStepCard asks which stage of a Manual goal comes next. The words of the
// Now line name commands; the card has an answer for each.
func manualStepCard(in flowIn) (vm.Decision, bool) {
	m := in.milestone
	if !in.manual || in.hasRun || m == nil || !m.OwnerTurn || m.Now != manualNextStep && m.Now != manualSavedStep {
		return vm.Decision{}, false
	}
	card := vm.Decision{Kind: waitsManual, Title: "What comes next for your goal?", Summary: cleanBoard(in.goalText)}
	stages := []struct{ stage, label string }{
		{"plan", "Draft the requirements and design"}, {"architecture", "Draft the architecture"}, {"tasks", "Plan the tasks"},
	}
	if m.Now == manualSavedStep {
		card.Title = "Requirements and design are saved. What comes next?"
		stages = stages[1:]
	}
	for i, s := range stages {
		card.Choices = append(card.Choices, vm.Choice{ID: manualStepChoice, Value: s.stage, Key: strconv.Itoa(i + 1), Label: s.label})
	}
	card.Revision = waitsManual + ":" + waitingIdentity(in.goal.ID, strconv.FormatInt(int64(in.goal.Revision), 10), m.Now)
	return card, true
}

// returnableDigest binds a Return to the hand-in on the card, "" when there is
// none to send back.
func returnableDigest(in flowIn, turn *manualTurn) string {
	i := manualTaskIndex(in.run, turn.task)
	if i < 0 || turn.step != "merge" && turn.step != "review" {
		return ""
	}
	if s := in.run.Tasks[i].State; s != marshal.HandedIn && s != marshal.Accepted {
		return ""
	}
	return app.TaskCommandDigest(in.run.Tasks[i])
}

// manualTurnIdentity changes with the hand-in, the checked merge or the words
// of the step, so an answer never runs a step the owner has not read.
func (w *Workspace) manualTurnIdentity(in flowIn, t *manualTurn) string {
	digest := ""
	for _, task := range in.run.Tasks {
		if task.PlanTaskID == t.task {
			digest = app.TaskCommandDigest(task)
		}
	}
	return waitingIdentity(t.runID, t.step, t.task, digest, strconv.Itoa(in.v.manualMerges[t.task].Attempt), t.ask())
}

// deferredCard restores a decision the owner set aside, without deciding it.
func deferredCard(d v2Decision) v2Decision {
	label := "Show delivery actions"
	if d.kind == decisionPlan {
		label = "Show plan approval"
	}
	d.deliveryDeferred = true
	d.card.Actions = []vm.Key{{Key: "⏎/y", Label: label}}
	return d
}

// submitWaiting runs the choices that share the Board's own handlers. Their
// outcome is the Board's answer, shown above the prompt, and the card stays
// until the Board says the step is settled.
func (a *consoleAttention) submitWaiting(q attentionQueue, id console.AttentionID, d v2Decision, choice vm.Choice, note string) (console.AttentionResult, bool) {
	w := a.w
	switch choice.ID {
	case "pause.rework", manualTurnChoice, manualStepChoice, pauseContinueChoice, pauseKeepChoice, "change.apply", "change.keep", "change.release", "card.choose", "requirements.confirm", console.PlannerChoice:
		if w.commandBusy.Load() {
			return console.AttentionResult{Feedback: "A command is still running on the Board; try again when it finishes."}, true
		}
	}
	switch choice.ID {
	case manualTurnChoice:
		turn := q.turn
		switch choice.Value {
		case "review":
			turn.step = "review"
		case "return":
			target, digest := turn.runID+"/"+turn.task, q.turnDigest
			if note == "" {
				note = "Please revise this hand-in before another review."
			}
			w.runCommandFunc(w.workers.context(), "/marshal return "+target, func(ctx context.Context) (string, error) {
				record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), turn.runID)
				if err != nil {
					return "", err
				}
				idx := manualTaskIndex(record.Value, turn.task)
				if idx < 0 || app.TaskCommandDigest(record.Value.Tasks[idx]) != digest {
					return "", errCardGone
				}
				ctx = context.WithValue(ctx, marshalRunRequestKey{}, marshalRunRequest{ID: uuid.NewString(), Revision: record.Revision, TaskDigest: digest})
				return w.marshalReturn(ctx, []string{target, note})
			})
			return console.AttentionResult{}, true
		}
		w.runManualTurn(w.workers.context(), &turn)
	case manualStepChoice:
		w.runCommand(w.workers.context(), "/marshal "+choice.Value)
	case pauseKeepChoice:
		w.runPauseAction("pause/keep", q.pause)
	case "pause.rework":
		if choice.Key == "d" {
			if a.fullReason == id {
				a.fullReason = console.AttentionID{}
			} else {
				a.fullReason = id
			}
		} else if choice.Key == "t" && w.homeConsoleStatus() != nil {
			if c := w.homeConsoleStatus(); c.keys {
				w.consoleType(c)
			}
		} else if choice.Key == "k" {
			text, err := w.dropPausedTask(w.workers.context(), q.pause)
			if err != nil {
				return console.AttentionResult{Feedback: err.Error()}, true
			}
			w.setOutput(text, false)
		} else {
			w.runPauseAction(webboard.PauseOp(choice.Key), q.pause)
		}
	case pauseContinueChoice:
		w.runPauseAction(firstSet(choice.Value, "pause/continue"), q.pause)
	case console.PlannerChoice:
		if c := w.homeConsoleStatus(); c != nil && c.focus != nil && c.focus.keys {
			w.consoleType(c)
		}
		w.choosePlanner(choice.Value)
	case "change.apply", "change.keep", "change.release":
		if w.changeApplying() {
			return console.AttentionResult{Feedback: "The change is being applied; wait for it to settle."}, true
		}
		w.clickChange(strings.TrimPrefix(choice.ID, "change."))
	case "requirements.confirm":
		if err := w.confirmRequirementsCard(d); stillInHost(err) != nil {
			return a.waitForHost(id, stillInHost(err)), true
		} else if err != nil {
			return console.AttentionResult{Feedback: err.Error()}, true
		}
	case webOpenChoice:
		openWebKeyNow(w)
	case "architecture.open":
		key := d.key
		w.settleKey(a.event, func() {
			if current, ok := w.attentionQueue().gate(key); ok {
				w.openArchitectureGate(current)
			}
		})
	case "card.choose":
		if d.kind == decisionAsk {
			return console.AttentionResult{}, false
		}
		if !w.clickOwnerRef(choice.Value) {
			return console.AttentionResult{Feedback: "The Board did not take that choice now. Nothing was done."}, true
		}
	default:
		return console.AttentionResult{}, false
	}
	w.requestRepaint()
	return console.AttentionResult{}, true
}

func (q attentionQueue) gate(key string) (ownerGate, bool) {
	for _, d := range q.decisions {
		if d.kind == decisionArchitecture && d.key == key {
			return d.gate, true
		}
	}
	return ownerGate{}, false
}

// waitingAnswerNote is y or n on Home while the Console's card cannot take it.
func (w *Workspace) waitingAnswerNote(kind string) bool {
	c := w.homeConsoleStatus()
	if c == nil {
		return false
	}
	switch kind {
	case "paused", "delivery", decisionRequirements, "manual":
		note := "Nothing was done. Press the key the waiting card shows."
		if c.panels != nil && c.panels.Open() {
			note = "The waiting card is behind the open panel. Close it, then press the key the card shows."
		}
		w.setOutput(note, true)
		return true
	}
	return false
}

func (w *Workspace) queueNow(boards []vm.Board) (flowIn, vm.Board) {
	in := w.flowInputs()
	in.now = time.Now()
	if len(boards) > 0 {
		return in, boards[0]
	}
	return in, w.boardV2()
}
