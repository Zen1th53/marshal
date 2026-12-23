package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// decisionWorkerLimit asks what to do with a Manual step whose provider or
// model has no limit left. Marshal moves nothing by itself in Manual.
const decisionWorkerLimit = "worker-limit"

// Its choices have their own ids: there are three, and no yes or no.
const (
	workerLimitRetry = "worker-limit.retry"
	workerLimitMove  = "worker-limit.move"
	workerLimitWait  = "worker-limit.wait"
	workerLimitStop  = "worker-limit.stop"
)

// limitWaitGrace lets a provider's own clock pass its reset before the step
// that waited for it starts again.
const limitWaitGrace = time.Minute

var errWorkerLimitChanged = errors.New("the question about the limit changed; look at the card again")

// limitQuestion is the question a card shows. task is empty for the final
// check of the run.
type limitQuestion struct {
	run, task string
	ask       marshal.LimitAsk
}

func limitQuestions(p *MarshalPanel) []limitQuestion {
	if p == nil || p.RunID == "" {
		return nil
	}
	var out []limitQuestion
	add := func(task string) {
		if ask := p.run.OpenLimitAsk(task); ask != nil {
			out = append(out, limitQuestion{run: p.RunID, task: task, ask: *ask})
		}
	}
	for _, t := range p.run.Tasks {
		add(t.PlanTaskID)
	}
	add("")
	return out
}

func workerLimitDecisions(p *MarshalPanel, now time.Time) []v2Decision {
	var out []v2Decision
	for _, q := range limitQuestions(p) {
		if q.ask.Answer == "" {
			out = append(out, workerLimitDecision(q, now))
		}
	}
	return out
}

func workerLimitDecision(q limitQuestion, now time.Time) v2Decision {
	ask, step := q.ask, cleanBoard(q.ask.Step(q.task))
	from := cleanBoard(app.ProviderDisplayName(ask.From))
	c := vm.Decision{
		Kind:    decisionWorkerLimit,
		Title:   cleanBoard(app.LimitAskCause(ask)),
		Summary: "The " + step + " stopped. Marshal moved nothing.",
	}
	wait, waits := "Wait", "Wait: "+from+" named no reset time, so start the "+step+" again when you want."
	if ask.Unreadable {
		c.Summary = "The " + step + " on " + from + " did not start."
		c.ChangedNote = "Go on now retries without a usage reading. Wait longer checks again in about six minutes. Stop keeps your work and cancels the retry."
		c.Actions = []vm.Key{{Key: "r", Label: "Go on now"}, {Key: "w", Label: "Wait longer"}, {Key: "x", Label: "Stop"}}
	} else if !ask.ResetAt.IsZero() {
		at := app.LimitResetTime(ask.ResetAt, now)
		c.Lines = append(c.Lines, vm.CardLine{Label: "Reset", Text: at})
		wait, waits = "Wait for the reset at "+at, "Wait: the "+step+" starts again on "+from+" after the reset."
	}
	if !ask.Unreadable {
		if ask.To != "" {
			to := cleanBoard(app.LimitMoveTarget(ask))
			c.Actions = append(c.Actions, vm.Key{Key: "y", Label: "Move to " + to})
			waits = "Move: only the " + step + " goes to " + to + ". " + waits
		} else {
			c.Lines = append(c.Lines, vm.CardLine{Text: "No other provider that is turned on can take it now.", Tone: vm.ToneMuted})
		}
		c.ChangedNote = waits + " Stop: it does not start again by itself. Work done so far is kept."
		c.Actions = append(c.Actions, vm.Key{Key: "w", Label: wait}, vm.Key{Key: "x", Label: "Stop"})
	}
	return v2Decision{kind: decisionWorkerLimit, key: decisionWorkerLimit + ":" + q.run + "/" + q.task + "/" + ask.ID, card: c, limit: &q}
}

func workerLimitChoice(key string) string {
	switch key {
	case "r":
		return workerLimitRetry
	case "y":
		return workerLimitMove
	case "w":
		return workerLimitWait
	case "x":
		return workerLimitStop
	}
	return ""
}

// ownKeyChoice is the choice id a key stands for on a card that is no yes or
// no, "" for another card or key.
func ownKeyChoice(revision, key string) string {
	switch kind, _, _ := strings.Cut(revision, ":"); kind {
	case decisionOldWorkers:
		return oldWorkersChoice(key)
	case decisionWorkerLimit:
		return workerLimitChoice(key)
	}
	return ""
}

func (w *Workspace) handleOwnKeyCard(event KeyEvent, revision string) bool {
	if strings.HasPrefix(revision, decisionWorkerLimit+":") {
		return w.handleWorkerLimitKey(event, revision)
	}
	return w.handleOldWorkersKey(event, revision)
}

func (w *Workspace) handleWorkerLimitKey(event KeyEvent, revision string) bool {
	if event.Type != KeyRune {
		return false
	}
	choice := workerLimitChoice(string(event.Rune))
	if choice == "" {
		return false
	}
	if event.Burst {
		return true
	}
	w.settleKey(event, func() {
		text, err := w.decideWorkerLimit(revision, choice)
		if errors.Is(err, errWorkerLimitChanged) {
			w.reofferOwnerCard()
		} else if err != nil {
			w.memoryAnswer("Decision failed: "+err.Error(), true)
		} else if text != "" {
			w.memoryAnswer(text, false)
		}
	})
	return true
}

// decideWorkerLimit carries out the owner's choice on exactly the question
// the card with this revision showed. The host does it for every window.
func (w *Workspace) decideWorkerLimit(revision, choice string) (string, error) {
	if w.attachedWindow() {
		return w.pressInHost(hostCardPress{Kind: pressWorkerLimit, Revision: revision, Choice: choice})
	}
	defer w.requestRepaint()
	var q *limitQuestion
	for _, d := range workerLimitDecisions(w.workFlowPanel(w.GetUIState()), time.Now()) {
		if w.decisionRevision(d) == revision {
			q = d.limit
		}
	}
	answer, known := map[string]string{workerLimitMove: marshal.LimitMove, workerLimitWait: marshal.LimitWait, workerLimitStop: marshal.LimitStop}[choice]
	if q == nil || (!known && choice != workerLimitRetry) {
		return "", errWorkerLimitChanged
	}
	ctx := w.workers.context()
	service, _, _, err := w.marshalService(ctx, q.run)
	if err != nil {
		return "", err
	}
	owner, err := w.manualOwner(ctx)
	if err != nil {
		return "", err
	}
	if choice == workerLimitRetry {
		retry, err := w.runtime.RetryUnreadableLimit(owner, service, q.run, q.task, q.ask.ID)
		if err != nil {
			return "", err
		}
		w.refreshLimitRun(ctx, q.run)
		w.startLimitStep(retry, *q, "")
		return "Retrying the " + q.ask.Step(q.task) + " without a usage reading.", nil
	}
	ask, err := w.runtime.AnswerLimitAsk(owner, service, q.run, q.task, q.ask.ID, answer)
	if errors.Is(err, app.ErrLimitAskChanged) {
		return "", errWorkerLimitChanged
	}
	if err != nil {
		return "", err
	}
	w.refreshLimitRun(ctx, q.run)
	step := ask.Step(q.task)
	switch choice {
	case workerLimitMove:
		w.startLimitStep(w.workers.context(), *q, ask.To)
		return "The " + step + " goes to " + app.LimitMoveTarget(ask) + ".", nil
	case workerLimitWait:
		if ask.Unreadable {
			return "Marshal will try again in about six minutes.", nil
		}
		if ask.ResetAt.IsZero() {
			return "The " + step + " waits. Start it again when you want.", nil
		}
		return "The " + step + " starts again after " + app.LimitResetTime(ask.ResetAt, time.Now()) + ".", nil
	}
	return "Stopped. Nothing was moved, and the work done so far is kept.", nil
}

// refreshLimitRun shows the run as the answer left it.
func (w *Workspace) refreshLimitRun(ctx context.Context, id string) {
	record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), id)
	if err != nil {
		return
	}
	m := w.marshalSession()
	m.mu.Lock()
	provider := m.provider
	m.mu.Unlock()
	w.marshalPublish(m, id, newMarshalPanel(id, provider, record.Value, manualWaitsNote))
}

// startLimitStep starts the stopped step again in the background, with
// the authority of ctx or, for the owner's own order, the owner's. reviewer names the provider of a review that moved.
func (w *Workspace) startLimitStep(ctx context.Context, q limitQuestion, reviewer string) {
	stage := q.ask.Stage
	if app.IsWaitedStep(ctx) {
		stage = q.ask.WaitedStage()
	}
	if !w.startBackground(ctx, func(ctx context.Context) {
		record, err := w.store.GetMarshalRun(ctx, w.runtime.ProjectID(), q.run)
		digest := ""
		if err == nil && q.ask.Stage == "review" {
			if reviewer != "" {
				ctx = app.WithManualReviewProvider(ctx, reviewer)
			}
			if i := manualTaskIndex(record.Value, q.task); i >= 0 {
				digest = app.TaskCommandDigest(record.Value.Tasks[i])
			}
		}
		reply := ""
		if err == nil {
			reply, err = w.runTargetedManualCommand(ctx, q.run, stage, q.task, record.Revision, digest)
		}
		var again *app.LimitAskError
		switch {
		case errors.As(err, &again): // the new card says it
		case app.StartsByItself(ctx) && limitStepBusy(err): // waits on, tried again
			if service, _, _, serviceErr := w.marshalService(ctx, q.run); serviceErr == nil {
				w.askLimitAgain(service, q, marshal.LimitWait)
			}
		case err != nil:
			w.RecordActivity("The " + q.ask.Step(q.task) + " did not start: " + firstLine(w.redactedLabel(err.Error())))
		case reply != "":
			w.RecordActivity(firstLine(reply))
		}
		w.requestRepaint()
	}) {
		w.RecordActivity("The " + q.ask.Step(q.task) + " did not start: Marshal is closing.")
	}
}

// resumeLimitWaits is startLimitWaits, set at start: the cards are read by the
// key table, and a step that starts uses that table.
var resumeLimitWaits func(*Workspace, *MarshalPanel, time.Time)

func init() { resumeLimitWaits = (*Workspace).startLimitWaits }

// startLimitWaits starts each step whose owner chose to wait, once its reset
// has passed. It does so once per question.
func (w *Workspace) startLimitWaits(p *MarshalPanel, now time.Time) {
	if w.attachedWindow() || w.runtime == nil || !w.runtime.IsLifecycleOwner() {
		return
	}
	for _, q := range limitQuestions(p) {
		if q.ask.Answer != marshal.LimitWait || q.ask.ResetAt.IsZero() || now.Before(q.ask.ResetAt.Add(limitWaitGrace)) {
			continue
		}
		s := w.v2CardState()
		s.mu.Lock()
		started := s.limitResumed[q.ask.ID]
		if !started {
			if s.limitResumed == nil {
				s.limitResumed = map[string]bool{}
			}
			s.limitResumed[q.ask.ID] = true
		}
		s.mu.Unlock()
		if started {
			continue
		}
		w.startBackground(w.workers.context(), func(ctx context.Context) {
			service, step, stopped, err := w.endLimitWait(ctx, q)
			if err == nil {
				var again sync.Once
				w.startLimitStep(app.WithStopCheck(step, func() bool {
					if !stopped() {
						return false
					}
					again.Do(func() { w.askLimitAgain(service, q, "") })
					return true
				}), q, "")
			} else if !errors.Is(err, app.ErrLimitAskChanged) {
				s.mu.Lock()
				delete(s.limitResumed, q.ask.ID) // busy: tried again
				s.mu.Unlock()
			}
		})
	}
}

// endLimitWait releases a step after its reset and gives the authority to start
// it, which is not the owner's. A Stop that is being carried out
// comes first and takes the wait back; stopped reports one that came later.
func (w *Workspace) endLimitWait(ctx context.Context, q limitQuestion) (*app.MarshalService, context.Context, func() bool, error) {
	service, _, _, err := w.marshalService(ctx, q.run)
	if err != nil {
		return nil, nil, nil, err
	}
	w.cmd.workControlMu.Lock()
	defer w.cmd.workControlMu.Unlock()
	stops := w.cmd.stops.Load()
	step, err := w.runtime.EndLimitWait(ctx, service, q.run, q.task, q.ask.ID)
	return service, step, func() bool { return w.cmd.stops.Load() != stops }, err
}

// limitStepBusy reports that another step held the run, so nothing started.
func limitStepBusy(err error) bool {
	var review *app.ManualReviewWait
	return errors.As(err, &review) || errors.Is(err, app.ErrManualRunBusy)
}

// askLimitAgain puts back the question of a step that was released and did not
// start. The step can still hold the run, so this waits for its end.
func (w *Workspace) askLimitAgain(service *app.MarshalService, q limitQuestion, answer string) {
	q.ask.Answer = answer
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		if err := w.runtime.AskLimitAgain(ctx, service, q.run, q.task, q.ask); err != nil {
			w.RecordActivity("The " + q.ask.Step(q.task) + " did not start, and its card could not be shown again: " + firstLine(w.redactedLabel(err.Error())))
			return
		}
		w.refreshLimitRun(ctx, q.run)
		w.requestRepaint()
	})
}

// takeBackLimitWaits is Stop for the steps that wait for a reset, of the
// session's run and of the one the Board shows: the card stands there.
func (w *Workspace) takeBackLimitWaits(ctx context.Context, service *app.MarshalService, runID string) ([]string, error) {
	if service == nil || w.runtime == nil || !w.runtime.IsLifecycleOwner() {
		return nil, nil
	}
	runs := []string{runID}
	if p := w.workFlowPanel(w.GetUIState()); p != nil && p.RunID != runID {
		runs = append(runs, p.RunID)
	}
	var steps []string
	var failures error
	for _, id := range runs {
		if id == "" {
			continue
		}
		back, err := w.runtime.TakeBackLimitWaits(ctx, service, id)
		if err != nil {
			failures = errors.Join(failures, fmt.Errorf("a step still waits for its reset and would start by itself; use Stop again: %w", err))
		}
		if len(back) != 0 {
			steps = append(steps, back...)
			w.refreshLimitRun(ctx, id)
		}
	}
	return steps, failures
}
