package work

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/work/terms"
	"github.com/Zen1th53/marshal/internal/work/tools"
)

// Conversation is a conversation as it goes on now, for the work that is ordered in it.
type Conversation struct {
	// Engine is the engine, model and effort of the model that leads. An empty Model or
	// Effort is the engine's own default, and is kept so for the work.
	Engine EngineChoice
	Mode   Mode // its permission mode now; when it is not known, the user is asked before a worker starts
	// Free says that this mode lets the engine change files without asking. Without it the
	// user is asked before a worker starts, so leave it false when it is not known.
	Free bool
	// EngineName and ModelName are for the screen; empty: the IDs.
	EngineName, ModelName string
}

// Terms are what an order from a conversation is held to. They are filled in here; an
// order of a window leaves them empty and names its Mode beside them.
type Terms struct {
	Exact bool // the engine, model and effort are settled: what is empty stays so
	Mode  Mode // the permission mode to begin in; empty: that of the settings

	conversation string
	who          string // who does it, for the screen
	ask          bool   // the user is asked before it starts
}

// in is these terms with the mode that an order names, when it names one.
func (t Terms) in(m Mode) Terms {
	if m.ID != "" {
		t.Mode = m
	}
	return t
}

type conversationKey struct{}

// termsOf settles who does work that is ordered with a tool, by the conversation that ctx
// comes from. With exact the order itself is complete.
func (h *Head) termsOf(ctx context.Context, role Role, ordered EngineChoice, exact bool) (EngineChoice, Terms, error) {
	id, _ := ctx.Value(conversationKey{}).(string)
	t := Terms{conversation: id}
	now, known := h.needs.Conversation(id)
	known = known && now.Engine.Engine != ""
	var err error
	switch {
	case exact:
	case known:
		var start EngineChoice
		if h.needs.Start != nil && ordered.Engine != "" && ordered.Engine != now.Engine.Engine {
			start = h.needs.Start()
		}
		ordered = h.settledBy(role, ordered, now, start)
	default:
		if ordered, err = h.settledFor(role, ordered); err != nil {
			return ordered, t, err
		}
	}
	t.Exact = true
	if known && ordered.Engine == now.Engine.Engine {
		t.Mode = now.Mode
	}
	if t.Mode == (Mode{}) && h.needs.StartMode != nil {
		t.Mode = h.needs.StartMode(ordered.Engine)
	}
	engine, model := h.namesOf(ordered, now, h.learn(ordered))
	t.who = terms.Who(engine, model, ordered.Effort, cmp.Or(t.Mode.Name, t.Mode.ID))
	t.ask = role == Worker && !(known && now.Free && now.Mode != (Mode{}))
	return ordered, t, nil
}

func (h *Head) settledBy(role Role, ordered EngineChoice, now Conversation, start EngineChoice) EngineChoice {
	from := terms.From{Conversation: terms.Choice(now.Engine), Start: terms.Choice(start)}
	if role == Worker && h.needs.Worker != nil {
		from.Worker = func(engine string) terms.Choice { return terms.Choice(h.needs.Worker(engine)) }
	}
	return EngineChoice(terms.Settle(terms.Choice(ordered), from))
}

// learned is what StepTitle has to know of the engines before it is asked.
type learned struct {
	engines map[string]string    // their names
	models  map[[2]string]string // the names of the models, by engine and model
	modes   map[string]Mode      // the mode of the settings for each
	start   EngineChoice
}

// learn asks for what StepTitle needs: of every engine, of what the settings have for
// workers and for a new conversation, and of what is ordered now. No engine may be locked.
func (h *Head) learn(ordered ...EngineChoice) learned {
	l := learned{engines: map[string]string{}, models: map[[2]string]string{}, modes: map[string]Mode{}}
	if old := h.learned.Load(); old != nil {
		maps.Copy(l.models, old.models) // also those of earlier orders
	}
	all := slices.Clone(ordered)
	if h.needs.Start != nil {
		l.start = h.needs.Start()
		all = append(all, l.start)
	}
	if h.needs.Worker != nil {
		all = append(all, h.needs.Worker(""))
	}
	if h.needs.Engines != nil {
		for _, e := range h.needs.Engines() {
			l.engines[e.ID] = e.Name
			all = append(all, EngineChoice{Engine: e.ID})
			if h.needs.Worker != nil {
				all = append(all, h.needs.Worker(e.ID))
			}
		}
	}
	for _, c := range all {
		if c.Engine == "" {
			continue
		}
		if _, asked := l.modes[c.Engine]; !asked && h.needs.StartMode != nil {
			l.modes[c.Engine] = h.needs.StartMode(c.Engine)
		}
		if h.needs.Titles != nil {
			engine, model := h.needs.Titles(c.Engine, c.Model)
			l.engines[c.Engine] = cmp.Or(l.engines[c.Engine], engine)
			if model != "" {
				l.models[[2]string{c.Engine, c.Model}] = model
			}
		}
	}
	h.learned.Store(&l)
	return l
}

// LearnNames asks again for the names that StepTitle shows. Call it when the models of an
// engine were read only after a conversation had been opened: until then a step names the
// model that Settings has for workers by its ID. No engine may be locked.
func (h *Head) LearnNames() { h.learn() }

// namesOf are the names of an engine and its model as far as they are known.
func (h *Head) namesOf(c EngineChoice, now Conversation, l learned) (engine, model string) {
	engine = cmp.Or(l.engines[c.Engine], c.Engine)
	model = cmp.Or(l.models[[2]string{c.Engine, c.Model}], c.Model)
	if c.Engine == now.Engine.Engine {
		engine = cmp.Or(now.EngineName, engine)
		if c.Model == now.Engine.Model {
			model = cmp.Or(now.ModelName, model)
		}
	}
	return engine, model
}

// StepTitle is ToolTitle that also says what a worker is started for and who does it:
// the engine, the model and the permission mode. arguments are the call's, as JSON; they
// can be nil or not whole yet. It never waits and calls no engine, so it can be asked
// while the session of the conversation is locked; of the needs it uses only Conversation,
// Worker and the store, and beside them what was learned when the tools were given out and
// at the last order.
func (h *Head) StepTitle(conversation, tool string, arguments []byte) string {
	title := h.ToolTitle(tool)
	roles := map[string]Role{"work_build": Worker, "work_again": Worker, "work_plan": Planner, "work_design": Designer, "work_check_plan": Reviewer, "work_review": Reviewer}
	role, starts := roles[tool]
	var c tools.Call
	if !starts || json.Unmarshal(arguments, &c) != nil || c == nil {
		return title
	}
	now, known := h.needs.Conversation(conversation)
	if !known || now.Engine.Engine == "" {
		return title
	}
	var l learned
	if last := h.learned.Load(); last != nil {
		l = *last
	}
	what, ordered := c.Text("order"), choiceOf(c)
	if id := c.Text("task"); id != "" {
		tasks, _ := h.Tasks()
		for _, t := range tasks {
			if t.ID == id {
				what = TitleOf(t)
			}
		}
	}
	if id := c.Text("run"); id != "" {
		if k, err := h.load(id); err == nil {
			what = k.Task.Title
			if c.Yes("same") {
				ordered = inOwnSession(k.Choice, ordered)
			}
		}
	}
	if !c.Yes("same") {
		ordered = h.settledBy(role, ordered, now, l.start)
	} else if ordered.Engine == "" {
		return title // the only one that fits; who that is, the answer says
	}
	mode := l.modes[ordered.Engine]
	if ordered.Engine == now.Engine.Engine && now.Mode != (Mode{}) {
		mode = now.Mode
	}
	engine, model := h.namesOf(ordered, now, l)
	title += " (" + terms.Who(engine, model, ordered.Effort, cmp.Or(mode.Name, mode.ID)) + ")"
	if what != "" {
		title += ": " + oneLine(what, 72)
	}
	return title
}

// inOwnSession is who goes on in a worker's own session: the one it belongs to, unless
// the order names another.
func inOwnSession(own, ordered EngineChoice) EngineChoice {
	if ordered.Engine != "" && ordered.Engine != own.Engine {
		return ordered
	}
	return EngineChoice(terms.Settle(terms.Choice(ordered), terms.From{Conversation: terms.Choice(own)}))
}

const (
	asksWords  = "waits for your Yes or No."
	noWords    = "was not started, because you said No."
	saidNo     = "You said No, so this worker was not started."
	waitsForIt = "It starts when you say Yes."
	sayYes     = "yes"
)

// askFirst asks the user whether a worker may start. Nothing of it is there yet but its
// place in the list. yes is false after a No and after a stop; no tells the first of them.
func (h *Head) askFirst(ctx context.Context, j *job, o BuildOrder, again bool, note string) (yes, no bool) {
	card := terms.Order{Title: o.Task.Title, Do: o.Task.Do, Who: o.Terms.who, Again: again, Note: note, Merge: o.Then.Merge}
	if o.Then.Review {
		card.Reviewer = o.Then.Terms.who
	}
	q := Question{ID: "start-" + j.id, Text: terms.Card(card), At: time.Now(),
		Choices: []Choice{{ID: sayYes, Label: "Yes, start it"}, {ID: "no", Label: "No", No: true}}}
	click := make(chan startAnswer, 1)
	j.mu.Lock()
	j.start, j.waits, j.asked = click, waitsForIt, []Question{q}
	j.mu.Unlock()
	j.tell(Event{Kind: Asked, Question: q})
	h.changed()
	var answer startAnswer
	select {
	case answer = <-click:
	case <-ctx.Done():
	}
	j.mu.Lock()
	said := answer.choice
	j.start, j.waits, j.agreed = nil, "", said == sayYes
	if j.agreed && answer.engine.Engine != "" {
		if answer.engine.Engine != j.with.Engine {
			j.account = ""
		}
		j.with, j.terms.Mode = answer.engine, answer.mode
	}
	if ctx.Err() == nil { // else as with every question that a stop leaves behind
		j.asked = nil
	}
	j.mu.Unlock()
	h.changed()
	if said != sayYes {
		return false, said != ""
	}
	h.note(j.id, j.about, "started")
	h.tell(j.about, "started")
	return true, false
}

type startAnswer struct {
	choice string
	engine EngineChoice
	mode   Mode
}

// AnswerWith selects the worker and permission mode with the start click.
// Only a pending start question accepts a replacement.
func (h *Head) AnswerWith(jobID, question, choice string, engine EngineChoice, mode Mode) error {
	if choice == sayYes && engine.Engine == "" {
		return errors.New("Choose an engine for this worker.")
	}
	if choice == sayYes && mode.ID == "" && h.needs.StartMode != nil {
		mode = h.needs.StartMode(engine.Engine)
	}
	j := h.job(jobID)
	if j == nil || !j.clicked(question, startAnswer{choice, engine, mode}) {
		return errors.New("This start question is no longer open.")
	}
	return nil
}

// clicked takes the answer to the question of askFirst. mine is false for another one.
func (j *job) clicked(question string, answer startAnswer) (mine bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.start == nil || question != "start-"+j.id || j.ended || j.ctx.Err() != nil || answer.choice != sayYes && answer.choice != "no" {
		return false
	}
	j.start <- answer // it has room for the one
	j.start, j.asked = nil, nil
	return true
}

// notAgreed reports whether it needs a Yes that the user has not given yet, also before
// the question is there.
func (j *job) notAgreed() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.terms.ask && !j.agreed
}
