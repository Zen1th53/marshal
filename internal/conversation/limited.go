package conversation

import (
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
		in, out = in+result.Facts.TokensIn, out+result.Facts.TokensOut
		result.Facts.TokensIn, result.Facts.TokensOut = in, out
		if result.Limit == nil {
			return result
		}
		arrived = append(arrived, result.Parts...)
		live.arrived = reply.Limited(arrived)
		turn.Reply = append(turn.Reply, convertParts(result.Parts, live.given)...)
		result.Parts = nil

		q := h.limitQuestion(fmt.Sprintf("limit-%s-%d", live.turn, round), m.Engine, result)
		choice := h.askLimit(stop, live, q, result.Limit.Until)
		q.Answer = choice
		turn.Reply = append(turn.Reply, Part{Question: &q})
		goOn := false
		if other, chosen := limit.Chosen(choice); chosen {
			from := m.Engine
			if live.from = result.Facts.Engine; live.from == "" {
				live.from = from
			}
			m.Engine, m.Model, m.Effort, m.PermissionMode = other, "", "", ""
			var noMode, problem error
			if m, noMode, problem = h.settle(m, isNew); problem == nil {
				problem = noMode
			}
			turn.Engine, turn.Model, turn.Effort, turn.PermissionMode = m.Engine, m.Model, m.Effort, m.PermissionMode
			turn.ModeUnknown = noMode != nil
			turn.Facts.Engine, turn.Facts.Model = m.Engine, m.Model
			h.moveWaiting(m.Conversation, from, other)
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
			live.mu.Lock()
			live.cutOff = !live.held
			live.mu.Unlock()
			return reply.Result{Stopped: true, Facts: result.Facts}
		}
		if !goOn {
			return result
		}
	}
}

func (h *Head) limitQuestion(id, engine string, failed reply.Result) Question {
	var others []limit.Engine
	if h.needs.OtherEngines != nil {
		others = convert(h.needs.OtherEngines(engine), func(e OtherEngine) limit.Engine { return limit.Engine(e) })
	}
	text, choices := limit.Ask(failed.Failure, failed.Limit.Until, time.Now(), others)
	return Question{ID: id, Text: text, Choices: convert(choices, func(c limit.Choice) Choice { return Choice(c) })}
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
// that the user chose.
func (h *Head) moveWaiting(conversation, from, to string) {
	_ = h.line.EditAll(conversation, func(body json.RawMessage) json.RawMessage {
		w := read(body)
		if w.Engine != from {
			return body
		}
		w.Engine, w.Model, w.Effort, w.PermissionMode = to, "", "", ""
		moved, err := json.Marshal(w)
		if err != nil {
			return body
		}
		return moved
	})
}
