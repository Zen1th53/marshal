package marshal

import (
	"cmp"
	"context"
	"strings"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/conversation"
)

// The first message in a project without code is planned as a tree. That happens inside the
// reply of its conversation, so it is kept, stopped, asked and followed like any other.

// noProject is what the engine says to a message that asks for nothing to be built.
const noProject = "\n\n(If this message does not ask for software to be made, answer only with the two words: no project.)"

// planTalk is the talk with the engine that plans the first tree. Only the root has asked it for
// those two words, so only the root knows them.
type planTalk struct {
	name  string // of the engine
	said  strings.Builder
	begun bool
	none  atomic.Bool // the message asks for nothing to be built
}

type planTalkKey struct{}

// hears looks at an event of that engine before it goes on, and returns what comes in its place.
func (p *planTalk) hears(e architecture.Event) []architecture.Event {
	if p == nil {
		return []architecture.Event{e}
	}
	if e.Kind == architecture.KindText {
		p.said.WriteString(e.Text)
	}
	if e.Kind == architecture.KindFinished && strings.HasPrefix(strings.ToLower(strings.TrimLeft(p.said.String(), " \r\n\t\"'`*")), "no project") {
		p.none.Store(true)
		return []architecture.Event{{Kind: architecture.KindFailed, Text: "The message asks for nothing to be made."}}
	}
	if !p.begun && (e.Kind == architecture.KindText || e.Kind == architecture.KindThinking || e.Kind == architecture.KindActivity) {
		p.begun = true
		return []architecture.Event{e, {Kind: architecture.KindProgress, Text: p.name + " plans the first branches."}}
	}
	return []architecture.Event{e}
}

// waits is the line until the engine says something. The page counts the silence from it.
func (p *planTalk) waits() architecture.Event {
	return architecture.Event{Kind: architecture.KindProgress, Text: "Waiting for the first word of " + p.name + "…"}
}

// mapIsBusy is how architecture refuses a second piece of work with an engine.
const mapIsBusy = "a map of this project is being drawn already"

// plansTree says whether the message that goes to this session now is for the plan of the
// first tree: the first one in a project without code, and one that changes the plan.
func (r *root) plansTree(t *talk) bool {
	b := &r.branches
	plans := false
	if r.mapped != nil && !t.advises {
		if state, err := r.mapped.Tree(); err == nil && state.Empty {
			_, none := r.mapped.TreePlan()
			b.mu.Lock()
			plans = none != nil || b.changing
			b.changing = b.changing && !plans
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

// planFirst answers a message with the plan of the first tree. ordinary is the reply that
// the message gets when it asks for nothing to be built.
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
	first := firstWork{Message: conversation.Message{Conversation: t.conversation, Text: turn.Text, Files: turn.Files,
		Engine: turn.Engine, Model: turn.Model, Effort: turn.Effort, PermissionMode: turn.PermissionMode, Second: turn.Second, Who: turn.Who, Sources: []string{turn.ID}}}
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
		engine, _ := r.titlesOf(who.Engine, "")
		plan := &planTalk{name: cmp.Or(engine, "the engine")}
		planned := r.notedMap(ctx, "The first tree", func() <-chan architecture.Event {
			return r.mapped.PlanTreeWith(context.WithValue(ctx, planTalkKey{}, plan), turn.Text+noProject, r.workerNamed(who))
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
				if changed { // the plan waits, and the next message changes it
					r.expectChange()
				}
				if changed && !plan.none.Load() || ctx.Err() != nil {
					out <- conversation.Event{Kind: conversation.Failed, Text: sentence(e.Text)}
					return
				}
				// Else the engine itself failed. While a tree is planned for another conversation,
				// this one gets its answer.
				if !plan.none.Load() && !strings.HasPrefix(e.Text, "the engine could not plan the tree") && !strings.HasPrefix(e.Text, mapIsBusy) {
					out <- conversation.Event{Kind: conversation.Failed, Text: sentence(e.Text)}
					return
				}
				r.notPlanned(t)
				sent = true
				for e := range ordinary() {
					out <- e
				}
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
