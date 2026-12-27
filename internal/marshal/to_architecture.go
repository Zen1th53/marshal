package marshal

import (
	"cmp"
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/settings"
)

// openMap gives the architecture branch the project, a folder for its files and
// an engine that draws. It scans nothing.
func (r *root) openMap() (*architecture.Project, error) {
	keep, err := r.opened.Place("architecture")
	if err != nil {
		return nil, err
	}
	return r.architecture.Open(architecture.Needs{Folder: r.opened.Folder, Keep: keep, ConverseWith: r.converse, Who: r.whoDraws})
}

// whoDraws is who draws a map or reads a part when the window names nobody: the engine
// and the model of the last message in this project, or else what a new conversation
// starts with.
func (r *root) whoDraws() architecture.Worker {
	start := r.startOrLeading()
	all, _ := r.conversation.Conversations()
	var last conversation.Summary
	for _, s := range all {
		if s.Last.After(last.Last) {
			last = s
		}
	}
	if last.ID != "" {
		if c, err := r.conversation.Open(last.ID); err == nil && len(c.Turns) > 0 {
			if t := c.Turns[len(c.Turns)-1]; t.Engine != "" && !r.off(t.Engine) {
				start = settings.Start{Engine: t.Engine, Model: t.Model, Effort: t.Effort}
			}
		}
	}
	return r.workerNamed(architecture.Worker{Engine: start.Engine, Model: start.Model, Effort: start.Effort})
}

// workerNamed adds the names for the screen. The first list of models can take as long as
// an installation, so it is not waited for; until it is there only the engine has a name.
func (r *root) workerNamed(who architecture.Worker) architecture.Worker {
	for _, e := range r.engines.Engines() {
		if e.Name == who.Engine {
			who.EngineName = e.Title
		}
	}
	if who.EngineName == "" {
		return who
	}
	account := r.accounts()[who.Engine]
	listed := make(chan engines.Models, 1)
	go func() {
		all, _ := r.engines.ModelsOf(context.Background(), who.Engine, account)
		listed <- all
	}()
	select {
	case all := <-listed:
		id := cmp.Or(who.Model, all.Usual)
		for _, m := range all.List {
			if m.ID == id {
				who.ModelName = m.Name
			}
		}
	case <-time.After(2 * time.Second):
	}
	return who
}

// converse opens an engine session for one text about the map and closes it after
// the reply. What the opening tells, such as an installation, comes before the reply.
func (r *root) converse(ctx context.Context, who architecture.Worker, text string) (<-chan architecture.Event, func(question, choice string) error) {
	out := make(chan architecture.Event, 16)
	var s engines.Session // set before the first question can come
	go func() {
		defer close(out)
		told := false
		if who.Engine == "" {
			start := r.startOrLeading()
			who.Engine, who.Model, who.Effort = start.Engine, start.Model, start.Effort
		}
		mode, failure := r.startModeOfWork(who.Engine)
		if failure == nil {
			s, failure = r.openSession(ctx, engines.Order{
				Engine: who.Engine, Folder: r.opened.Folder, Model: who.Model, Effort: who.Effort, Mode: mode,
			}, false, func(line string) {
				select {
				case out <- architecture.Event{Kind: architecture.KindProgress, Text: line}:
					told = true
				default: // nobody reads at the moment, and the opening must not wait
				}
			})
		}
		if failure != nil {
			out <- architecture.Event{Kind: architecture.KindFailed, Text: failure.Text}
			return
		}
		defer func() { _ = r.engines.Close(s) }()
		if told { // the last line of the opening is no longer true
			out <- architecture.Event{Kind: architecture.KindProgress}
		}
		plan, _ := ctx.Value(planTalkKey{}).(*planTalk)
		if plan != nil {
			out <- plan.waits()
		}
		for e := range r.engines.Send(ctx, s, engines.Message{Text: text}) {
			for _, e := range plan.hears(toMapEvent(e)) {
				out <- e
			}
		}
	}()
	return out, func(question, choice string) error { return r.answer(s, question, choice) }
}

func toMapEvent(e engines.Event) architecture.Event {
	if withdrawn(e) {
		return architecture.Event{Kind: architecture.KindWithdrawn, Question: architecture.Question{ID: e.Question.ID}}
	}
	switch e.Kind {
	case engines.KindText:
		return architecture.Event{Kind: architecture.KindText, Text: e.Text}
	case engines.KindThinking:
		return architecture.Event{Kind: architecture.KindThinking, Thinking: architecture.Thinking(e.Thinking)}
	case engines.KindActivity:
		return architecture.Event{Kind: architecture.KindActivity, Activity: architecture.Activity{
			ID: e.Activity.ID, Title: e.Activity.Title, State: string(e.Activity.State)}}
	case engines.KindQuestion:
		return architecture.Event{Kind: architecture.KindQuestion, Question: architecture.Question{
			ID: e.Question.ID, Text: e.Question.Text, Reason: e.Question.Reason, Plan: e.Question.Plan,
			Choices: convert(e.Question.Choices, func(c engines.Choice) architecture.Choice {
				return architecture.Choice{ID: c.ID, Label: c.Label, No: c.No}
			})}}
	case engines.KindFinished:
		return architecture.Event{Kind: architecture.KindFinished, Finished: architecture.Finished{
			Engine: e.Finished.Engine, Model: e.Finished.Model,
			TokensIn: int(e.Finished.TokensIn), TokensOut: int(e.Finished.TokensOut), Took: e.Finished.Duration}}
	}
	return architecture.Event{Kind: architecture.KindFailed, Text: e.Failed.Text}
}
