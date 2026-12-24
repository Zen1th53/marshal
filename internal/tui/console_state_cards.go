package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
)

// Two states the owner gets a card for, though nothing is asked: the Marshal's
// engine is close to its limit, and a Manual run was delivered. Both are
// raised by the Board that has the work and shown on every screen.

const (
	// decisionLimitLow offers to go on with another engine. Marshal never
	// changes the engine by itself.
	decisionLimitLow = "limit-low"
	// decisionFinished says that a Manual run is done, until the owner has
	// seen it or the next run begins.
	decisionFinished = "finished"

	limitLowContinue = "limit-low.continue"
	limitLowWait     = "limit-low.wait"
	finishedSeen     = "finished.seen"

	// limitLowLeft is the percent left at which the card appears.
	limitLowLeft  = 10
	limitLowEvery = 2 * time.Second
	// Finding a ready engine reads the providers' files, so it is done less often.
	nextEngineEvery = time.Minute
	// A provider's reset time moves a little from one reading to the next.
	sameReset = time.Hour
)

// quietCard reports a card that keeps nothing waiting: it comes after every
// other one and leaves the panel keys and the chat's Enter alone.
func quietCard(kind string) bool {
	return kind == decisionLimitLow || kind == decisionFinished || kind == decisionAdapter
}

var errStateCardGone = errors.New("the card changed; look at it again")

// limitLow is one window of the Marshal's engine that is nearly used up, and
// the engine to go on with, "" when none is ready.
type limitLow struct {
	provider, window string
	resets           time.Time
	left             int
	next             string
	nextKnown        bool
}

func (l limitLow) same(o limitLow) bool {
	return l.provider == o.provider && l.window == o.window && l.resets.Sub(o.resets).Abs() < sameReset
}

type finishedCard struct {
	runID, title, summary, note string
}

// stateCards is the state of both cards, guarded by v2CardState.mu.
type stateCards struct {
	low      *limitLow
	waiting  []limitLow // limits the owner chose to wait for
	finished *finishedCard
	// web names the open card of the Web page, webOpened the one already used.
	web, webOpened string
}

func limitLowDecision(l limitLow, now time.Time) v2Decision {
	name := marshalDisplayName(l.provider)
	window := "5 hours"
	if l.window == "weekly" {
		window = "the week"
	}
	c := vm.Decision{Kind: decisionLimitLow, Title: fmt.Sprintf("%s is at %d%% of %s", name, 100-l.left, window)}
	wait := "wait"
	if l.resets.After(now) {
		at := app.QuotaResetClock(l.resets, now)
		c.Summary, wait = "The limit resets at "+at+".", "wait until "+at
	} else {
		c.Summary = "Its reset time is not known."
	}
	if l.left > 0 {
		c.Summary += " You can go on with it until nothing is left."
		wait = "stay with " + name
	}
	var actions []ownerAction
	if l.next == "" {
		c.Summary += " No other engine is ready to go on."
	} else {
		c.Summary += " The Marshal can continue on " + l.next + " with the same conversation."
		if !l.nextKnown {
			c.ChangedNote = "How much " + l.next + " has left is not known."
		}
		actions = append(actions, ownerAction{"1", "continue on " + l.next, limitLowContinue + "=" + l.next})
	}
	actions = append(actions, ownerAction{strconv.Itoa(len(actions) + 1), wait, limitLowWait + "="})
	d := v2Decision{kind: decisionLimitLow, card: c,
		key: strings.Join([]string{decisionLimitLow, l.provider, l.window, strconv.FormatInt(l.resets.Unix(), 10), l.next}, ":")}
	d.setActions(actions...)
	return d
}

func finishedDecision(f finishedCard) v2Decision {
	d := v2Decision{kind: decisionFinished, key: decisionFinished + ":" + f.runID, card: vm.Decision{
		Kind: decisionFinished, Title: f.title, Summary: f.summary, ChangedNote: f.note, Binding: f.runID,
	}}
	d.setActions(ownerAction{"2", "mark as seen", finishedSeen + "="})
	return d
}

// stateChoice is an action of these cards as a typed choice.
func stateChoice(ref string) (id, value string) {
	id, value, _ = strings.Cut(ref, "=")
	return id, value
}

// stateCardsNow are the open cards that this Board raises itself.
func (w *Workspace) stateCardsNow(now time.Time, p *MarshalPanel) (out []v2Decision) {
	s := w.v2CardState()
	s.mu.Lock()
	low, finished := s.state.low, s.state.finished
	s.mu.Unlock()
	if low != nil {
		out = append(out, limitLowDecision(*low, now))
	}
	if finished != nil && (p == nil || p.RunID == "" || p.RunID == finished.runID) {
		if mark := w.nextGoalMark(); mark == nil || mark.afterRun != finished.runID {
			out = append(out, finishedDecision(*finished))
		}
	}
	return out
}

// followLimitLow reads the limit off the paint path: finding a ready engine
// asks the runtime.
func (w *Workspace) followLimitLow(ctx context.Context) {
	tick := time.NewTicker(limitLowEvery)
	defer tick.Stop()
	var asked time.Time
	var last limitLow
	for {
		if !w.followsHost() {
			now := time.Now()
			l := w.readLimitLow(now)
			if l != nil {
				if !l.same(last) || now.Sub(asked) >= nextEngineEvery {
					last, asked = *l, now
					last.next, last.nextKnown = nextEngine(w.marshalCandidates(ctx), l.provider)
				}
				l.next, l.nextKnown = last.next, last.nextKnown
			}
			w.setLimitLow(l)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (w *Workspace) setLimitLow(l *limitLow) {
	s := w.v2CardState()
	s.mu.Lock()
	old := s.state.low
	if l != nil && old != nil && l.same(*old) {
		l.resets = old.resets // the same limit: keys on the card stay valid
	}
	changed := (l == nil) != (old == nil) || l != nil && *l != *old
	s.state.low = l
	s.mu.Unlock()
	if changed {
		w.requestRepaint()
	}
}

// readLimitLow is the fuller window of the Marshal's engine, nil while it has
// room, its reading is old, or the owner has already answered.
func (w *Workspace) readLimitLow(now time.Time) *limitLow {
	l := limitLowOf(w.v2MarshalInput(now), now)
	if l == nil || w.queuedMarshalProvider() != "" {
		return nil
	}
	s := w.v2CardState()
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(s.state.waiting, l.same) {
		return nil
	}
	return l
}

// limitLowOf is the fuller low window of the Marshal's engine.
func limitLowOf(in v2MarshalIn, now time.Time) *limitLow {
	provider := in.marshalProvider()
	q, ok := in.quota(provider)
	if provider == "" || !ok || quotaStale(q, now) {
		return nil
	}
	q = providerRowQuota(q, in.providerRowModel(provider))
	var low *limitLow
	for _, window := range []string{"weekly", "5h"} {
		left, win := windowLeft(q, window, now)
		if left >= 0 && left <= limitLowLeft && (low == nil || left < low.left) {
			low = &limitLow{provider: provider, window: window, left: left, resets: win.ResetsAt}
		}
	}
	return low
}

// nextEngine is the engine to offer: the first in the shared order that can be
// the Marshal now and has room. One that does not tell its limit comes after
// those that do.
func nextEngine(cands []pickerCand, current string) (provider string, known bool) {
	byName := map[string]pickerCand{}
	var names []string
	for _, c := range cands {
		if c.provider != current && c.canPlan() && !c.dated && (!c.known || c.left > limitLowLeft) {
			byName[c.provider] = c
			names = append(names, c.provider)
		}
	}
	names = plannerRank(names)
	for _, name := range names {
		if byName[name].known {
			return name, true
		}
	}
	if len(names) > 0 {
		return names[0], false
	}
	return "", false
}

// openFinished shows that a Manual run is done.
func (w *Workspace) openFinished(run marshal.Run, runID string) {
	card := finishedOf(run, runID)
	s := w.v2CardState()
	s.mu.Lock()
	s.state.finished = &card
	s.mu.Unlock()
	w.requestRepaint()
}

func finishedOf(run marshal.Run, runID string) finishedCard {
	const longest = 60
	goal := goalSummaryText(model.GoalContract{OriginalRequest: strings.TrimSpace(run.GoalBinding)})
	if r := []rune(goal); len(r) > longest {
		goal = strings.TrimSpace(string(r[:longest-1])) + "…"
	}
	goal = strings.TrimRight(goal, ". ")
	if goal == "" {
		goal = "The work"
	}
	merged := 0
	for _, t := range run.Tasks {
		if t.State == marshal.Merged {
			merged++
		}
	}
	done := goal + " is done"
	if merged > 1 {
		done = fmt.Sprintf("%d orders are done", merged) // the goal is the first of them
	}
	where := strings.TrimPrefix(run.TargetRef, "refs/heads/")
	if where == "" {
		where = "the target branch"
	}
	f := finishedCard{runID: runID, title: done, summary: fmt.Sprintf("%s delivered to %s.", count(merged, "task", "tasks"), cleanBoard(where))}
	switch {
	case run.ManualVerificationCommit == "" || manualUnverifiedDelivery(run):
		f.note = "The final check did not run on it."
	case run.FinalCheckSkipped:
		f.note = "The final check passed. Some integrated tests were not run."
	default:
		f.title += " and checked"
		f.note = "The final check passed."
	}
	return f
}

// decideStateCard runs the owner's choice on the card shown as key.
func (w *Workspace) decideStateCard(key, choice, value string) (string, error) {
	if w.followsHost() && choice != limitLowContinue && choice != adapterNode {
		return w.pressInHost(hostCardPress{Kind: pressStateCard, Key: key, Choice: choice + "=" + value})
	}
	d, ok := w.hostCard(key)
	if !ok || !quietCard(d.kind) || !slices.Contains(d.card.Refs, choice+"="+value) {
		return "", errStateCardGone
	}
	defer w.requestRepaint()
	s := w.v2CardState()
	switch choice {
	case limitLowContinue:
		// The same way as choosing the engine from the list, in this window:
		// its answer is said here.
		w.pickMarshal(w.workers.context(), value)
		return "", nil
	case adapterNode:
		return w.openNodeHelp(w.workers.context()), nil
	case adapterFetch, adapterClose:
		return "", answerAdapterCard(key, choice, value)
	case limitLowWait:
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.state.low == nil {
			return "", errStateCardGone
		}
		low := *s.state.low
		s.state.waiting = append(s.state.waiting, low)
		s.state.low = nil
		if low.left > 0 {
			return marshalDisplayName(low.provider) + " stays your Marshal. You can go on.", nil
		}
		return "The engine stays. You chose to wait for its limit.", nil
	case finishedSeen:
		s.mu.Lock()
		s.state.finished = nil
		s.mu.Unlock()
		return "", nil
	}
	return "", errStateCardGone
}

// handleStateCardKey is the numbers of these cards outside the Console.
func (w *Workspace) handleStateCardKey(event KeyEvent, d v2Decision) bool {
	if event.Type != KeyRune {
		return false
	}
	i := slices.IndexFunc(d.card.Actions, func(k vm.Key) bool { return k.Key == string(event.Rune) })
	if i < 0 {
		return false
	}
	painted := w.boardUI.decisionRev
	if event.Burst || w.cardTooNew(event) {
		return true
	}
	if painted != w.decisionRevision(d) {
		w.reofferOwnerCard()
		return true
	}
	choice, value := stateChoice(d.card.Refs[i])
	w.settleKey(event, func() {
		if text, err := w.decideStateCard(d.key, choice, value); err != nil {
			w.sayPressFailed("Decision failed: ", err)
		} else if text != "" {
			w.memoryAnswer(text, false)
		}
	})
	return true
}

// loadRunEvidence reads the changes of every merged task of the run that a card
// about its delivery names in Tree, each as its task handed them in.
func (w *Workspace) loadRunEvidence(ctx context.Context, id console.AttentionID) attentionEvidence {
	service, _, _ := w.webDetailRun(ctx)
	if service == nil {
		return attentionEvidence{}
	}
	record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, id.Tree)
	if err != nil {
		return attentionEvidence{}
	}
	ev := attentionEvidence{revision: id.Revision, tree: id.Tree}
	var tasks []string // of each file
	seen := map[string]int{}
	for _, task := range record.Value.Tasks {
		if task.State != marshal.Merged {
			continue
		}
		if h, _, ok := latestAttempt(ctx, service, id.Tree, task); ok {
			for _, file := range w.attentionFiles("", h).files {
				ev.files, tasks = append(ev.files, file), append(tasks, task.PlanTaskID)
				seen[file.Name]++
			}
		}
	}
	for i := range ev.files {
		// A file that several tasks changed is named with its task.
		if file := &ev.files[i]; seen[file.Name] > 1 {
			file.Name += " · " + tasks[i]
		}
	}
	return ev
}
