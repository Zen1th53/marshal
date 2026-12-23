package app

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

func init() {
	registerSessionOperation(func(_ context.Context, h *ExecutionHost, c control.SessionCommand, _ control.ReadFacts) (control.SessionReply, error) {
		session, driver, err := h.hostedSession(c.Session)
		if err != nil {
			return control.SessionReply{}, err
		}
		return control.SessionReply{Facts: h.sessionFacts(session, driver)}, nil
	})
}

// hostedTurn is what the driver's stream says about the newest turn.
type hostedTurn struct {
	id, shown      string // shown is its ID in the transcript
	state          string
	started, first time.Time

	// The requests that wait for the owner, since when at least one does, and
	// how long earlier ones took.
	asks  map[string]bool
	since time.Time
	took  time.Duration
}

func (t *hostedTurn) asked(id string, at time.Time) {
	if len(t.asks) == 0 {
		t.asks, t.since = map[string]bool{}, at
	}
	t.asks[id] = true
}

func (t *hostedTurn) answered(id string, at time.Time) {
	if !t.asks[id] {
		return
	}
	if delete(t.asks, id); len(t.asks) == 0 {
		t.took += max(at.Sub(t.since), 0)
	}
}

// ownerTook is how long the turn has waited for the owner so far.
func (t *hostedTurn) ownerTook(at time.Time) time.Duration {
	if len(t.asks) == 0 {
		return t.took
	}
	return t.took + max(at.Sub(t.since), 0)
}

// ownerAnswers ends the wait for one request. It comes before the provider gets
// the answer, because the provider can go on at once.
func (d *hostedDriver) ownerAnswers(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.turn != nil {
		d.turn.answered(id, time.Now())
	}
}

const (
	hostedTurnRunning     = "running"
	hostedTurnEnded       = "ended"
	hostedTurnFailed      = "failed"
	hostedTurnInterrupted = "interrupted"
)

func (d *hostedDriver) beginTurn(turn chattransport.Turn) {
	shown := turn.ID
	if session := d.session(); session != nil {
		session.mu.Lock()
		if session.turn.ID == turn.ID && session.shownAs != "" {
			shown = session.shownAs
		}
		session.mu.Unlock()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.turn = &hostedTurn{id: turn.ID, shown: shown, state: hostedTurnRunning, started: time.Now()}
	d.refused, d.why = "", ""
}

// dropTurn forgets a turn that the provider did not take.
func (d *hostedDriver) dropTurn(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.turn != nil && d.turn.id == id && d.turn.state == hostedTurnRunning {
		d.turn = nil
	}
}

// followTurnLocked keeps the times of the newest turn and what the last answer
// took. It notes on o how long the turn has waited for the owner.
func (d *hostedDriver) followTurnLocked(o *chattransport.Observation) {
	at := o.At
	if at.IsZero() {
		at = time.Now()
	}
	if d.turn != nil {
		if o.Ask != nil && (o.Turn == "" || string(o.Turn) == d.turn.id) {
			d.turn.asked(o.Ask.ID, at)
		}
		d.turn.answered(o.Withdrawn, at)
	}
	if o.Event == nil {
		return
	}
	id := string(o.Turn)
	if id == "" {
		id = o.Event.TurnID
	}
	mine := d.turn != nil && d.turn.id == id && d.turn.state == hostedTurnRunning
	switch o.Event.Kind {
	case chattransport.EventText, chattransport.EventTextDelta:
		if mine {
			o.OwnerTook = d.turn.ownerTook(at)
		}
		if mine && o.Parent == "" && d.turn.first.IsZero() {
			d.turn.first = at.Add(-o.OwnerTook)
		}
	case chattransport.EventResult:
		if mine {
			switch {
			case !o.Event.IsError:
				d.turn.state = hostedTurnEnded
			case o.Event.Text == "interrupted":
				d.turn.state = hostedTurnInterrupted
			default:
				d.turn.state = hostedTurnFailed
			}
		}
		if u := o.Usage; u != nil {
			d.usage = usageReading(u, at)
		}
	case chattransport.EventExit:
		if d.turn != nil && d.turn.state == hostedTurnRunning {
			d.turn.state = hostedTurnInterrupted
		}
	}
}

// usageReading gives what a turn used its wire form; nil stays unknown.
func usageReading(u *chattransport.Usage, at time.Time) *control.UsageReading {
	if u == nil {
		return nil
	}
	out := &control.UsageReading{OutputTokens: u.OutputTokens, InputTokens: u.InputTokens, CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens, At: at}
	if u.ModelMs != nil {
		took := time.Duration(*u.ModelMs) * time.Millisecond
		out.ModelTime = &took
	}
	return out
}

func (d *hostedDriver) now() chattransport.Facts {
	d.mu.Lock()
	defer d.mu.Unlock()
	facts, _ := d.view.Facts()
	return facts
}

// shownRef leaves out an ID that a client could not send back.
func shownRef(id string) control.Ref {
	if ref := control.Ref(id); ref.Valid() {
		return ref
	}
	return ""
}

// sessionFacts is what is known about a conversation, in the form a client gets.
// What nobody has said stays unknown.
func (h *ExecutionHost) sessionFacts(session *HostSession, driver *hostedDriver) *control.SessionFacts {
	conversation := session.State().Conversation
	can := driver.Capabilities()
	driver.mu.Lock()
	facts, generation := driver.view.Facts()
	turn, usage, notes := driver.turn, driver.usage, slices.Clone(driver.notes)
	if turn != nil {
		same := *turn
		turn = &same
	}
	chosen := map[chattransport.Option]string{}
	for option, value := range driver.wanted {
		chosen[option] = value
	}
	driver.mu.Unlock()

	out := &control.SessionFacts{
		Generation: generation, Provider: shownRef(conversation.Provider), CLIVersion: facts.CLIVersion, Connection: conversation.Connection, Account: facts.Account, Plan: facts.Plan,
		Title: control.Text(facts.Title), ConversationID: shownRef(conversation.ProviderSession), Usage: usage,
		Can: control.Abilities{Steer: &can.Steer, Stop: &can.Interrupt, Permission: &can.Permissions, Question: &can.Questions, Resume: &can.Resume,
			Copy: &can.Fork, Compact: &can.Compact, Pictures: &can.Pictures, EmbeddedFiles: &can.EmbeddedFiles},
	}
	if generation == 0 {
		out.Generation = conversation.Generation
	}
	if facts.SignIn != chattransport.SignInUnknown {
		in := facts.SignIn == chattransport.SignedIn
		out.SignedIn = &in
	}
	if facts.Steps != nil {
		out.Todo = make([]control.PlanStep, 0, len(facts.Steps))
		for _, step := range facts.Steps {
			out.Todo = append(out.Todo, control.PlanStep{Step: control.Text(step.Text), State: string(step.State)})
		}
	}
	if facts.Commands != nil {
		out.Commands = make([]control.ProviderCommand, 0, len(facts.Commands))
		for _, c := range facts.Commands {
			if name := shownRef(c.Name); name != "" {
				out.Commands = append(out.Commands, control.ProviderCommand{Name: name, Description: control.Text(c.Description), Kind: control.ProviderCommandKind(c.Kind)})
			}
		}
	}

	out.Model = shownChoices(facts.Model.Current, chosen[chattransport.OptionModel], facts.Model.List, func(m chattransport.ModelOption) control.Choice {
		return control.Choice{ID: control.Ref(m.ID), Name: m.Name}
	})
	if out.Model.ChosenBy == "" {
		out.Model.ChosenBy = control.ChosenBy(facts.Model.ChosenBy)
	}
	out.Level = shownChoices(facts.Level.Current, chosen[chattransport.OptionLevel], facts.Level.List, func(level string) control.Choice {
		return control.Choice{ID: control.Ref(level), Name: cmp.Or(facts.Level.Names[level], level)}
	})
	out.Mode = shownChoices(facts.Mode.Current, chosen[chattransport.OptionMode], facts.Mode.List, func(m chattransport.ModeOption) control.Choice {
		return control.Choice{ID: control.Ref(m.ID), Name: m.Name, Meaning: control.Text(m.Meaning), Forbidden: m.Forbidden}
	})

	if kept := chosen[optionSandbox]; kept != "" && conversation.Connection == connectionDirect {
		out.KeptMode = shownRef(kept)
	}

	model, level := cmp.Or(facts.Model.Exact, facts.Model.Current), facts.Level.Current
	if chosen[chattransport.OptionModel] == "" {
		// Nobody changed what the conversation was started with.
		model = cmp.Or(model, driver.started.model)
		if facts.Level.List == nil {
			level = cmp.Or(level, driver.started.level)
		}
	}
	out.RunsModel, out.RunsLevel = shownRef(model), shownRef(level)

	if c := facts.Context; c.Used != nil || c.Size != nil {
		out.Context = &control.ContextReading{Used: c.Used, Size: c.Size, At: c.At}
	}
	if facts.Helpers != nil {
		out.Helpers = make([]control.SessionHelper, 0, len(facts.Helpers))
		for _, helper := range facts.Helpers {
			out.Helpers = append(out.Helpers, control.SessionHelper{Name: control.Text(helper.Name), State: string(helper.State), Call: shownRef(helper.Call), Kind: string(helper.Kind)})
		}
	}
	if facts.Servers != nil {
		out.ToolServers = make([]control.ToolServer, 0, len(facts.Servers))
		for _, server := range facts.Servers {
			tool := control.ToolServer{Name: control.Text(server.Name)}
			if server.State != chattransport.ServerUnknown {
				connected := server.State == chattransport.ServerConnected
				tool.Connected = &connected
			}
			out.ToolServers = append(out.ToolServers, tool)
		}
	}
	if turn != nil {
		out.Turn = &control.TurnFacts{ID: shownRef(turn.shown), State: turn.state, StartedAt: &turn.started}
		if !turn.first.IsZero() {
			out.Turn.FirstWordsAt = &turn.first
		}
	}
	out.Signals = control.HostSignals{Warnings: notes}
	if polling := h.runtime.pollingService.Load(); polling != nil {
		out.Signals.CodexCard = polling.CodexCard()
		out.Signals.Warnings = append(out.Signals.Warnings, guardWarnings(polling.HostGuard())...)
	}
	out.Signals.OutsideEdits = ChangedCoreCopies(h.runtime.ProjectRoot())
	if conversation.Provider == "claude" {
		reads := settingscatalog.ClaudeLimitsReadAllowed()
		out.Signals.ReadsLimits = &reads
	}
	return out
}

// shownChoices turns a list of the provider into choices. An entry whose ID a
// client could not send back is left out; an unknown list stays unknown.
func shownChoices[T any](current, chosen string, list []T, show func(T) control.Choice) control.Choices {
	out := control.Choices{Current: shownRef(current)}
	if current != "" && current == chosen {
		out.ChosenBy = control.ChosenByOwner
	}
	if list == nil {
		return out
	}
	out.Options = make([]control.Choice, 0, len(list))
	for _, option := range list {
		if choice := show(option); choice.ID.Valid() {
			out.Options = append(out.Options, choice)
		}
	}
	return out
}
