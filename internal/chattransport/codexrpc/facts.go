//go:build governed

package codexrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/usage"
)

const (
	// askWait bounds one question about Codex itself. Nothing waits for the
	// answer; without it that one part stays unknown.
	askWait = 20 * time.Second

	maxPages    = 50
	maxEntries  = 1000
	serverPage  = 20  // tool servers in one reply, which lists all their tools
	maxHelpers  = 64  // helpers remembered at one time
	maxEarly    = 100 // steps of a helper that wait for the call that made it
	nameLimit   = 200 // characters of a name, and the longest usable ID
	meaningSize = 300 // characters of a description or a step
)

// part is one thing Codex is asked about itself. Each can fail alone.
type part int

const (
	partModels part = iota
	partAccount
	partModes
	partSkills
	partServers
	partCount
)

// knowledge is what one process said about itself and its thread. Only the
// reader of events changes it, and only it reports, so the reports have the
// order of the stream. Session.mu guards what others read.
type knowledge struct {
	now    chattransport.Facts
	models []model           // nil while the list is unknown
	skills map[string]string // the file of each usable skill
	// pending is the choice Codex is being asked for.
	pending *chattransport.Choice
	held    pick                // choices that go with the next message
	before  chattransport.Facts // the facts without the held choices

	// The rest belongs to the reader of events.
	told                 chattransport.Facts // the last report
	answered             bool                // the pending choice was already reported
	helpers              []helper
	busy, again, settled [partCount]bool
}

type model struct {
	id, name string
	levels   []string
	usual    string // the level Codex uses when nobody chose one
	blind    bool   // it takes no pictures
}

type helper struct {
	thread string
	named  bool // by Codex, and not only after its task
	early  []chattransport.Observation
	chattransport.Helper
}

// later runs f in the reader of events, after everything Codex said so far.
// When nothing more is read, f does not run.
func (g *generation) later(f func()) { _ = g.client.deliver(Message{run: f}) }

// ask asks for parts, each in the background. A part that changes while it is
// being read is read again.
func (g *generation) ask(parts ...part) {
	for _, p := range parts {
		if g.known.busy[p] {
			g.known.again[p] = true
			continue
		}
		g.known.busy[p] = true
		g.s.wg.Add(1) // the reader of events is still counted, so this is in time
		go func() {
			defer g.s.wg.Done()
			ctx, cancel := context.WithTimeout(g.s.life, askWait)
			defer cancel()
			apply, err := g.read(ctx, p)
			if err != nil {
				apply = nil
			}
			g.later(func() { g.learned(p, apply) })
		}()
	}
}

// learned takes the answer about one part. Without one, what was known stays.
func (g *generation) learned(p part, apply func(*knowledge)) {
	k := &g.known
	k.busy[p] = false
	if k.again[p] {
		k.again[p] = false
		g.ask(p)
		return
	}
	k.settled[p] = true
	lost := ""
	g.s.mu.Lock()
	if apply != nil {
		apply(k)
	}
	if p == partSkills && k.now.Commands == nil {
		k.now.Commands = ownCommands() // these need no list
	}
	if m := k.held.model; m != "" && k.models != nil && k.find(m) == nil {
		// It was never sent, and Codex would refuse the next message for it.
		lost, k.held.model, k.held.level = m, "", ""
		k.now.Model, k.now.Level = k.before.Model, k.before.Level
	}
	k.listLocked()
	g.s.mu.Unlock()
	if lost != "" {
		g.event(nil, chattransport.Event{Kind: chattransport.EventError, Text: "Codex no longer offers the model " + lost + ", so it is not used", EventRecord: chattransport.EventRecord{Note: chattransport.NoteModel}})
	}
	g.publish(false)
}

func (k *knowledge) find(id string) *model {
	if i := slices.IndexFunc(k.models, func(m model) bool { return m.id == id }); i >= 0 {
		return &k.models[i]
	}
	return nil
}

// listLocked brings the lists of models and levels up to date.
func (k *knowledge) listLocked() {
	k.now.Model.List, k.now.Level.List = nil, nil
	if k.models == nil {
		return
	}
	k.now.Model.List = make([]chattransport.ModelOption, 0, len(k.models))
	for _, m := range k.models {
		k.now.Model.List = append(k.now.Model.List, chattransport.ModelOption{ID: m.id, Name: m.name})
	}
	if m := k.find(k.now.Model.Current); m != nil {
		k.now.Level.List = m.levels
	}
}

// publish reports the facts when they changed, or in any case with always. The
// first report waits until the short questions are answered, so that the owner
// does not see a model without its list.
func (g *generation) publish(always bool) bool {
	k := &g.known
	if !always && !(k.settled[partModels] && k.settled[partAccount] && k.settled[partModes]) {
		return false
	}
	g.s.mu.Lock()
	f := k.now
	g.s.mu.Unlock()
	f.Servers = slices.Clone(f.Servers)
	for _, h := range k.helpers {
		f.Helpers = append(f.Helpers, h.Helper)
	}
	if !always && reflect.DeepEqual(f, k.told) {
		return false
	}
	k.told = f
	g.emit(chattransport.Observation{Event: &chattransport.Event{Kind: chattransport.EventFacts}, Facts: &f})
	return true
}

// change edits the facts and reports them.
func (g *generation) change(edit func(*chattransport.Facts)) {
	g.s.mu.Lock()
	edit(&g.known.now)
	g.s.mu.Unlock()
	g.publish(false)
}

// read asks Codex about one part and returns how the answer changes the facts.
func (g *generation) read(ctx context.Context, p part) (func(*knowledge), error) {
	switch p {
	case partModels:
		return g.readModels(ctx)
	case partAccount:
		return g.readAccount(ctx)
	case partModes:
		return g.readModes(ctx)
	case partSkills:
		return g.readSkills(ctx)
	}
	return g.readServers(ctx)
}

// list reads every page of a list. A list that is cut short is an error: half
// of it would look like the whole.
func (g *generation) list(ctx context.Context, method string, params map[string]any) ([]json.RawMessage, error) {
	all := []json.RawMessage{}
	seen := map[string]bool{}
	for range maxPages {
		raw, err := g.client.Request(ctx, method, params)
		if err != nil {
			return nil, err
		}
		var page struct {
			Data []json.RawMessage `json:"data"`
			Next string            `json:"nextCursor"`
		}
		if json.Unmarshal(raw, &page) != nil || page.Data == nil {
			return nil, fmt.Errorf("the reply to %s is unreadable", method)
		}
		all = append(all, page.Data...)
		switch {
		case len(all) > maxEntries:
			return nil, fmt.Errorf("%s has too many entries", method)
		case page.Next == "":
			return all, nil
		case seen[page.Next]:
			return nil, fmt.Errorf("%s repeats a page", method)
		}
		seen[page.Next] = true
		params["cursor"] = page.Next
	}
	return nil, fmt.Errorf("%s has too many pages", method)
}

// usableID reports whether text can be shown and sent back unchanged.
func usableID(text string) bool {
	return text != "" && !strings.Contains(text, " ") && chattransport.OneLine(text, nameLimit) == text
}

func (g *generation) readModels(ctx context.Context) (func(*knowledge), error) {
	entries, err := g.list(ctx, "model/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	models := []model{}
	for _, raw := range entries {
		var in struct {
			// A thread and a message name a model by this, and not by its id.
			Model  string `json:"model"`
			Name   string `json:"displayName"`
			Hidden bool   `json:"hidden"`
			Usual  string `json:"defaultReasoningEffort"`
			Levels []struct {
				Level string `json:"reasoningEffort"`
			} `json:"supportedReasoningEfforts"`
			Takes []string `json:"inputModalities"` // older versions do not say
		}
		if json.Unmarshal(raw, &in) != nil || in.Hidden || !usableID(in.Model) {
			continue
		}
		m := model{id: in.Model, name: firstOf(chattransport.OneLine(in.Name, nameLimit), in.Model), levels: []string{},
			blind: in.Takes != nil && !slices.Contains(in.Takes, "image")}
		for _, l := range in.Levels {
			if usableID(l.Level) {
				m.levels = append(m.levels, l.Level)
			}
		}
		if slices.Contains(m.levels, in.Usual) {
			m.usual = in.Usual
		}
		models = append(models, m)
	}
	return func(k *knowledge) { k.models = models }, nil
}

func (g *generation) readAccount(ctx context.Context) (func(*knowledge), error) {
	raw, err := g.client.Request(ctx, "account/read", map[string]any{})
	if err != nil {
		return nil, err
	}
	var in struct {
		Account *struct {
			Type  string `json:"type"`
			Email string `json:"email"`
			Plan  string `json:"planType"`
		} `json:"account"`
		Needed *bool `json:"requiresOpenaiAuth"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Account == nil && in.Needed == nil {
		return nil, errors.New("the reply to account/read is unreadable")
	}
	var label, plan string
	state := chattransport.SignInUnknown // some model services need no sign-in
	switch {
	case in.Account != nil:
		state = chattransport.SignedIn
		plan = usage.PlanLabel("codex", in.Account.Plan)
		switch in.Account.Type {
		case "chatgpt":
			label = usage.MaskEmail(in.Account.Email)
		case "apiKey":
			label = "API key"
		case "amazonBedrock":
			label = "Amazon Bedrock"
		case "gcp":
			label = "Google Cloud"
		}
	case *in.Needed:
		state = chattransport.SignedOut
	}
	return func(k *knowledge) { k.now.Account, k.now.Plan, k.now.SignIn = label, plan, state }, nil
}

// modeMeanings are Marshal's words; Codex only names its modes.
var modeMeanings = map[string]string{
	"plan":    "Codex asks questions and works out a plan first",
	"default": "Codex works on the message directly",
}

// readModes reads Codex's collaboration modes. Versions without them refuse.
func (g *generation) readModes(ctx context.Context) (func(*knowledge), error) {
	entries, err := g.list(ctx, "collaborationMode/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	modes := []chattransport.ModeOption{}
	for _, raw := range entries {
		var in struct{ Name, Mode string }
		if json.Unmarshal(raw, &in) == nil && usableID(in.Mode) {
			modes = append(modes, chattransport.ModeOption{ID: in.Mode, Name: firstOf(chattransport.OneLine(in.Name, nameLimit), in.Mode), Meaning: modeMeanings[in.Mode]})
		}
	}
	return func(k *knowledge) { k.now.Mode.List = modes }, nil
}

// Codex's own commands exist only on its screen. These two are requests of the
// protocol.
const (
	commandCompact = "compact"
	commandReview  = "review"
)

func ownCommands() []chattransport.ProviderCommand {
	return []chattransport.ProviderCommand{
		{Name: commandCompact, Description: "Shorten the conversation to free up context", Kind: chattransport.CommandProvider},
		{Name: commandReview, Description: "Review the uncommitted changes, or what you describe after the command", Kind: chattransport.CommandProvider},
	}
}

func (g *generation) readSkills(ctx context.Context) (func(*knowledge), error) {
	entries, err := g.list(ctx, "skills/list", map[string]any{"cwds": []string{g.dir}})
	if err != nil {
		return nil, err
	}
	commands, files := ownCommands(), map[string]string{}
	for _, raw := range entries {
		var in struct {
			Skills []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Short       string `json:"shortDescription"`
				Path        string `json:"path"`
				Enabled     bool   `json:"enabled"`
				Interface   struct {
					Short string `json:"shortDescription"`
				} `json:"interface"`
			} `json:"skills"`
		}
		_ = json.Unmarshal(raw, &in)
		for _, skill := range in.Skills {
			taken := slices.ContainsFunc(commands, func(c chattransport.ProviderCommand) bool { return c.Name == skill.Name })
			if !skill.Enabled || skill.Path == "" || taken || !usableID(skill.Name) || len(commands) >= maxEntries {
				continue
			}
			files[skill.Name] = skill.Path
			commands = append(commands, chattransport.ProviderCommand{
				Name: skill.Name, Kind: chattransport.CommandSkill,
				Description: chattransport.OneLine(firstOf(skill.Interface.Short, skill.Short, skill.Description), meaningSize),
			})
		}
	}
	return func(k *knowledge) { k.now.Commands, k.skills = commands, files }, nil
}

var serverStates = map[string]chattransport.ServerState{
	"connected": chattransport.ServerConnected, "ready": chattransport.ServerConnected,
	"failed": chattransport.ServerFailed, "cancelled": chattransport.ServerFailed,
	"authenticationRequired": chattransport.ServerFailed,
}

func (g *generation) readServers(ctx context.Context) (func(*knowledge), error) {
	entries, err := g.list(ctx, "mcpServerStatus/list", map[string]any{"threadId": g.thread, "detail": "toolsAndAuthOnly", "limit": serverPage})
	if err != nil {
		return nil, err
	}
	return func(k *knowledge) {
		servers := []chattransport.ToolServer{}
		for _, raw := range entries {
			var in struct {
				Name  string `json:"name"`
				State string `json:"runtimeStatus"`
			}
			if json.Unmarshal(raw, &in) != nil || in.State == "disabled" {
				continue
			}
			in.Name = chattransport.OneLine(in.Name, nameLimit)
			same := func(s chattransport.ToolServer) bool { return s.Name == in.Name }
			if in.Name == "" || slices.ContainsFunc(servers, same) {
				continue
			}
			state := serverStates[in.State]
			if i := slices.IndexFunc(k.now.Servers, same); in.State == "" && i >= 0 {
				state = k.now.Servers[i].State // from its own message
			}
			servers = append(servers, chattransport.ToolServer{Name: in.Name, State: state})
		}
		k.now.Servers = servers
	}, nil
}

// fact reads the events in which Codex tells of itself.
func (g *generation) fact(m Message) {
	switch m.Method {
	case "thread/tokenUsage/updated":
		g.counted(m)
	case "turn/plan/updated":
		var in struct {
			Plan []struct {
				Step   string `json:"step"`
				Status string `json:"status"`
			} `json:"plan"`
		}
		if json.Unmarshal(m.Params, &in) != nil || len(in.Plan) > maxEntries {
			return
		}
		steps := make([]chattransport.Step, 0, len(in.Plan))
		for _, s := range in.Plan {
			steps = append(steps, chattransport.Step{Text: chattransport.OneLine(s.Step, meaningSize), State: map[string]chattransport.StepState{
				"pending": chattransport.StepPending, "inProgress": chattransport.StepRunning, "completed": chattransport.StepDone,
			}[s.Status]})
		}
		g.change(func(f *chattransport.Facts) { f.Steps = steps })
	case "thread/name/updated":
		var in struct {
			Name string `json:"threadName"`
		}
		if json.Unmarshal(m.Params, &in) == nil {
			g.change(func(f *chattransport.Facts) { f.Title = chattransport.OneLine(in.Name, nameLimit) })
		}
	case "thread/settings/updated":
		g.settings(m)
	case "skills/changed":
		g.ask(partSkills)
	case "account/updated":
		g.ask(partAccount, partModels)
	case "mcpServer/startupStatus/updated":
		var in struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		}
		_ = json.Unmarshal(m.Params, &in)
		if in.Name = chattransport.OneLine(in.Name, nameLimit); in.Name == "" {
			return
		}
		g.change(func(f *chattransport.Facts) {
			server := chattransport.ToolServer{Name: in.Name, State: serverStates[in.Status]}
			if i := slices.IndexFunc(f.Servers, func(s chattransport.ToolServer) bool { return s.Name == in.Name }); i >= 0 {
				f.Servers[i] = server
			} else if len(f.Servers) < maxEntries {
				f.Servers = append(f.Servers, server)
			}
		})
	}
}

// signedOver forgets what belongs to the account of before.
func (g *generation) signedOver() {
	g.s.mu.Lock()
	k := &g.known
	k.now.Account, k.now.Plan, k.now.SignIn, k.models = "", "", chattransport.SignInUnknown, nil
	k.listLocked()
	g.s.mu.Unlock()
	g.publish(false)
}

// counted reads the token counts, which come after every call of the model.
// "last" is that call and so the size of the conversation; "total" is the whole
// thread, and only it can be used to count a turn.
func (g *generation) counted(m Message) {
	var in struct {
		Usage struct {
			Total counts `json:"total"`
			Last  struct {
				All *int64 `json:"totalTokens"`
			} `json:"last"`
			Size *int64 `json:"modelContextWindow"`
		} `json:"tokenUsage"`
	}
	if json.Unmarshal(m.Params, &in) != nil {
		return
	}
	if total := &in.Usage.Total; total.Output != nil {
		if t := g.running(m); t != nil {
			if t.total == nil {
				t.base = g.total
			}
			t.total = total
		}
		g.total = total
	}
	used, size := in.Usage.Last.All, in.Usage.Size
	if used == nil || *used < 0 {
		return
	}
	if size != nil && *size <= 0 {
		size = nil
	}
	g.change(func(f *chattransport.Facts) {
		f.Context = chattransport.ContextFacts{Used: used, Size: size, At: time.Now()}
	})
}

// used is what a completed turn used. Codex does not count an answer that was
// cut off, and gives no time of the model alone.
func (t *turn) used() *chattransport.Usage {
	if t.total == nil || t.base == nil || t.helped || *t.total.Output < *t.base.Output {
		return nil
	}
	return t.total.since(t.base)
}

// counts are the tokens of a whole thread. Codex counts what comes from the
// cache, and what goes into it, as input too.
type counts struct {
	Output *int64 `json:"outputTokens"`
	Input  *int64 `json:"inputTokens"`
	Cached *int64 `json:"cachedInputTokens"`
	Stored *int64 `json:"cacheWriteInputTokens"` // an older Codex does not give it
}

// noCounts are those of a new thread.
func noCounts() *counts {
	return &counts{Output: new(int64), Input: new(int64), Cached: new(int64), Stored: new(int64)}
}

func (c *counts) since(base *counts) *chattransport.Usage {
	more := func(now, before *int64) *int64 {
		if now == nil || before == nil || *now < *before {
			return nil
		}
		n := *now - *before
		return &n
	}
	out := &chattransport.Usage{OutputTokens: more(c.Output, base.Output), CacheReadTokens: more(c.Cached, base.Cached), CacheWriteTokens: more(c.Stored, base.Stored)}
	if input := more(c.Input, base.Input); input != nil && out.CacheReadTokens != nil {
		if *input -= *out.CacheReadTokens; out.CacheWriteTokens != nil {
			*input -= *out.CacheWriteTokens
		}
		if *input >= 0 {
			out.InputTokens = input
		}
	}
	return out
}

// pick is a choice in the words of Codex. An empty field is not chosen.
type pick struct{ model, level, mode string }

// into adds the choices to a request. A mode carries the model and the level
// too, and they are the present ones: its preset would bring a level the owner
// did not choose.
func (p pick) into(params map[string]any, now chattransport.Facts) {
	if p.model != "" {
		params["model"] = p.model
	}
	if p.level != "" {
		params["effort"] = p.level
	}
	if p.mode != "" {
		settings := map[string]any{"model": firstOf(p.model, now.Model.Current), "reasoning_effort": nil, "developer_instructions": nil}
		if level := firstOf(p.level, now.Level.Current); level != "" {
			settings["reasoning_effort"] = level
		}
		params["collaborationMode"] = map[string]any{"mode": p.mode, "settings": settings}
	}
}

// chooseLocked checks a choice against the present lists.
func (k *knowledge) chooseLocked(c chattransport.Choice) (pick, error) {
	if err := k.now.Offers(c); err != nil {
		return pick{}, err
	}
	switch c.Option {
	case chattransport.OptionLevel:
		return pick{level: c.Value}, nil
	case chattransport.OptionMode:
		if k.now.Model.Current == "" {
			return pick{}, chattransport.Refuse(errors.New("Codex did not say which model it uses, and a mode needs one"))
		}
		return pick{mode: c.Value}, nil
	}
	p := pick{model: c.Value}
	if m := k.find(c.Value); !slices.Contains(m.levels, k.now.Level.Current) {
		p.level = m.usual // the present level does not exist there
	}
	return p, nil
}

func (k *knowledge) applyLocked(p pick) {
	if p.model != "" {
		k.now.Model.Current, k.now.Model.ChosenBy = p.model, chattransport.ChosenByOwner
		if m := k.find(p.model); m != nil && !slices.Contains(m.levels, k.now.Level.Current) {
			k.now.Level.Current = ""
		}
	}
	k.now.Level.Current = firstOf(p.level, k.now.Level.Current)
	k.now.Mode.Current = firstOf(p.mode, k.now.Mode.Current)
	k.listLocked()
}

// missing reports whether this version of Codex has no such request.
func missing(err error) bool {
	var no *Error
	return errors.As(err, &no) && (no.Code == CodeMethodNotFound ||
		no.Code == codeInvalidRequest && (strings.Contains(no.Message, "unknown variant") || strings.Contains(no.Message, "experimentalApi")))
}

// Configure sets the model, the level or the mode for the messages after this
// one. A version of Codex that cannot do that at once gets the choice together
// with the next message.
func (s *Session) Configure(ctx context.Context, c chattransport.Choice) error {
	s.mu.Lock()
	g, err := s.usableLocked()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	select {
	case g.choosing <- struct{}{}:
		defer func() { <-g.choosing }()
	case <-ctx.Done():
		return chattransport.Refuse(ctx.Err())
	}
	k := &g.known
	s.mu.Lock()
	if g.over {
		s.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrNotRunning)
	}
	p, err := k.chooseLocked(c)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	k.pending = &c // the event can come before the reply
	params := map[string]any{"threadId": g.thread}
	p.into(params, k.now)
	s.mu.Unlock()

	_, err = g.request(ctx, "thread/settings/update", params)
	hold := missing(err)
	if err != nil && !hold {
		s.mu.Lock()
		k.pending = nil
		s.mu.Unlock()
		g.later(func() { k.answered = false })
		return verdict("the choice of the "+string(c.Option), err)
	}
	done := make(chan struct{})
	g.later(func() {
		s.mu.Lock()
		k.pending = nil
		if hold {
			if k.held == (pick{}) {
				k.before = k.now
			}
			k.held = pick{firstOf(p.model, k.held.model), firstOf(p.level, k.held.level), firstOf(p.mode, k.held.mode)}
		}
		if !k.answered {
			k.applyLocked(p)
		}
		s.mu.Unlock()
		if !k.answered {
			g.publish(true)
		}
		k.answered = false
		close(done)
	})
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("the choice of the %s is uncertain: %w", c.Option, ctx.Err())
	case <-g.client.ended:
		return fmt.Errorf("the choice of the %s is uncertain: %w", c.Option, g.client.Err())
	}
}

// settings reads what Codex uses from the next message on.
func (g *generation) settings(m Message) {
	var in struct {
		Settings struct {
			Model string  `json:"model"`
			Level *string `json:"effort"`
			Mode  struct {
				Mode string `json:"mode"`
			} `json:"collaborationMode"`
		} `json:"threadSettings"`
	}
	if json.Unmarshal(m.Params, &in) != nil || in.Settings.Model == "" {
		return
	}
	level := ""
	if in.Settings.Level != nil {
		level = *in.Settings.Level
	}
	k := &g.known
	g.s.mu.Lock()
	c, match := k.pending, false
	if c != nil {
		match = c.Value == map[chattransport.Option]string{
			chattransport.OptionModel: in.Settings.Model, chattransport.OptionLevel: level, chattransport.OptionMode: in.Settings.Mode.Mode,
		}[c.Option]
	}
	if in.Settings.Model != k.now.Model.Current {
		k.now.Model.Current, k.now.Model.ChosenBy = in.Settings.Model, chattransport.ChosenUnknown
	}
	if match && c.Option == chattransport.OptionModel {
		k.now.Model.ChosenBy = chattransport.ChosenByOwner
	}
	k.now.Level.Current = level
	k.now.Mode.Current = firstOf(in.Settings.Mode.Mode, k.now.Mode.Current)
	k.listLocked()
	g.s.mu.Unlock()
	if g.publish(false) && match {
		k.answered = true
	}
}

// knownHelper returns the helper that runs in a thread, or nil. It is good
// until the next helper comes.
func (g *generation) knownHelper(thread string) *helper {
	k := &g.known
	if i := slices.IndexFunc(k.helpers, func(h helper) bool { return h.thread == thread }); i >= 0 {
		return &k.helpers[i]
	}
	return nil
}

// helper is knownHelper that also remembers a new one.
func (g *generation) helper(thread string) *helper {
	if h := g.knownHelper(thread); h != nil {
		return h
	}
	k := &g.known
	if len(k.helpers) >= maxHelpers {
		old := max(0, slices.IndexFunc(k.helpers, func(h helper) bool { return h.State != chattransport.HelperRunning }))
		k.helpers = slices.Delete(k.helpers, old, old+1)
	}
	k.helpers = append(k.helpers, helper{thread: thread, Helper: chattransport.Helper{Name: "helper", Kind: chattransport.HelperAgent}})
	return &k.helpers[len(k.helpers)-1]
}

var helperStates = map[string]chattransport.HelperState{
	// of a thread, as a call reports it
	"pendingInit": chattransport.HelperRunning, "running": chattransport.HelperRunning,
	"completed": chattransport.HelperDone, "shutdown": chattransport.HelperDone,
	"errored": chattransport.HelperFailed, "interrupted": chattransport.HelperFailed, "notFound": chattransport.HelperFailed,
	// of an activity and of a turn
	"started": chattransport.HelperRunning, "interacted": chattransport.HelperRunning,
	"inProgress": chattransport.HelperRunning, "failed": chattransport.HelperFailed,
}

func (h *helper) call(name string) {
	if name = chattransport.OneLine(name, nameLimit); name != "" {
		h.Name, h.named = name, true
	}
}

// helping notes that helpers work during the owner's turn, and returns it.
func (g *generation) helping() *turn {
	g.s.mu.Lock()
	t := g.turn
	g.s.mu.Unlock()
	if t != nil {
		t.helped = true
	}
	return t
}

// step reports what a helper did. It can begin before Codex names the call that
// made it, and its steps would then look like those of the conversation, so
// they wait for the name.
func (g *generation) step(h *helper, e chattransport.Event) {
	o := chattransport.Observation{Call: e.ToolID, Parent: h.Call, Event: &e}
	t := g.helping()
	if h.Call != "" {
		g.say(t, o)
		return
	}
	if t != nil {
		o.Turn = t.owner
		e.TurnID = string(t.owner)
	}
	if len(h.early) < maxEarly {
		h.early = append(h.early, o)
	}
}

// madeBy names the call that made the helper.
func (g *generation) madeBy(h *helper, call string) {
	h.Call = call
	early := h.early
	h.early = nil
	for _, o := range early {
		o.Parent = call
		g.emit(o)
	}
}

func (i item) helperName() string { return i.AgentPath[strings.LastIndex(i.AgentPath, "/")+1:] }

// helped reads a step of this conversation, or of a helper, that is about
// helpers.
func (g *generation) helped(i item) {
	switch {
	case i.Type == "collabAgentToolCall":
		for _, thread := range i.Receivers {
			h := g.helper(thread)
			if i.Tool == "spawnAgent" {
				g.madeBy(h, i.ID)
				if task := chattransport.OneLine(i.Prompt, 60); task != "" && !h.named {
					h.Name = task
				}
			}
			if state := helperStates[i.Agents[thread].Status]; state != "" {
				h.State = state
			}
		}
	case i.Type == "subAgentActivity" && i.AgentThread != "":
		h := g.helper(i.AgentThread)
		if !h.named {
			h.call(i.helperName())
		}
		if i.Kind == "started" {
			g.madeBy(h, i.ID)
		}
		if state := helperStates[i.Kind]; state != "" {
			h.State = state
		}
	default:
		return
	}
	g.publish(false)
}

// elsewhere reads an event of another thread: helpers have their own.
func (g *generation) elsewhere(m Message) {
	known := g.knownHelper(m.ThreadID) != nil
	var in struct {
		Thread struct {
			Parent string `json:"parentThreadId"`
			Name   string `json:"agentNickname"`
		} `json:"thread"`
		Turn struct {
			Status string `json:"status"`
		} `json:"turn"`
	}
	switch m.Method {
	case "thread/started":
		_ = json.Unmarshal(m.Params, &in)
		if in.Thread.Parent != g.thread && g.knownHelper(in.Thread.Parent) == nil {
			return // for example a copy of this conversation
		}
		h := g.helper(m.ThreadID)
		h.call(in.Thread.Name)
		if h.State == "" {
			h.State = chattransport.HelperRunning
		}
	case "turn/started":
		if !known {
			return
		}
		g.helping()
		g.helper(m.ThreadID).State = chattransport.HelperRunning
	case "turn/completed":
		if !known {
			return
		}
		g.helping()
		_ = json.Unmarshal(m.Params, &in)
		g.helper(m.ThreadID).State = helperStates[in.Turn.Status]
	default:
		return
	}
	g.publish(false)
}
