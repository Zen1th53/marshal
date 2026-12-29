package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/conversation/compose"
	"github.com/Zen1th53/marshal/internal/conversation/pair"
	"github.com/Zen1th53/marshal/internal/conversation/reply"
)

var (
	toReplyKind = map[EventKind]reply.Kind{
		TextPiece: reply.Text, Thinking: reply.Thinking, ActivityStep: reply.ActivityStep,
		Asked: reply.Asked, Withdrawn: reply.Withdrawn, Finished: reply.Finished, Failed: reply.Failed,
		Progress: reply.Progress, ContextFilled: reply.ContextFilled, Note: reply.Note,
		ModeChanged: reply.ModeChanged, AddedToTurn: reply.Added,
		StepsTold: reply.StepsTold, TriesAgain: reply.TriesAgain, CommandQuiet: reply.CommandQuiet, WrittenAnew: reply.Anew,
	}
	fromReplyKind = map[reply.Kind]EventKind{
		reply.Text: TextPiece, reply.Thinking: Thinking, reply.ActivityStep: ActivityStep,
		reply.Asked: Asked, reply.Finished: Finished, reply.Failed: Failed,
		reply.Progress: Progress, reply.ContextFilled: ContextFilled, reply.Note: Note,
		reply.ModeChanged: ModeChanged, reply.Added: AddedToTurn,
		reply.StepsTold: StepsTold, reply.TriesAgain: TriesAgain, reply.CommandQuiet: CommandQuiet, reply.Anew: WrittenAnew,
	}
	toReplyState = map[ActivityState]reply.State{
		ActivityStarted: reply.Started, ActivityDone: reply.Done, ActivityFailed: reply.Broken,
		StepWaiting: reply.Waiting,
	}
	fromReplyState = map[reply.State]ActivityState{
		reply.Started: ActivityStarted, reply.Done: ActivityDone, reply.Broken: ActivityFailed,
		reply.Waiting: StepWaiting,
	}
)

func convert[A, B any](all []A, one func(A) B) []B {
	var out []B
	for _, a := range all {
		out = append(out, one(a))
	}
	return out
}

func toComposeFile(f File) compose.File   { return compose.File(f) }
func fromComposeFile(f compose.File) File { return File(f) }
func toReplySaid(s Said) reply.Said       { return reply.Said{User: s.User, Reply: s.Reply} }
func toReplyChoice(c Choice) reply.Choice { return reply.Choice(c) }
func fromReplyChoice(c reply.Choice) Choice {
	return Choice(c)
}

// incoming turns the engine's stream into the reply node's. It ends with the
// engine's stream; after ctx it only empties it.
func incoming(ctx context.Context, events <-chan Event) <-chan reply.Event {
	out := make(chan reply.Event)
	go func() {
		defer close(out)
		for ev := range events {
			kind, known := toReplyKind[ev.Kind]
			if !known || kind == reply.Added { // that one is this branch's own
				continue
			}
			select {
			case out <- reply.Event{
				Kind: kind, Text: ev.Text, On: ev.On,
				Activity: reply.Activity{
					ID: ev.Activity.ID, Title: ev.Activity.Title, State: toReplyState[ev.Activity.State],
					Output: ev.Activity.Output, Cut: ev.Activity.Cut, Change: ev.Activity.Change, Took: ev.Activity.Took, Declined: ev.Activity.Declined,
				},
				Question: reply.Question{ID: ev.Question.ID, Text: ev.Question.Text, Reason: ev.Question.Reason, Plan: ev.Question.Plan, At: time.Now(), Choices: convert(ev.Question.Choices, toReplyChoice)},
				Facts: reply.Facts{
					Engine: ev.Facts.Engine, Model: ev.Facts.Model,
					TokensIn: ev.Facts.TokensIn, TokensOut: ev.Facts.TokensOut,
				},
				Context:     reply.Context(ev.Context),
				Button:      (*reply.Button)(ev.Button),
				SignIn:      (*reply.SignIn)(ev.SignIn),
				Steps:       convert(ev.Steps, func(s Step) reply.Step { return reply.Step{Text: s.Text, State: toReplyState[s.State]} }),
				Quiet:       reply.Quiet(ev.Quiet),
				Mode:        ev.PermissionMode,
				Limit:       (*reply.Limit)(ev.Limit),
				Missing:     ev.Missing,
				AccountGone: ev.AccountGone,
			}:
			case <-ctx.Done():
			}
		}
	}()
	return out
}

func fromReply(ev reply.Event) Event {
	out := Event{
		Kind: fromReplyKind[ev.Kind], Text: ev.Text, On: ev.On,
		Activity: activity(ev.Activity), Question: question(ev.Question),
		Context: Context(ev.Context), PermissionMode: ev.Mode,
		Steps: steps(ev.Steps), Quiet: Quiet(ev.Quiet),
	}
	if ev.Kind == reply.Added {
		out.Added = added(ev.Addition)
	}
	return out
}

func activity(a reply.Activity) Activity {
	return Activity{ID: a.ID, Title: a.Title, State: fromReplyState[a.State], Output: a.Output, Cut: a.Cut, Change: a.Change, Took: a.Took, Declined: a.Declined}
}

func steps(all []reply.Step) []Step {
	return convert(all, func(s reply.Step) Step { return Step{Text: s.Text, State: fromReplyState[s.State]} })
}

func added(a reply.Addition) *Added {
	return &Added{ID: a.ID, Text: a.Text, Files: convert(a.Files, func(f reply.File) File { return File(f) })}
}

func question(q reply.Question) Question {
	return Question{ID: q.ID, Text: q.Text, Reason: q.Reason, Plan: q.Plan, At: q.At, Choices: convert(q.Choices, fromReplyChoice)}
}

func convertParts(parts []reply.Part, given func(question string) (answer, words string)) []Part {
	return convert(parts, func(p reply.Part) Part {
		out := Part{Text: p.Text, Thought: p.Thought}
		if p.Activity != nil {
			a := activity(*p.Activity)
			out.Activity = &a
		}
		if p.Question != nil {
			q := question(*p.Question)
			q.Answer, q.Words = given(q.ID)
			out.Question = &q
		}
		if p.Added != nil {
			out.Added = added(*p.Added)
		}
		return out
	})
}

// facts completes what the engine told with what is known without it. id is the model's, which
// stands in known where nobody knows its title.
func facts(result reply.Result, known Facts, id string) Facts {
	told := result.Facts
	known.TokensIn, known.TokensOut = told.TokensIn, told.TokensOut
	known.ContextUsed, known.ContextSize = result.Context.Used, result.Context.Size
	known.Duration = time.Since(known.Sent)
	if told.Engine != "" {
		known.Engine = told.Engine
	}
	if told.Model != "" && (known.Model == id || !sameName(told.Model, known.Model)) { // one model, one spelling
		known.Model = told.Model
	}
	return known
}

// sameName reports whether two names differ only in capitals, spaces and signs.
func sameName(a, b string) bool {
	letters := func(name string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' {
				return unicode.ToLower(r)
			}
			return -1
		}, name)
	}
	return letters(a) == letters(b)
}

// toSaid keeps what both sides said in a turn: the user's message with the
// files and the text that came with it, and the texts of the reply.
func toSaid(t Turn) reply.Said {
	var asked, answered []string
	if t.About != "" {
		asked = append(asked, "[sent along with the message: "+t.About+"]")
	}
	if t.Text != "" {
		asked = append(asked, t.Text)
	}
	for _, f := range t.Files {
		asked = append(asked, "[attached file: "+f.Path+"]")
	}
	if t.SecondReply != nil && t.discussed() {
		return reply.Said{User: strings.Join(asked, "\n"), Reply: t.talkedOver()}
	}
	if said := spoken(t.Reply); said != "" {
		answered = append(answered, said)
	}
	if r := t.SecondReply; r != nil {
		if said := spoken(r.Reply); said != "" {
			answered = append(answered, pair.Beside(r.model(), pair.Shorten(said)))
		}
	}
	return reply.Said{User: strings.Join(asked, "\n"), Reply: strings.Join(answered, "\n\n")}
}

// planSaid is a plan that the user was asked to approve, with the answer, for an engine that
// was not there. It is "" for any other question.
func planSaid(q *Question, shorten bool) string {
	if q == nil || q.Plan == "" {
		return ""
	}
	answer := "gave no answer"
	for _, c := range q.Choices {
		if q.Answer != "" && c.ID == q.Answer {
			answer = "chose \"" + c.Label + "\""
		}
	}
	plan := q.Plan
	if shorten {
		plan = pair.Shorten(plan)
	}
	return "[The user was asked to approve the plan below and " + answer + ".]\n" + plan
}

// withPlans puts the plans of a reply among its texts, for an engine that goes on with it.
func withPlans(parts []reply.Part, given func(question string) (answer, words string)) []reply.Part {
	return convert(parts, func(p reply.Part) reply.Part {
		if p.Question != nil {
			q := question(*p.Question)
			q.Answer, _ = given(q.ID)
			if said := planSaid(&q, false); said != "" {
				return reply.Part{Text: said}
			}
		}
		return p
	})
}

// spoken is the text of a reply, with what the user added to it and the plans that they were
// asked about.
func spoken(parts []Part) string {
	return spokenWithPlans(parts, true)
}

func spokenWithPlans(parts []Part, shorten bool) string {
	var all []string
	for _, p := range parts {
		if p.Text != "" {
			all = append(all, p.Text)
		}
		if said := planSaid(p.Question, shorten); said != "" {
			all = append(all, said)
		}
		if p.Added != nil {
			all = append(all, "[the user added meanwhile: "+p.Added.Text+"]")
		}
	}
	return strings.Join(all, "\n\n")
}

// spokenText is what Find looks at in a saved turn: both sides' text.
func spokenText(body []byte) string {
	var t Turn
	if json.Unmarshal(body, &t) != nil {
		return ""
	}
	said := []string{t.Text}
	for _, p := range t.Reply {
		if p.Text != "" {
			said = append(said, p.Text)
		}
		if p.Question != nil && p.Question.Plan != "" {
			said = append(said, p.Question.Plan)
		}
		if p.Added != nil {
			said = append(said, p.Added.Text)
		}
	}
	if t.SecondReply != nil {
		said = append(said, spoken(t.SecondReply.Reply))
	}
	return strings.Join(said, "\n")
}
