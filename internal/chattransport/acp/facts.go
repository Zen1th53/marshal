package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

const (
	maxName    = 200 // characters of a name or title
	maxMeaning = 400 // characters of a description or a step
	maxIgnored = 32  // unknown options named in the log of one process
)

// known is what the agent has said about itself and its session. The reading
// goroutine writes it, and Session.mu guards it. A list is replaced and never
// changed, because the reports on the stream share it.
type known struct {
	facts chattransport.Facts
	ids   map[chattransport.Option]string // the agent's names of the options it takes
	owner string                          // the model the owner chose in this process

	// What the agent said about its account; see Options.ReadsAccount.
	signIn     chattransport.SignInState
	stateKnown bool // signIn came in the protocol's own words
}

// note changes what is known. A changed report goes on the stream once the
// session is open; always sends it even when nothing changed.
func (g *generation) note(always bool, change func(*known)) {
	s := g.s
	s.mu.Lock()
	before := g.known.facts
	change(&g.known)
	now := g.known.facts
	news := g.ready && (always || !reflect.DeepEqual(before, now))
	own := g.ready && s.options.Provider == "claude" && g.choosing == 0
	s.mu.Unlock()
	if news {
		g.report()
	}
	if from, to := modelName(before.Model), modelName(now.Model); own && from != "" && to != "" && from != to {
		// The owner chose no model: with some modes the agent takes another one.
		g.closeText(&g.own)
		g.event(g.turn(), chattransport.Event{Kind: chattransport.EventError, Text: "The model changed: " + from + " → " + to,
			EventRecord: chattransport.EventRecord{Note: chattransport.NoteModel}})
	}
}

// modelName is the present model as the agent's list calls it. Two IDs of one
// model have one name.
func modelName(f chattransport.ModelFacts) string {
	for _, m := range f.List {
		if m.ID == f.Current && m.Name != "" {
			return m.Name
		}
	}
	return f.Current
}

func (g *generation) report() {
	g.s.mu.Lock()
	facts, turn := g.known.facts, g.running
	g.s.mu.Unlock()
	g.observe(chattransport.Observation{Turn: turn, Facts: &facts}, chattransport.Event{Kind: chattransport.EventFacts})
}

// learn takes an update that is about the session and not part of the
// conversation. It reports false for every other one.
func (g *generation) learn(kind string, raw json.RawMessage) bool {
	switch kind {
	case "available_commands_update":
		var in struct {
			Commands *[]struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"availableCommands"`
		}
		if json.Unmarshal(raw, &in) != nil || in.Commands == nil {
			break
		}
		commands := []chattransport.ProviderCommand{}
		for _, c := range *in.Commands {
			name := strings.TrimPrefix(c.Name, "/")
			if name == "" || strings.ContainsFunc(name, notInName) {
				continue // it could not be typed
			}
			// The protocol does not tell skills from other commands.
			commands = append(commands, chattransport.ProviderCommand{Name: name, Description: chattransport.OneLine(c.Description, maxMeaning)})
		}
		g.note(false, func(k *known) { k.facts.Commands = commands })
	case "usage_update":
		var in struct {
			Used *int64 `json:"used"`
			Size *int64 `json:"size"`
			Cost *struct {
				Amount   *float64 `json:"amount"`
				Currency string   `json:"currency"`
			} `json:"cost"`
		}
		if json.Unmarshal(raw, &in) != nil {
			break
		}
		if in.Used != nil && *in.Used < 0 {
			in.Used = nil
		}
		if in.Size != nil && *in.Size <= 0 {
			in.Size = nil
		}
		if c := in.Cost; c != nil && c.Currency == "USD" && c.Amount != nil && *c.Amount >= 0 && !math.IsInf(*c.Amount, 0) && g.turn() != "" {
			g.cost = c.Amount
		}
		if in.Used != nil || in.Size != nil {
			g.note(false, func(k *known) {
				k.facts.Context = chattransport.ContextFacts{Used: in.Used, Size: in.Size, At: time.Now()}
			})
		}
	case "session_info_update":
		var in struct {
			Title json.RawMessage            `json:"title"`
			Meta  map[string]json.RawMessage `json:"_meta"`
		}
		var title string
		// A title left out stays; null takes it away.
		if json.Unmarshal(raw, &in) == nil && len(in.Title) > 0 && json.Unmarshal(in.Title, &title) == nil {
			g.note(false, func(k *known) { k.facts.Title = chattransport.OneLine(title, maxName) })
		}
		if key := g.s.options.Compaction; key != "" && g.ready {
			g.compactedIn(in.Meta[key])
		}
		if key := g.s.options.Retrying; key != "" && g.ready {
			g.retrying(in.Meta[key])
		}
	case "notice":
		if g.ready {
			g.noticed(raw)
		} else if !g.repeating() && len(g.early) < maxEarlyNotices {
			g.early = append(g.early, slices.Clone(raw))
		}
	case "compaction_update":
		if g.ready {
			g.compactions(raw)
		}
	case "compaction_summary_chunk": // for the agent, not for the owner
	case "plan":
		var in struct {
			Entries *[]struct {
				Content string `json:"content"`
				Status  string `json:"status"`
			} `json:"entries"`
		}
		if json.Unmarshal(raw, &in) != nil || in.Entries == nil {
			break
		}
		states := map[string]chattransport.StepState{
			"pending": chattransport.StepPending, "in_progress": chattransport.StepRunning, "completed": chattransport.StepDone,
		}
		steps := []chattransport.Step{}
		for _, e := range *in.Entries {
			steps = append(steps, chattransport.Step{Text: chattransport.OneLine(e.Content, maxMeaning), State: states[e.Status]})
		}
		g.note(false, func(k *known) { k.facts.Steps = steps })
	case "current_mode_update":
		var in struct {
			Mode string `json:"currentModeId"`
		}
		if json.Unmarshal(raw, &in) == nil && in.Mode != "" {
			g.note(false, func(k *known) { k.facts.Mode.Current = in.Mode })
		}
	case "config_option_update":
		if options, ok := readOptions(raw); ok {
			g.logIgnored(options)
			g.note(false, func(k *known) { k.adopt(options) })
		}
	default:
		return false
	}
	return true
}

// compactedIn reads the end of a compaction from the _meta of an update.
func (g *generation) compactedIn(raw json.RawMessage) {
	var in struct {
		Status string `json:"status"`
		Error  struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if absent(raw) || json.Unmarshal(raw, &in) != nil {
		return
	}
	g.compactedSaid(in.Status, in.Error.Message)
}

// compactedSaid says in the conversation that the agent shortened it, or that it
// could not.
func (g *generation) compactedSaid(status, why string) {
	e := chattransport.Event{Kind: chattransport.EventError, EventRecord: chattransport.EventRecord{Note: chattransport.NoteCompacted}}
	switch status {
	case "completed":
		e.Text = g.s.options.Name + " shortened the conversation"
	case "failed":
		e.Note = chattransport.NoteWarning
		e.Text = g.s.options.Name + " could not shorten the conversation"
		if why := chattransport.OneLine(why, 160); why != "" {
			e.Text += ": " + why
		}
	default:
		return
	}
	g.closeText(&g.own)
	g.event(g.turn(), e)
}

func notInName(r rune) bool { return r <= ' ' || r == 0x7f || r >= 0x80 && r <= 0xa0 }

// learnSession reads what the reply that opens a session says besides its ID.
func (g *generation) learnSession(raw json.RawMessage) {
	var in struct {
		Meta json.RawMessage `json:"_meta"`
	}
	_ = json.Unmarshal(raw, &in)
	models, modes := readOldLists(raw)
	options, ok := readOptions(raw)
	g.logIgnored(options)
	g.note(false, func(k *known) {
		if models.Current != "" || models.List != nil {
			k.facts.Model = models
		}
		if modes.Current != "" || modes.List != nil {
			k.facts.Mode = modes
		}
		if ok {
			k.adopt(options)
		}
		if plan := g.s.options.Plan; plan != nil && !absent(in.Meta) {
			k.facts.Plan = chattransport.OneLine(plan(in.Meta), maxName)
		}
	})
}

// readOldLists reads the form that agents used before options, and that some
// still send beside them.
func readOldLists(raw json.RawMessage) (models chattransport.ModelFacts, modes chattransport.ModeFacts) {
	var in struct {
		Models, Modes json.RawMessage
	}
	_ = json.Unmarshal(raw, &in)
	var m struct {
		Current string `json:"currentModelId"`
		List    []struct {
			ID   string `json:"modelId"`
			Name string `json:"name"`
		} `json:"availableModels"`
	}
	if !absent(in.Models) && json.Unmarshal(in.Models, &m) == nil {
		models.Current = m.Current
		for _, o := range m.List {
			if o.ID != "" {
				models.List = append(models.List, chattransport.ModelOption{ID: o.ID, Name: chattransport.OneLine(o.Name, maxName)})
			}
		}
	}
	var d struct {
		Current string `json:"currentModeId"`
		List    []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"availableModes"`
	}
	if !absent(in.Modes) && json.Unmarshal(in.Modes, &d) == nil {
		modes.Current = d.Current
		for _, o := range d.List {
			if o.ID != "" {
				modes.List = append(modes.List, chattransport.ModeOption{ID: o.ID, Name: chattransport.OneLine(o.Name, maxName), Meaning: chattransport.OneLine(o.Description, maxMeaning)})
			}
		}
	}
	return models, modes
}

// option is one setting of a session.
type option struct {
	id      string
	means   chattransport.Option // "" for one that Marshal does not know
	current string
	values  []optionValue // nil when the agent gave no list
}

type optionValue struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

var categories = map[string]chattransport.Option{
	"model": chattransport.OptionModel, "thought_level": chattransport.OptionLevel, "mode": chattransport.OptionMode,
}

// readOptions reads the configOptions of a reply or an update. They are always
// the whole set. ok is false when there is none. An option that cannot be read
// does not harm the others.
func readOptions(raw json.RawMessage) (options []option, ok bool) {
	var in struct {
		Options []json.RawMessage `json:"configOptions"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Options == nil {
		return nil, false
	}
	for _, item := range in.Options {
		var o struct {
			ID       string            `json:"id"`
			Category string            `json:"category"`
			Type     string            `json:"type"`
			Current  any               `json:"currentValue"`
			Values   []json.RawMessage `json:"options"`
		}
		if json.Unmarshal(item, &o) != nil || o.ID == "" {
			continue
		}
		current, isText := o.Current.(string)
		means := categories[o.Category]
		if !isText || o.Type != "" && o.Type != "select" || slices.ContainsFunc(options, func(other option) bool { return other.means == means }) {
			means = ""
		}
		found := option{id: o.ID, means: means, current: current}
		if o.Values != nil {
			found.values = []optionValue{}
		}
		for _, value := range o.Values {
			var group struct {
				Values []optionValue `json:"options"`
			}
			var one optionValue
			switch {
			case json.Unmarshal(value, &group) == nil && group.Values != nil:
				found.values = append(found.values, group.Values...)
			case json.Unmarshal(value, &one) == nil:
				found.values = append(found.values, one)
			}
		}
		found.values = slices.DeleteFunc(found.values, func(v optionValue) bool { return v.Value == "" })
		options = append(options, found)
	}
	return options, true
}

// logIgnored names the options that Marshal does not know, each once.
func (g *generation) logIgnored(options []option) {
	for _, o := range options {
		if o.means == "" && !slices.Contains(g.ignored, o.id) && len(g.ignored) < maxIgnored {
			g.ignored = append(g.ignored, o.id)
			log.Printf("%s: ignored session option %q", g.s.options.Name, chattransport.OneLine(o.id, 80))
		}
	}
}

// adopt replaces the settings by the agent's present ones. A level can be gone
// because the new model has none. What only the old lists named stays.
func (k *known) adopt(options []option) {
	ids := map[chattransport.Option]string{}
	for _, means := range []chattransport.Option{chattransport.OptionModel, chattransport.OptionLevel, chattransport.OptionMode} {
		i := slices.IndexFunc(options, func(o option) bool { return o.means == means })
		var o option
		if i >= 0 {
			o = options[i]
			ids[means] = o.id
		} else if k.ids[means] == "" {
			continue
		}
		switch means {
		case chattransport.OptionModel:
			var list []chattransport.ModelOption
			if o.values != nil {
				list = []chattransport.ModelOption{}
			}
			for _, v := range o.values {
				list = append(list, chattransport.ModelOption{ID: v.Value, Name: chattransport.OneLine(v.Name, maxName)})
			}
			k.facts.Model = chattransport.ModelFacts{Current: o.current, List: list}
		case chattransport.OptionLevel:
			var list []string
			if o.values != nil {
				list = []string{}
			}
			var names map[string]string
			for _, v := range o.values {
				list = append(list, v.Value)
				if name := chattransport.OneLine(v.Name, maxName); name != "" && !strings.EqualFold(name, v.Value) {
					if names == nil {
						names = map[string]string{}
					}
					names[v.Value] = name
				}
			}
			k.facts.Level = chattransport.LevelFacts{Current: o.current, List: list, Names: names}
		case chattransport.OptionMode:
			var list []chattransport.ModeOption
			if o.values != nil {
				list = []chattransport.ModeOption{}
			}
			for _, v := range o.values {
				list = append(list, chattransport.ModeOption{ID: v.Value, Name: chattransport.OneLine(v.Name, maxName), Meaning: chattransport.OneLine(v.Description, maxMeaning)})
			}
			k.facts.Mode = chattransport.ModeFacts{Current: o.current, List: list}
		}
	}
	k.ids = ids
	if k.owner != k.facts.Model.Current {
		k.owner = "" // the agent went on to another model
	}
	if k.owner != "" {
		k.facts.Model.ChosenBy = chattransport.ChosenByOwner
	}
}

func current(f chattransport.Facts, o chattransport.Option) string {
	switch o {
	case chattransport.OptionModel:
		return f.Model.Current
	case chattransport.OptionLevel:
		return f.Level.Current
	case chattransport.OptionMode:
		return f.Mode.Current
	}
	return ""
}

// set asks the agent for one choice and takes over what its reply says. then
// runs on the reading goroutine after that; its error is the one of set.
func (g *generation) set(ctx context.Context, c chattransport.Choice, still func() bool, then func(chattransport.Facts) error) error {
	const method = "session/set_config_option"
	s := g.s
	s.mu.Lock()
	id := g.known.ids[c.Option]
	s.mu.Unlock()
	if id == "" {
		return s.unsupported("choosing a " + string(c.Option) + " here")
	}
	if c.Option == chattransport.OptionModel {
		s.mu.Lock()
		g.choosing++
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			g.choosing--
			s.mu.Unlock()
		}()
	}
	err := g.client.exchange(ctx, method, map[string]string{"sessionId": g.id, "configId": id, "value": c.Value}, still, func(raw json.RawMessage, err error) error {
		if err != nil {
			return err
		}
		options, ok := readOptions(raw)
		if !ok {
			return errors.New("the reply does not say what is set now")
		}
		g.logIgnored(options)
		var now chattransport.Facts
		g.note(true, func(k *known) {
			if c.Option == chattransport.OptionModel {
				k.owner = c.Value
			}
			k.adopt(options)
			now = k.facts
		})
		return then(now)
	})
	return g.failed(method, err)
}

// setAtLaunch makes the last of these choices before the session is handed
// over. If the agent does not end up with all of them, the launch fails, so that
// no message can reach another model or run in another mode.
func (g *generation) setAtLaunch(ctx context.Context, choices []chattransport.Choice, then func() error) error {
	return g.set(ctx, choices[len(choices)-1], nil, func(facts chattransport.Facts) error {
		for _, c := range choices {
			switch now := current(facts, c.Option); now {
			case c.Value:
			case "":
				return fmt.Errorf("%w: %s does not say which %s it uses; chosen was %q", chattransport.ErrNotOffered, g.s.options.Name, c.Option, c.Value)
			default:
				return fmt.Errorf("%w: %s uses %s %q; chosen was %q", chattransport.ErrNotOffered, g.s.options.Name, c.Option, now, c.Value)
			}
		}
		return then()
	})
}

// launchChoices are the present Options.Choices. The model comes first, since
// the levels depend on it.
func (s *Session) launchChoices() []chattransport.Choice {
	s.mu.Lock()
	defer s.mu.Unlock()
	order := []chattransport.Option{chattransport.OptionModel, chattransport.OptionLevel, chattransport.OptionMode}
	choices := slices.Clone(s.choices)
	slices.SortStableFunc(choices, func(a, b chattransport.Choice) int {
		return slices.Index(order, a.Option) - slices.Index(order, b.Option)
	})
	return choices
}

// Configure makes the owner's choice in the running process.
func (s *Session) Configure(ctx context.Context, c chattransport.Choice) error {
	if err := ctx.Err(); err != nil {
		return chattransport.Refuse(err)
	}
	s.mu.Lock()
	g, err := s.usableLocked()
	if err == nil {
		err = g.known.facts.Offers(c)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	err = g.set(ctx, c, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !g.over
	}, func(now chattransport.Facts) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if current(now, c.Option) != c.Value {
			return nil
		}
		// The next process must not go back to the choice before this one, nor
		// be asked for a level that the new model does not have.
		for i := range s.choices {
			o := s.choices[i].Option
			if o == c.Option || o == chattransport.OptionLevel && c.Option == chattransport.OptionModel {
				s.choices[i].Value = current(now, o)
			}
		}
		s.choices = slices.DeleteFunc(s.choices, func(c chattransport.Choice) bool { return c.Value == "" })
		return nil
	})
	if errors.Is(err, errNotSent) {
		return chattransport.Refuse(err)
	}
	return err
}

// used reads what a turn used from the reply that ends it. The counts are those
// of this turn. The protocol has no time of the model.
func used(reply json.RawMessage) *chattransport.Usage {
	var in struct {
		Usage struct {
			Output     *int64 `json:"outputTokens"`
			Input      *int64 `json:"inputTokens"`
			CacheRead  *int64 `json:"cachedReadTokens"`
			CacheWrite *int64 `json:"cachedWriteTokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(reply, &in) != nil || in.Usage.Output == nil || *in.Usage.Output < 0 {
		return nil
	}
	counted := func(n *int64) *int64 {
		if n != nil && *n < 0 {
			return nil
		}
		return n
	}
	return &chattransport.Usage{OutputTokens: in.Usage.Output, InputTokens: counted(in.Usage.Input),
		CacheReadTokens: counted(in.Usage.CacheRead), CacheWriteTokens: counted(in.Usage.CacheWrite)}
}

var _ chattransport.Configurer = (*Session)(nil)
