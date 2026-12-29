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
	"github.com/Zen1th53/marshal/internal/conversation/waiting"
)

// replies gets the reply. When a usage limit is reached or the engine or account is gone, it
// asks the user inside the turn what to do, and goes on as they choose. What came before
// the last round is in turn; the last round is returned.
func (h *Head) replies(stop context.Context, live *running, m Message, isNew bool, turn *Turn) reply.Result {
	var arrived []reply.Part
	in, out := 0, 0
	for round := 1; ; round++ {
		began := time.Now()
		result := h.reply(stop, live, m, isNew, turn)
		if live.both {
			turn.Facts.Worked += time.Since(began)
		}
		turn.Notes = append(turn.Notes, result.Notes...)
		if result.Mode != "" {
			m.PermissionMode, turn.PermissionMode = result.Mode, result.Mode
		}
		if result.Steps != nil {
			turn.Steps = steps(result.Steps)
		}
		in, out = in+result.Facts.TokensIn, out+result.Facts.TokensOut
		result.Facts.TokensIn, result.Facts.TokensOut = in, out
		unavailable := result.Missing || result.AccountGone
		if result.Limit == nil && !unavailable {
			return result
		}
		others, until := h.takeOver(m), time.Time{}
		if result.Missing && !result.AccountGone {
			others = slices.DeleteFunc(others, func(e limit.Engine) bool { return e.ID == m.Engine })
		}
		if unavailable && len(others) == 0 {
			return result
		}
		arrived = append(arrived, withPlans(result.Parts, live.given)...)
		live.continuing = true
		live.arrived = reply.Arrived(arrived)
		turn.Reply = append(turn.Reply, convertParts(result.Parts, live.given)...)
		result.Parts = nil

		id := fmt.Sprintf("limit-%s-%d", live.turn, round)
		text, choices := "", []limit.Choice(nil)
		if unavailable {
			text, choices = limit.Instead(result.Failure, others, result.AccountGone)
		} else {
			until = result.Limit.Until
			text, choices = limit.Ask(result.Failure, until, time.Now(), others)
		}
		q := Question{ID: id, Text: text, At: time.Now(), Choices: convert(choices, func(c limit.Choice) Choice { return Choice(c) })}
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
			if !unavailable { // one that is not there has done nothing to go on from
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
			m.Account = h.account(other.ID, other.Account) // an empty choice means the current default
			turn.Engine, turn.Account, turn.Model, turn.Effort, turn.PermissionMode = m.Engine, m.Account, m.Model, m.Effort, m.PermissionMode
			turn.ModeUnknown = noMode != nil
			turn.Facts.Engine, turn.Facts.Model = h.titles(m.Engine, m.Account, m.Model)
			if turn.Second != nil && turn.Second.is(m) { // it leads now, so there is one
				m.Second, turn.Second = nil, nil
			}
			live.key = "" // the old session belongs to the previous account
			if problem != nil {
				return reply.Result{Failure: problem.Error()}
			}
			// The adviser is silent during a takeover. Finish the checkpoint before dispatch.
			live.saved.lead(*turn)
			live.saved.saver.Wait()
			if live.saved.err != nil {
				return reply.Result{Failure: "The change of account or engine could not be saved, so the message was not sent again."}
			}
			other.Account = m.Account
			if err := h.moveWaiting(from, other); err != nil {
				h.holdWaiting(live)
				line := "The waiting messages could not be updated. Check them before continuing."
				live.tell(Event{Kind: Note, Text: line})
				turn.Notes = append(turn.Notes, line)
			}
			goOn = true
		}
		if choice == limit.Stop {
			h.holdWaiting(live)
		}
		goOn = goOn || choice == limit.Now
		if choice == limit.Wait {
			live.tell(Event{Kind: Progress, Text: limit.Waiting(until, time.Now())})
			goOn = limit.Until(stop, until.Add(h.spare))
		}
		if goOn {
			line := sendingLine
			if choice == limit.Wait {
				line = limit.Over
			}
			live.tell(Event{Kind: Progress, Text: line})
		}
		if stop.Err() != nil {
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
		c, _ := h.open(m.Conversation)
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
	if h.needs.TakeOver == nil {
		return nil
	}
	return convert(h.needs.TakeOver(m.Engine, m.Account), func(e OtherEngine) limit.Engine { return limit.Engine(e) })
}

// askLimit asks and returns the chosen choice. It returns "" when the turn is
// stopped, and when nobody has answered by the reset and messages wait: those
// then go out, while the refused one is never sent again without a click.
func (h *Head) askLimit(stop context.Context, live *running, q Question, until time.Time) string {
	answers := make(chan string, 1)

	choices := convert(q.Choices, func(c Choice) string { return c.ID })
	pass := func(choice string) error { answers <- choice; return nil }
	live.desk.Open(q.ID, choices, pass, func() {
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
func (h *Head) moveWaiting(from Message, to limit.Engine) error {
	return h.line.EditAll(from.Conversation, func(item *waiting.Item) {
		w := read(item.Body)
		if w.WithAnswer || w.Engine != from.Engine || w.Account != "" && w.Account != from.Account {
			return
		}
		w.Engine, w.Account = to.ID, to.Account
		if to.ID != from.Engine {
			w.Model, w.Effort, w.PermissionMode = "", "", ""
		}
		moved, err := json.Marshal(w)
		if err != nil {
			return
		}
		item.Body = moved
	})
}
