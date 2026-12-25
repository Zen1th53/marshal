package work

import (
	"cmp"
	"context"
	"encoding/json"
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
// order of a window leaves them empty.
type Terms struct {
	Conversation string // where it was ordered
	Exact        bool   // the engine, model and effort are settled: what is empty stays so
	Mode         Mode   // the permission mode to begin in; empty: that of the settings

	who string // who does it, for the screen
	ask bool   // the user is asked before it starts
}

type conversationKey struct{}

// termsOf settles who does work that is ordered with a tool, by the conversation that ctx
// comes from. With exact the order itself is complete.
func (h *Head) termsOf(ctx context.Context, role Role, ordered EngineChoice, exact bool) (EngineChoice, Terms, error) {
	id, _ := ctx.Value(conversationKey{}).(string)
	t := Terms{Conversation: id}
	if id == "" || h.needs.Conversation == nil {
		return ordered, t, nil
	}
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
	engine, model := h.namesOf(ordered, now)
	if h.needs.Titles != nil && model == ordered.Model {
		_, title := h.needs.Titles(ordered.Engine, ordered.Model)
		model = cmp.Or(title, model)
	}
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

// namesOf are the names of an engine and its model as far as they are at hand.
func (h *Head) namesOf(c EngineChoice, now Conversation) (engine, model string) {
	engine, model = c.Engine, c.Model
	if all := h.engineNames.Load(); all != nil {
		if at := slices.IndexFunc(*all, func(n Named) bool { return n.ID == c.Engine }); at >= 0 {
			engine = (*all)[at].Name
		}
	}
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
// Worker and the store.
func (h *Head) StepTitle(conversation, tool string, arguments []byte) string {
	title := h.ToolTitle(tool)
	roles := map[string]Role{"work_build": Worker, "work_again": Worker, "work_plan": Planner, "work_design": Designer, "work_check_plan": Reviewer, "work_review": Reviewer}
	role, starts := roles[tool]
	var c tools.Call
	if !starts || conversation == "" || h.needs.Conversation == nil || json.Unmarshal(arguments, &c) != nil || c == nil {
		return title
	}
	now, known := h.needs.Conversation(conversation)
	if !known || now.Engine.Engine == "" {
		return title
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
		ordered = h.settledBy(role, ordered, now, EngineChoice{})
	} else if ordered.Engine == "" {
		return title // the only one that fits; who that is, the answer says
	}
	if ordered.Engine != now.Engine.Engine && ordered.Model == "" {
		return title // what a new conversation begins with may have one, and that cannot be asked here
	}
	mode := ""
	if ordered.Engine == now.Engine.Engine {
		mode = cmp.Or(now.Mode.Name, now.Mode.ID)
	}
	engine, model := h.namesOf(ordered, now)
	title += " (" + terms.Who(engine, model, ordered.Effort, mode) + ")"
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
	click := make(chan string, 1)
	j.mu.Lock()
	j.start, j.waits, j.asked = click, waitsForIt, []Question{q}
	j.mu.Unlock()
	j.tell(Event{Kind: Asked, Question: q})
	h.changed()
	said := ""
	select {
	case said = <-click:
	case <-ctx.Done():
	}
	j.mu.Lock()
	j.start, j.waits = nil, ""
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

// clicked takes the answer to the question of askFirst. mine is false for another one.
func (j *job) clicked(question, choice string) (mine bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.start == nil || question != "start-"+j.id {
		return false
	}
	j.start <- choice // it has room for the one
	j.start, j.asked = nil, nil
	return true
}

// isAsking reports whether the user has not answered yet whether it may start.
func (j *job) isAsking() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.start != nil
}
