package marshal

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/conversation"
)

// The plan of the first tree of a new project. Nobody is made to have one: the engine of a
// conversation asks for it with a tool when something is to be built, or the user clicks "Plan
// this as a tree". The card then waits for the user. What changes the plan, and what the user
// wants planned in the terminal window, is a message, and the plan is its reply.

// planWish is what the tool of an engine asks to have planned. The tool runs in a program of its
// own, so the wish is kept until the reply in which it was said is over.
type planWish struct{ Conversation, Order string }

// wishedPlan begins what the engine of this conversation has asked for in the reply that ended
// now. A reply that the user has stopped asks for nothing.
func (r *root) wishedPlan(id string) {
	var wish planWish
	if there, err := r.keptTree(treeWish, &wish); err != nil || !there || wish.Conversation != id {
		return
	}
	_ = r.dropTree(treeWish)
	c, err := r.conversation.Open(id)
	if err != nil || len(c.Turns) == 0 || c.Turns[len(c.Turns)-1].State == conversation.TurnStopped {
		return
	}
	turn := c.Turns[len(c.Turns)-1]
	if err := r.planTree(id, turn, cmp.Or(strings.TrimSpace(wish.Order), turn.Text)); err != nil {
		r.lookAtTree(func(s *standing) { s.Failure = err.Error() })
	}
}

// planLast is the click on "Plan this as a tree" on the page: the last message of the
// conversation on the screen is what the user wants to have made.
func (r *root) planLast(version int, id, turn string) error {
	return r.clicked(version, func(context.Context, standing) error {
		c, err := r.conversation.Open(id)
		if err != nil || len(c.Turns) == 0 || c.Turns[len(c.Turns)-1].ID != turn {
			return errors.New("This message changed. Open the conversation and try again.")
		}
		last := c.Turns[len(c.Turns)-1]
		return r.planTree(id, last, last.Text)
	})
}

// lastSaid is the newest message of the user in this project.
func (r *root) lastSaid() (id string, last conversation.Turn, err error) {
	all, err := r.conversation.Conversations()
	if err != nil {
		return "", last, err
	}
	slices.SortFunc(all, func(a, b conversation.Summary) int { return b.Last.Compare(a.Last) })
	for _, s := range all {
		if c, err := r.conversation.Open(s.ID); err == nil && len(c.Turns) > 0 {
			return s.ID, c.Turns[len(c.Turns)-1], nil
		}
	}
	return "", last, errors.New("Write first what you want to have made.")
}

// planTree plans the first tree beside the conversations. Both windows show that it runs, with
// Stop, and then its card.
func (r *root) planTree(id string, turn conversation.Turn, order string) error {
	fits, err := r.treeCanBePlanned()
	if err != nil {
		return err
	}
	if _, waits := r.mapped.TreePlan(); !fits {
		return errors.New("There are files here already, so no first tree is planned. Marshal can study the project instead.")
	} else if waits == nil {
		return errors.New("A plan waits for you already. Start it, or change it.")
	}
	first := firstWork{Message: messageOf(id, turn)}
	first.Message.Text = order
	events, err := r.besideTree(r.life, "The first tree", "The first tree is planned.", func(ctx context.Context) <-chan architecture.Event {
		return r.mapped.PlanTreeWith(ctx, order, r.workerNamed(r.leaderOf(turn)))
	}, func(e architecture.Event) string {
		if e.Finished.ContinueChat {
			return "Nothing to build was found in your message, so no tree was planned. Say what you want to have made, and plan it again."
		}
		if r.keepTree(treeFirst, first) != nil {
			return "The first tree is planned, but Marshal could not remember your request. Write it again after you have started the tree."
		}
		return ""
	})
	if err != nil {
		return err
	}
	r.beside.Go(func() {
		for range events {
		}
	})
	return nil
}

func messageOf(id string, turn conversation.Turn) conversation.Message {
	return conversation.Message{Conversation: id, Text: turn.Text, Files: turn.Files,
		Engine: turn.Engine, Model: turn.Model, Effort: turn.Effort, PermissionMode: turn.PermissionMode, Second: turn.Second, Who: turn.Who, Discuss: turn.Discuss, Sources: []string{turn.ID}}
}

// leaderOf is who answered a message, or else who draws the map.
func (r *root) leaderOf(turn conversation.Turn) architecture.Worker {
	if turn.Engine == "" || r.off(turn.Engine) {
		return r.whoDraws()
	}
	return architecture.Worker{Engine: turn.Engine, Model: turn.Model, Effort: turn.Effort}
}

// plansTree says whether the message that goes to this session now is for the plan of the first
// tree: one that changes the plan, and one that the user wants planned.
func (r *root) plansTree(t *talk) bool {
	b := &r.branches
	plans := false
	if r.mapped != nil && !t.advises {
		if state, err := r.mapped.Tree(); err == nil && !state.Held {
			text := ""
			if c, err := r.conversation.Open(t.conversation); err == nil && len(c.Turns) > 0 {
				text = c.Turns[len(c.Turns)-1].Text
			}
			b.mu.Lock()
			at := slices.IndexFunc(b.wants, func(w planWant) bool { return w.is(t.conversation, text) })
			if plans = at >= 0; plans {
				b.wants = slices.Delete(b.wants, at, at+1)
			}
			b.mu.Unlock()
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if plans {
		b.planned = t.conversation
	} else if b.planned == t.conversation {
		b.planned = ""
	}
	return plans
}

// planWant is one message that goes to the plan of the first tree: the user wants it planned,
// or changes the plan with it. Others of the same conversation, and of other ones, are answered
// as ever.
type planWant struct {
	Conversation string // empty for a new one
	Text         string // empty for the next message there
}

// is reports whether a message is the one that is meant.
func (w planWant) is(conversation, text string) bool {
	return (w.Conversation == "" || w.Conversation == conversation) && (w.Text == "" || w.Text == text)
}

// expectPlan lets the message with these words go to the plan of the first tree.
func (r *root) expectPlan(conversation, text string) {
	r.branches.mu.Lock()
	defer r.branches.mu.Unlock()
	r.branches.wants = append(r.branches.wants, planWant{conversation, strings.TrimSpace(text)})
}

// wantNothing forgets what was still to go to a plan, now that its tree is made.
func (r *root) wantNothing() {
	r.branches.mu.Lock()
	defer r.branches.mu.Unlock()
	r.branches.wants, r.branches.onPage = nil, false
}

// changePlan lets the next message from the page change the plan of the first tree.
func (r *root) changePlan(version int) error {
	return r.clicked(version, func(_ context.Context, now standing) error {
		var first firstWork
		if there, _ := r.keptTree(treeFirst, &first); now.Plan == nil || now.Held || there && first.Plan != nil {
			return errors.New("This tree is started already. Write what you want changed in it.")
		}
		r.branches.mu.Lock()
		defer r.branches.mu.Unlock()
		r.branches.onPage = true
		return nil
	})
}

// fromPage takes a message of the page for the change that was clicked there.
func (r *root) fromPage(m conversation.Message) conversation.Message {
	r.branches.mu.Lock()
	changes := r.branches.onPage
	r.branches.onPage = false
	r.branches.mu.Unlock()
	if changes {
		r.expectPlan(m.Conversation, m.Text)
	}
	return m
}

// editWaiting changes a waiting message. One that goes to the plan still goes there.
func (r *root) editWaiting(id, waiting, original, text string) error {
	if err := r.conversation.EditWaiting(id, waiting, original, text); err != nil {
		return err
	}
	r.branches.mu.Lock()
	defer r.branches.mu.Unlock()
	for i, w := range r.branches.wants {
		if w.Conversation == id && w.Text != "" && w.Text == strings.TrimSpace(original) {
			r.branches.wants[i].Text = strings.TrimSpace(text)
			break
		}
	}
	return nil
}

// planFirst answers a message with the plan of the first tree. ordinary is the reply that
// the message gets when the engine finds nothing in it that is to be built.
func (r *root) planFirst(ctx context.Context, t *talk, ordinary func() <-chan conversation.Event) <-chan conversation.Event {
	ctx, cancel := context.WithCancel(ctx)
	t.mu.Lock()
	t.plan = cancel
	t.mu.Unlock()
	out := make(chan conversation.Event)
	c, err := r.conversation.Open(t.conversation)
	if err != nil || len(c.Turns) == 0 {
		cancel()
		return ordinary()
	}
	turn := c.Turns[len(c.Turns)-1]
	first := firstWork{Message: messageOf(t.conversation, turn)}
	var before firstWork
	changed := false
	if there, _ := r.keptTree(treeFirst, &before); there {
		_, err := r.mapped.TreePlan()
		if from := before.Message.Sources; err == nil && r.replayFor("").Check(from, oldestOf(from), before.Message.Text, "") { // the request is still the first one, with what was said since
			changed = true
			first.Message.Sources = append(first.Message.Sources, from...)
			first.Message.Text = before.Message.Text + "\n\n" + turn.Text
			first.Message.Files = append(before.Message.Files, turn.Files...)
		}
	}
	t.mu.Lock()
	who := architecture.Worker{Engine: t.engine, Model: t.choice.Model, Effort: t.choice.Effort}
	t.mu.Unlock()
	go func() {
		defer close(out)
		defer cancel()
		sent := false
		defer func() {
			if !sent { // the introduction did not reach this session, so the next message tells it all
				r.introducedWith(t)
			}
		}()
		answer := func() {
			r.notPlanned(t)
			sent = true
			for e := range ordinary() {
				out <- e
			}
		}
		planned := r.notedMap(ctx, "The first tree", func() <-chan architecture.Event {
			return r.mapped.PlanTreeWith(ctx, turn.Text, r.workerNamed(who))
		})
		for e := range planned {
			switch e.Kind {
			case architecture.KindProgress:
				if e.Text != "" {
					out <- conversation.Event{Kind: conversation.Progress, Text: e.Text}
				}
			case architecture.KindThinking:
				out <- conversation.Event{Kind: conversation.Thinking, On: e.Thinking.On, Text: e.Thinking.Text}
			case architecture.KindQuestion:
				q := e.Question
				t.mu.Lock()
				t.planAsks = q.ID
				t.mu.Unlock()
				out <- conversation.Event{Kind: conversation.Asked, Question: conversation.Question{ID: q.ID, Text: q.Text, Reason: q.Reason, Plan: q.Plan,
					Choices: convert(q.Choices, func(c architecture.Choice) conversation.Choice {
						return conversation.Choice{ID: c.ID, Label: c.Label, No: c.No}
					})}}
			case architecture.KindWithdrawn:
				t.mu.Lock()
				if t.planAsks == e.Question.ID {
					t.planAsks = ""
				}
				t.mu.Unlock()
				out <- conversation.Event{Kind: conversation.Withdrawn, Question: conversation.Question{ID: e.Question.ID}}
			case architecture.KindFinished:
				if e.Finished.ContinueChat { // also while a tree is planned for another conversation
					answer()
					return
				}
				facts := conversation.Facts{Engine: e.Finished.Engine, Model: e.Finished.Model, TokensIn: e.Finished.TokensIn, TokensOut: e.Finished.TokensOut}
				if err := r.keepTree(treeFirst, first); err != nil {
					out <- conversation.Event{Kind: conversation.Failed, Text: "The first tree is planned, but Marshal could not remember your request. Send it again.", Facts: facts}
					return
				}
				r.lookAtTree(func(s *standing) { s.Failure = "" })
				out <- conversation.Event{Kind: conversation.TextPiece, Text: treePlanned}
				out <- conversation.Event{Kind: conversation.Finished, Text: treePlanned, Facts: facts}
				return
			case architecture.KindFailed:
				if changed { // the plan waits, and the next message here changes it
					r.expectPlan(t.conversation, "")
				}
				out <- conversation.Event{Kind: conversation.Failed, Text: sentence(e.Text)}
				return
			}
		}
	}()
	return out
}

const treePlanned = "The first tree is planned."

// notPlanned says that the message of this conversation is answered as usual after all.
func (r *root) notPlanned(t *talk) {
	r.branches.mu.Lock()
	defer r.branches.mu.Unlock()
	if r.branches.planned == t.conversation {
		r.branches.planned = ""
	}
}

// planOf says whether the present message of a conversation goes to the plan of the first tree.
func (r *root) planOf(conversation string) bool {
	r.branches.mu.Lock()
	defer r.branches.mu.Unlock()
	return conversation != "" && r.branches.planned == conversation
}

// answerPlan passes a click on to the planning, when it was the planning that asked.
func (r *root) answerPlan(t *talk, question, choice string) (asked bool, err error) {
	t.mu.Lock()
	asked = question != "" && t.planAsks == question
	t.mu.Unlock()
	if !asked {
		return false, nil
	}
	return true, plainly(r.mapped.Answer(question, choice))
}

func (t *talk) stopPlan() {
	t.mu.Lock()
	stop := t.plan
	t.mu.Unlock()
	if stop != nil {
		stop()
	}
}
