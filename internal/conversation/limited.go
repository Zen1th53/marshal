package conversation

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/limit"
	"github.com/Zen1th53/marshal/internal/conversation/reply"
)

// replies gets the reply. When a usage limit is reached, it asks the user inside
// the turn what to do, and goes on as they choose. What came before the last
// round is in turn; the last round is returned.
func (h *Head) replies(stop context.Context, live *running, m Message, isNew bool, turn *Turn) reply.Result {
	var arrived []reply.Part
	in, out := 0, 0
	for round := 1; ; round++ {
		result := h.reply(stop, live, m, isNew)
		turn.Notes = append(turn.Notes, result.Notes...)
		if result.Mode != "" {
			m.PermissionMode, turn.PermissionMode = result.Mode, result.Mode
		}
		if result.Steps != nil {
			turn.Steps = steps(result.Steps)
		}
		in, out = in+result.Facts.TokensIn, out+result.Facts.TokensOut
		result.Facts.TokensIn, result.Facts.TokensOut = in, out
		if result.Limit == nil || live.both { // the other one goes on, and nobody has to wait
			return result
		}
		arrived = append(arrived, result.Parts...)
		live.arrived = reply.Limited(arrived)
		turn.Reply = append(turn.Reply, convertParts(result.Parts, live.given)...)
		result.Parts = nil

		others := h.takeOver(m)
		q := limitQuestion(fmt.Sprintf("limit-%s-%d", live.turn, round), others, result)
		choice := h.askLimit(stop, live, q, result.Limit.Until)
		q.Answer = choice
		turn.Reply = append(turn.Reply, Part{Question: &q})
		goOn := false
		if other, chosen := limit.Chosen(choice, others); chosen {
			from := m
			live.from = left{name: cmp.Or(result.Facts.Engine, turn.Facts.Engine), account: other.ID == from.Engine}
			m.Engine, m.Account = other.ID, other.Account
			if !live.from.account {
				m.Model, m.Effort, m.PermissionMode = "", "", ""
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
			_ = h.keep(m.Conversation, *turn)
			goOn = true
		}
		goOn = goOn || choice == limit.Now
		if goOn || choice == limit.Wait {
			live.tell(Event{Kind: Thinking, On: true})
		}
		if choice == limit.Wait {
			live.tell(Event{Kind: Progress, Text: limit.Waiting(result.Limit.Until, time.Now())})
			goOn = limit.Until(stop, result.Limit.Until.Add(h.spare))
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
