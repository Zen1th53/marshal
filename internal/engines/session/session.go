package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/session/antigravity"
	"github.com/Zen1th53/marshal/internal/engines/session/claude"
	"github.com/Zen1th53/marshal/internal/engines/session/codex"
	"github.com/Zen1th53/marshal/internal/engines/session/wire"
)

const (
	protocol = 1

	openLimit = time.Minute
	// closeLimit is how long an engine may use to close its session before its
	// input ends.
	closeLimit = 2 * time.Second
	// stopLimit is how long an engine may use to stop an answer. Then its
	// process is ended.
	stopLimit = 10 * time.Second
)

// Order says which engine to open and how.
type Order struct {
	Life     context.Context // ends when Marshal shuts down, cutting short a graceful close
	Engine   string          // "claude", "codex" or "antigravity"
	Download string          // page for an updated program
	Program  string          // starts the adapter, with Args
	Args     []string        //
	Env      []string        // the environment that the adapter may see
	Extra    []string        // what the adapter needs besides
	// Commands are more variables for what the engine runs, as NAME=value. They count
	// before those of Env, and those of Extra before them.
	Commands []string
	Folder   string // where the engine works; absolute

	Model, Effort string // empty for the engine's own
	Servers       []Server
	Mode          string // the engine's permission mode; empty for its own start
	// Resume is the engine's own ID of an earlier conversation to go on with. With
	// Copy it stays as it is, and a copy of it goes on.
	Resume string
	Copy   bool
	// Services leaves the services on that belong to the user's account.
	Services bool
	// Advises opens a session that must change nothing, see advice.go. Mode and Services do
	// not count then.
	Advises bool
	// Look opens the adapter only, without a conversation: for its account, its limits,
	// a sign-in and the list of conversations.
	Look bool

	Quiet time.Duration // see Quiet; 0 for the usual

	// ToolTitle gives the use of a tool of Servers a title, or "". It can be nil. It is
	// called with Session.mu held.
	ToolTitle func(server, tool string, arguments []byte) string

	// SignedIn is told what the engine says about the user's sign-in, and of whom, if
	// it says so. It must return at once and not call the session.
	SignedIn func(in bool, who *Account)
	// ModesChanged is told what Modes returns when the engine changed it, or nil. It
	// is called from another goroutine, never twice at once, and may call the session.
	ModesChanged func(Modes)
}

// Process is the running adapter. Stop ends it with everything it started.
type Process interface {
	Input() io.WriteCloser
	Output() io.ReadCloser
	Stop() error
}

// Starter starts an adapter.
type Starter func(program string, args []string, folder string, env []string) (Process, error)

// Problem is a failure in one plain sentence for the user.
type Problem struct {
	Text string
	// Adapter says that the adapter itself did not work, so that another
	// version of it could do better.
	Adapter   bool
	Uncertain bool // an added message may have reached the engine
	// Page is what one click opens to repair it, and Label says so. Both can be
	// empty.
	Label, Page string
	SignIn      bool  // a sign-in helps
	Gone        bool  // the engine does not have the conversation to go on with
	Limit       Limit // it is because of a used-up limit
}

func (p *Problem) Error() string { return p.Text }

// kind is what differs between the engines.
type kind struct {
	title       string
	signInPage  string
	modes       [][3]string // known without a session; see Documented
	usualMode   string
	reads       string                          // the mode in which, with advice, nothing is changed without a yes; "" is none, see advice.go
	loose       string                          // why there is none, when it only looks as if there were one
	advice      func(meta map[string]any)       // nil, or what else a session needs that only advises
	noShell     bool                            // advice takes the tool for commands away
	swaps       func(mode, model string) string // nil, or a sentence about a mode that answers with another model than the chosen one
	planTool    string                          // asks for the mode in which the engine goes on after a plan
	meta        func(model, effort string) map[string]any
	env         func(env []string, folder string) []string
	member      func(meta json.RawMessage) bool // nil, or whether the reply to an opening shows a sign-in
	own         func(server string, one *tool) bool
	uses        func(server string, one *tool) (tool string, arguments any)
	free        []string // the modes in which it changes files without asking
	carries     bool     // with another model it keeps the effort, where that one has it too
	abort       string   // the ID of a no that ends the engine's turn
	model       string   // taken when the user chose none
	family      func(model string) string
	reserved    func(model string) bool
	call        func(meta json.RawMessage) (tool, helper string)
	command     func(whole string) string                    // nil, or a command without what the engine puts around each
	step        func(title string) string                    // nil, or a better title of a step
	plain       func(tool, title string) string              // nil, or a title without the engine's own names of tools
	ownFile     func(env []string, kind, path string) string // nil, or the title of a step with a file that the engine keeps for itself, or ""
	wantsYes    func(path string, input map[string]any) bool // nil, or whether a call writes a plan that waits for a yes, see approval.go
	shownAnyway func(sentence string) bool                   // set with wantsYes: what is left out of the words after such a plan
	answered    func(meta json.RawMessage) string            // nil, or the name of the model that has answered
	standsFor   func(id, about string) string                // nil, or the name of the model that a choice stands for
	ownWords    string
	asks        string
	late        bool // it reports a call before it knows what the call does
	early       bool // it tells the account and the limits without a session
	helpers     []string
	retry       func(meta json.RawMessage) string // what went wrong before another try, or ""
	silence     time.Duration                     // after which it writes a message anew without a word, or 0; see anew.go
	ways        []string                          // of a sign-in that the adapter does by itself, the best one first
	services    func(env []string) []string
	limitWords  bool                      // a used-up limit is told in words only
	group       func(model string) string // nil, or which models share a limit with this one; "" is not known
	groups      []string                  // those that every account has
}

func nothing(string) string { return "" }

// played lets the played engine ask before every change of a file, whatever its script says.
func played(meta map[string]any) { meta["played"] = map[string]any{"asksBeforeChanges": true} }

var kinds = map[string]kind{
	"claude": {
		title: claude.Title, signInPage: claude.SignInPage, modes: claude.Modes, usualMode: claude.UsualMode, free: claude.Free, reads: claude.Reads, advice: claude.Advice, noShell: true, swaps: claude.Swaps, planTool: claude.PlanTool, meta: claude.Meta, env: claude.Env, model: claude.Model, family: claude.Family,
		reserved: claude.Reserved, call: claude.Call, ownWords: claude.OwnWords, late: true,
		own: claudeTool, uses: claudeUse, helpers: claude.Helpers, services: claude.Services,
		plain: claude.Plain, ownFile: claudeFile, answered: claude.Answered, standsFor: claude.StandsFor,
	},
	"codex": {
		title: codex.Title, signInPage: codex.SignInPage, modes: codex.Modes, usualMode: codex.UsualMode, free: codex.Free, carries: true, reads: codex.Reads, env: codex.Env, family: nothing,
		reserved: func(string) bool { return false }, call: func(json.RawMessage) (string, string) { return "", "" },
		ownWords: codex.OwnWords, asks: codex.Asks, abort: codex.Abort, own: codexTool, uses: codexUse,
		early: true, helpers: codex.Helpers, retry: codex.Retry, silence: codex.Silence, ways: codex.SignInWays, command: codex.Command, step: codex.Step,
	},
	"antigravity": {
		title: antigravity.Title, signInPage: antigravity.SignInPage, modes: antigravity.Modes, usualMode: antigravity.UsualMode, free: antigravity.Free, loose: antigravity.Loose,
		member: antigravity.SignedIn, own: antigravityTool, uses: antigravityUse, ways: antigravity.SignInWays, limitWords: true, group: antigravity.Group, groups: antigravity.UsualGroups,
		ownFile: func(_ []string, kind, path string) string { return antigravity.OwnFile(kind, path) }, wantsYes: antigravity.WantsYes, shownAnyway: antigravity.ShownAnyway,
		env: antigravity.Env, family: nothing,
		reserved: func(string) bool { return false }, call: func(json.RawMessage) (string, string) { return "", "" },
	},
	// The engine for trials, see engines/played. Only its father can start it.
	"played": {
		title: "Played", reads: "look", advice: played, env: func(env []string, _ string) []string { return env }, family: nothing,
		reserved: func(string) bool { return false }, call: func(json.RawMessage) (string, string) { return "", "" },
		own: claudeTool, uses: claudeUse, early: true,
	},
}

// Session is one conversation in one adapter process.
type Session struct {
	kind   kind
	order  Order
	proc   Process
	client *wire.Client
	over   chan struct{} // closed when the adapter says nothing more
	change chan struct{} // full while SetMode or SetModel runs, so that one follows the other

	mu       sync.Mutex
	absent   []string // what is said about servers that are not there
	notes    []string // what is said about the choices
	first    began
	wanted   string // the mode that the user chose, or the engine later; "" is none
	pinned   bool   // an effort was chosen, so the engine does not take its own any more
	choosing bool   // the model is being changed, see SetModel
	id       string
	can      abilities
	options  []Option
	usual    string // the mode that the session started in by itself
	heard    string // the mode that the engine told last by itself
	told     Modes  // what the user of the session knows

	accountRevision uint64 // orders status requests and notifications
	signedIn        *bool  // nil until the engine says something
	account         Account
	news            chan struct{} // gets one when the engine says something about the account

	usable  []Function
	turn    *turn
	context Room
	ran     string // the model that answered last, when it is not certain that it is the chosen one
	asks    map[string]*ask
	ready   bool // it is open, so another mode is a change
	closing bool
	gone    bool

	telling  sync.Mutex // held while ModesChanged runs
	close    sync.Once
	closeErr error
}

type abilities struct {
	pictures, texts, closes, quota  bool
	account, resumes, copies, lists bool
	adds                            bool // a message to a running answer
	ways                            []string
}

// Open starts the adapter and opens a session in it. The error is a *Problem or
// the end of ctx.
func Open(ctx context.Context, o Order, start Starter) (*Session, error) {
	k, ok := kinds[o.Engine]
	if !ok {
		return nil, &Problem{Text: "Marshal does not know this engine."}
	}
	for _, entry := range o.Commands {
		if name, _, ok := strings.Cut(entry, "="); !ok || name == "" || strings.ContainsRune(entry, 0) {
			return nil, &Problem{Text: "Marshal could not prepare the surroundings of " + k.title + "."}
		}
	}
	if o.Advises {
		if k.reads == "" {
			return nil, k.noAdvice()
		}
		o.Mode, o.Services = k.reads, false
	}
	proc, err := start(o.Program, o.Args, o.Folder, append(k.environment(o), o.Extra...))
	if err != nil {
		return nil, &Problem{Text: k.title + " could not be started.", Adapter: true}
	}
	s := &Session{kind: k, order: o, proc: proc, over: make(chan struct{}), change: make(chan struct{}, 1), news: make(chan struct{}, 1), asks: map[string]*ask{}}
	s.client = wire.New(proc.Input(), func() { _ = s.stopProcess() })
	go s.listen()
	limited, cancel := context.WithTimeout(ctx, openLimit)
	defer cancel()
	if err := s.open(limited); err != nil {
		_ = s.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, s.explain(err)
	}
	return s, nil
}

// explain turns the failure of an opening into a sentence.
func (s *Session) explain(err error) error {
	var known *Problem
	var refused *wire.Error
	switch {
	case errors.As(err, &known):
		return known
	case errors.As(err, &refused):
		why := s.refusal(refused)
		if why.signedOut {
			s.mu.Lock()
			s.signed(false)
			s.mu.Unlock()
			return s.signInProblem()
		}
		return &Problem{Text: why.text, Limit: why.limit, Label: why.label, Page: why.page}
	case errors.Is(err, context.DeadlineExceeded):
		return &Problem{Text: s.kind.title + " did not answer in time.", Adapter: true}
	}
	return &Problem{Text: s.kind.title + " ended before it opened a conversation.", Adapter: true}
}

func (k kind) environment(o Order) []string {
	env := k.env(append(surroundings(o.Env), o.Commands...), o.Folder) // of two with one name the last counts
	if o.Services && k.services != nil {
		env = k.services(env)
	}
	return env
}

// open agrees on the protocol, opens the session and makes the choices in it.
func (s *Session) open(ctx context.Context) error {
	if err := s.greet(ctx); err != nil || s.order.Look {
		return err
	}
	return s.begin(ctx)
}

// greet agrees on the protocol and reads what the adapter can do.
func (s *Session) greet(ctx context.Context) error {
	raw, err := s.client.Call(ctx, "initialize", map[string]any{
		"protocolVersion": protocol,
		"clientCapabilities": map[string]any{
			"fs":          map[string]bool{"readTextFile": false, "writeTextFile": false},
			"terminal":    false,
			"elicitation": map[string]any{"form": struct{}{}},
		},
		"clientInfo": map[string]string{"name": "marshal", "title": "Marshal", "version": "0"},
	})
	if err != nil {
		return err
	}
	var hello struct {
		Version int `json:"protocolVersion"`
		Agent   struct {
			Sessions struct {
				Close  json.RawMessage `json:"close"`
				Resume json.RawMessage `json:"resume"`
				Fork   json.RawMessage `json:"fork"`
				List   json.RawMessage `json:"list"`
			} `json:"sessionCapabilities"`
			Prompt struct {
				Image    bool `json:"image"`
				Embedded bool `json:"embeddedContext"`
			} `json:"promptCapabilities"`
			Quota json.RawMessage `json:"quota"`
			Auth  struct {
				Status json.RawMessage `json:"status"`
			} `json:"auth"`
		} `json:"agentCapabilities"`
		Meta struct {
			Steering struct {
				Supported bool `json:"supported"`
			} `json:"steering"`
		} `json:"_meta"`
		Ways []struct {
			ID string `json:"id"`
		} `json:"authMethods"`
	}
	if json.Unmarshal(raw, &hello) != nil || hello.Version != protocol {
		return &Problem{Text: s.kind.title + " and Marshal do not speak the same version of their protocol.", Adapter: true, Label: "Get " + s.kind.title, Page: s.order.Download}
	}
	offers := func(field json.RawMessage) bool { return len(field) > 0 && string(field) != "null" }
	agent := hello.Agent
	can := abilities{pictures: agent.Prompt.Image, texts: agent.Prompt.Embedded, closes: offers(agent.Sessions.Close), quota: offers(agent.Quota),
		account: offers(agent.Auth.Status), resumes: offers(agent.Sessions.Resume), copies: offers(agent.Sessions.Fork), lists: offers(agent.Sessions.List),
		adds: hello.Meta.Steering.Supported}
	for _, way := range hello.Ways {
		can.ways = append(can.ways, way.ID)
	}
	s.mu.Lock()
	s.can = can
	s.mu.Unlock()
	return nil
}

// begin opens a conversation, a new one or an earlier one, and makes the choices in
// it.
func (s *Session) begin(ctx context.Context) error {
	s.mu.Lock()
	can := s.can
	s.mu.Unlock()
	wanted := s.order.Model
	if wanted == "" {
		wanted = s.kind.model
	}
	servers, absent := reachable(s.order.Servers)
	params := map[string]any{"cwd": s.order.Folder, "mcpServers": servers}
	meta := map[string]any{}
	if s.kind.meta != nil {
		meta = s.kind.meta(wanted, s.order.Effort)
	}
	if s.order.Advises && s.kind.advice != nil {
		s.kind.advice(meta)
	}
	if len(meta) > 0 {
		params["_meta"] = meta
	}
	method, err := s.earlier(can, params)
	if err != nil {
		return err
	}
	raw, err := s.client.Call(ctx, method, params)
	if err != nil {
		return s.missing(err)
	}
	var opened struct {
		ID   string          `json:"sessionId"`
		Meta json.RawMessage `json:"_meta"`
	}
	if json.Unmarshal(raw, &opened) != nil || opened.ID == "" && method != resuming {
		return &Problem{Text: s.kind.title + " did not open a conversation.", Adapter: true}
	}
	s.mu.Lock()
	if s.id = opened.ID; method == resuming {
		s.id = s.order.Resume
	}
	s.adopt(raw)
	s.absent, s.wanted = absent, s.order.Mode
	s.usual = s.optionLocked(Mode).current // before a choice can change it
	s.first = began{s.optionLocked(Model).current, s.optionLocked(Effort).current}
	if s.kind.member != nil && s.kind.member(opened.Meta) {
		s.signed(true)
	}
	signedOut := s.signedIn != nil && !*s.signedIn
	s.mu.Unlock()
	if signedOut { // Claude Code opens a session all the same, and refuses the first message
		return s.signInProblem()
	}
	if err := s.pickModel(ctx, wanted, s.order.Model != ""); err != nil {
		return err
	}
	if s.order.Effort != "" {
		if err := s.pin(ctx, s.order.Effort); err != nil {
			return err
		}
	}
	// Last, because a model can bring a mode of its own.
	if s.order.Mode != "" && s.Current(Mode) != s.order.Mode {
		if err := s.Choose(ctx, Mode, s.order.Mode); err != nil {
			var no *Problem
			if s.order.Advises && errors.As(err, &no) {
				return s.kind.noAdvice()
			}
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ready = true
	return s.chosen(wanted)
}

// pickModel sees to it that no message reaches another kind of model than the user chose,
// and that a model which only the user may choose is not taken by itself.
func (s *Session) pickModel(ctx context.Context, wanted string, chosen bool) error {
	family := s.kind.family(wanted)
	now := s.Current(Model)
	list := s.Offered(Model)
	in := func(id string) bool { return slices.ContainsFunc(list, func(c Choice) bool { return c.ID == id }) }
	runs := s.kind.family(now + " " + nameIn(list, now))
	switch {
	case wanted == "" || now == wanted:
		return nil
	case in(wanted):
		return s.Choose(ctx, Model, wanted)
	case family != "" && runs == family:
		return nil
	}
	for _, c := range list {
		if family != "" && s.kind.family(c.ID+" "+c.Name) == family {
			return s.Choose(ctx, Model, c.ID)
		}
	}
	if chosen {
		return &Problem{Text: s.kind.title + " does not offer the model " + plain(wanted, 80) + "."}
	}
	if !s.kind.reserved(now + " " + nameIn(list, now)) {
		return nil
	}
	for _, c := range list {
		if !s.kind.reserved(c.ID+" "+c.Name) && s.kind.family(c.ID+" "+c.Name) != "" {
			return s.Choose(ctx, Model, c.ID)
		}
	}
	return &Problem{Text: s.kind.title + " would use the model " + plain(first(nameIn(list, now), now), 80) + ". Choose a model first."}
}

// listen reads the adapter to its end.
func (s *Session) listen() {
	_ = s.client.Read(s.proc.Output(), s)
	_ = s.proc.Output().Close()
	s.mu.Lock()
	s.gone = true
	s.lost()
	s.mu.Unlock()
	close(s.over)
	_ = s.stopProcess() // without its output there is no conversation left
}

// lost ends the running turn because the adapter is gone.
func (s *Session) lost() {
	if t := s.turn; t != nil {
		text := s.kind.title + " ended before it finished this answer."
		if t.stopped || s.closing {
			t.stopped, text = true, stoppedText
		}
		s.end(t, Event{Kind: Failed, Text: text, Stopped: t.stopped})
	}
}

// Alive reports whether the session still takes messages.
func (s *Session) Alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.gone && !s.closing
}

// Quota is what the engine tells about the limits of the account.
func (s *Session) Quota(ctx context.Context) (json.RawMessage, error) {
	s.mu.Lock()
	can := s.can.quota
	s.mu.Unlock()
	if !can {
		return nil, errors.New("the engine does not tell its limits")
	}
	return s.client.Call(ctx, "quota/status", struct{}{})
}

// Close ends a running turn, the session and every process of it.
func (s *Session) Close() error {
	s.close.Do(func() {
		s.mu.Lock()
		s.closing = true
		ask := s.id != "" && s.can.closes && !s.gone
		if s.turn != nil {
			s.turn.stopped = true
		}
		s.mu.Unlock()
		life := s.order.Life
		if life == nil {
			life = context.Background()
		}
		if ask && life.Err() == nil {
			ctx, cancel := context.WithTimeout(life, closeLimit)
			_, _ = s.client.Call(ctx, "session/close", map[string]string{"sessionId": s.id})
			cancel()
		}
		s.closeErr = s.stopProcess()
		select {
		case <-s.over:
		case <-time.After(closeLimit): // something else still holds its output
			_ = s.proc.Output().Close()
		}
		s.mu.Lock()
		s.gone = true
		s.lost()
		s.mu.Unlock()
	})
	return s.closeErr
}

// stopProcess skips the wait for a voluntary exit when Marshal itself is ending.
func (s *Session) stopProcess() error {
	if s.order.Life != nil && s.order.Life.Err() != nil {
		if p, ok := s.proc.(interface{ StopNow() error }); ok {
			return p.StopNow()
		}
	}
	return s.proc.Stop()
}
