package conversation

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/limit"
	"github.com/Zen1th53/marshal/internal/conversation/reply"
)

// replies gets the reply. When a usage limit is reached or the engine is not there, it
// asks the user inside the turn what to do, and goes on as they choose. What came before
// the last round is in turn; the last round is returned.
func (h *Head) replies(stop context.Context, live *running, m Message, isNew bool, turn *Turn) reply.Result {
	var arrived []reply.Part
	in, out := 0, 0
	for round := 1; ; round++ {
		result := h.reply(stop, live, m, isNew, turn)
		turn.Notes = append(turn.Notes, result.Notes...)
		if result.Mode != "" {
			m.PermissionMode, turn.PermissionMode = result.Mode, result.Mode
		}
		if result.Steps != nil {
			turn.Steps = steps(result.Steps)
		}
		in, out = in+result.Facts.TokensIn, out+result.Facts.TokensOut
		result.Facts.TokensIn, result.Facts.TokensOut = in, out
		if result.Limit == nil && !result.Missing || live.both { // the other one goes on, and nobody has to wait
			return result
		}
		others, until := h.takeOver(m), time.Time{}
		if result.Missing {
			others = slices.DeleteFunc(others, func(e limit.Engine) bool { return e.ID == m.Engine })
			if len(others) == 0 {
				return result
			}
		}
		arrived = append(arrived, withPlans(result.Parts, live.given)...)
		live.arrived = reply.Limited(arrived)
		turn.Reply = append(turn.Reply, convertParts(result.Parts, live.given)...)
		result.Parts = nil

		id := fmt.Sprintf("limit-%s-%d", live.turn, round)
		var q Question
		if result.Missing {
			q = insteadQuestion(id, others, result)
		} else {
			until = result.Limit.Until
			q = limitQuestion(id, others, result)
		}
		asked := *turn
		asked.Reply = slices.Concat(turn.Reply, []Part{{Question: &Question{ID: q.ID, Text: q.Text, Choices: q.Choices}}})
		live.saved.lead(asked) // it can wait for hours
		choice := h.askLimit(stop, live, q, until)
		if q.Answer = choice; choice != "" {
			_, q.Words = live.given(q.ID)
		}
		turn.Reply = append(turn.Reply, Part{Question: &q})
		live.saved.lead(*turn)
		goOn := false
		if other, chosen := limit.Chosen(choice, others); chosen {
			from := m
			if !result.Missing { // one that is not there has done nothing to go on from
				live.from = left{name: cmp.Or(result.Facts.Engine, turn.Facts.Engine), account: other.ID == from.Engine}
			}
			m.Engine, m.Account = other.ID, other.Account
			if other.ID != from.Engine {
				m.Model, m.Effort = h.lastWith(m, isNew)
				m.PermissionMode = "" // the one of Needs.StartMode: an old one may allow more than the user wants now
			}
			var noMode, problem error
			if m, noMode, problem = h.settle(m, isNew); problem == nil {
				problem = noMode
			}
			m.Account = other.Account // also when that is empty
			turn.Engine, turn.Account, turn.Model, turn.Effort, turn.PermissionMode = m.Engine, m.Account, m.Model, m.Effort, m.PermissionMode
			turn.ModeUnknown = noMode != nil
			turn.Facts.Engine, turn.Facts.Model = h.titles(m.Engine, m.Model)
			if turn.Second != nil && turn.Second.is(m) { // it leads now, so there is one
				m.Second, turn.Second = nil, nil
			}
			h.moveWaiting(from, other)
			if problem != nil {
				return reply.Result{Failure: problem.Error()}
			}
			live.saved.lead(*turn)
			goOn = true
		}
		goOn = goOn || choice == limit.Now
		if choice == limit.Wait { // no engine thinks meanwhile, so none is said to
			live.tell(Event{Kind: Progress, Text: limit.Waiting(until, time.Now())})
			goOn = limit.Until(stop, until.Add(h.spare))
		}
		if goOn {
			live.tell(Event{Kind: Thinking, On: true})
			if choice == limit.Wait { // or the line about waiting would stand until the engine speaks
				live.tell(Event{Kind: Progress, Text: limit.Over})
			}
		}
		if stop.Err() != nil {
			// Only Head.Stop is surely the user's word. A context also ends when a
			// window closes together with Marshal; then the message is offered again.
			live.cutOff = !live.byUser()
			return reply.Result{Stopped: true, Facts: result.Facts}
		}
		if !goOn {
			return result
		}
	}
}

// lastWith is the model and the effort with which the engine of a message answered last in
// the conversation, or else those that the user starts new conversations with, so that they do
// not get a model that they never chose. Both are empty when neither is known.
func (h *Head) lastWith(m Message, isNew bool) (model, effort string) {
	if !isNew {
		c, _ := h.Open(m.Conversation)
		for _, t := range slices.Backward(c.Turns) {
			if t.Engine == m.Engine {
				return t.Model, t.Effort
			}
		}
	}
	if h.needs.Start != nil {
		if start := h.needs.Start(); start.Engine == m.Engine {
			return start.Model, start.Effort
		}
	}
	return "", ""
}

// takeOver returns what could go on with a message instead of its engine and account.
func (h *Head) takeOver(m Message) []limit.Engine {
	var others []OtherEngine
	switch {
	case h.needs.TakeOver != nil:
		others = h.needs.TakeOver(m.Engine, m.Account)
	case h.needs.OtherEngines != nil:
		others = h.needs.OtherEngines(m.Engine)
	}
	return convert(others, func(e OtherEngine) limit.Engine { return limit.Engine(e) })
}

func limitQuestion(id string, others []limit.Engine, failed reply.Result) Question {
	text, choices := limit.Ask(failed.Failure, failed.Limit.Until, time.Now(), others)
	return Question{ID: id, Text: text, At: time.Now(), Choices: convert(choices, func(c limit.Choice) Choice { return Choice(c) })}
}

// insteadQuestion asks which other engine is to answer where the chosen one is not there.
func insteadQuestion(id string, others []limit.Engine, failed reply.Result) Question {
	text, choices := limit.Instead(failed.Failure, others)
	return Question{ID: id, Text: text, At: time.Now(), Choices: convert(choices, func(c limit.Choice) Choice { return Choice(c) })}
}

// askLimit asks and returns the chosen choice. It returns "" when the turn is
// stopped, and when nobody has answered by the reset and messages wait: those
// then go out, while the refused one is never sent again without a click.
func (h *Head) askLimit(stop context.Context, live *running, q Question, until time.Time) string {
	answers := make(chan string, 1)
	live.mu.Lock()
	live.asking[q.ID] = answers
	live.mu.Unlock()
	live.desk.Open(q.ID, convert(q.Choices, func(c Choice) string { return c.ID }), func() {
		live.tell(Event{Kind: Asked, Question: q})
		h.board.Ask(live.turn, q.ID, q)
	})
	clock := time.NewTicker(h.look)
	defer clock.Stop()
	for {
		select {
		case choice := <-answers:
			return choice
		case <-stop.Done():
			return ""
		case now := <-clock.C:
			if !until.IsZero() && now.Round(0).After(until.Add(h.spare)) && h.line.Ready(live.conversation) {
				if live.desk.Given(q.ID) != "" {
					return <-answers
				}
				live.free = true
				return ""
			}
		}
	}
}

// moveWaiting gives what waits for the engine that has no limit left to the one
// that the user chose. from is the message that was refused.
func (h *Head) moveWaiting(from Message, to limit.Engine) {
	_ = h.line.EditAll(from.Conversation, func(body json.RawMessage) json.RawMessage {
		w := read(body)
		if w.Engine != from.Engine || w.Account != "" && w.Account != from.Account {
			return body
		}
		w.Engine, w.Account = to.ID, to.Account
		if to.ID != from.Engine {
			w.Model, w.Effort, w.PermissionMode = "", "", ""
		}
		moved, err := json.Marshal(w)
		if err != nil {
			return body
		}
		return moved
	})
}
