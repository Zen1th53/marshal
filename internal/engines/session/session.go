package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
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
	Engine  string   // "claude", "codex" or "antigravity"
	Program string   // starts the adapter, with Args
	Args    []string //
	Env     []string // the environment that the adapter may see
	Extra   []string // what the adapter needs besides
	Folder  string   // where the engine works; absolute

	Model, Effort string // empty for the engine's own
	Instructions  string // added to the engine's own instructions
	Servers       []Server
	// AskFirst puts every change of a file and every command that can change
	// something before the user. Without it Marshal says yes by itself, except to a
	// command as root.
	AskFirst bool

	// SignedIn is told what the engine says about the user's sign-in. It must
	// return at once and not call the session.
	SignedIn func(bool)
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
	Adapter bool
	// Page is what one click opens to repair it, and Label says so. Both can be
	// empty.
	Label, Page string
}

func (p *Problem) Error() string { return p.Text }

// kind is what differs between the engines.
type kind struct {
	title       string
	signInPage  string
	userDecides func(mode string, askFirst bool) bool // whether the engine still asks in this mode
	meta        func(model, effort string, env []string, folder string, askFirst bool) map[string]any
	promptMeta  func(instructions string) map[string]any // fallback when sessionCapabilities.systemPrompt is absent
	env         func(env []string, folder string, askFirst bool) (out []string, mode, problem string)
	careful     func(mode string) bool          // nil, or a mode in which the user is asked in any case
	member      func(meta json.RawMessage) bool // nil, or whether the reply to an opening shows a sign-in
	own         func(server string, one *tool) bool
	denies      bool   // it keeps from commands as root by a rule that Marshal gave it
	abort       string // the ID of a no that ends the engine's turn
	model       string // taken when the user chose none
	family      func(model string) string
	reserved    func(model string) bool
	call        func(meta json.RawMessage) (tool, helper string)
	ownWords    string
	asks        string
	late        bool // it reports a call before it knows what the call does
}

func nothing(string) string { return "" }

var kinds = map[string]kind{
	"claude": {
		title: claude.Title, signInPage: claude.SignInPage, userDecides: claude.UserDecides, meta: claude.Meta, env: claude.Env, model: claude.Model, family: claude.Family,
		reserved: claude.Reserved, call: claude.Call, ownWords: claude.OwnWords, late: true,
		own: claudeTool, denies: true,
	},
	"codex": {
		title: codex.Title, signInPage: codex.SignInPage, userDecides: codex.UserDecides, env: codex.Env, family: nothing,
		reserved: func(string) bool { return false }, call: func(json.RawMessage) (string, string) { return "", "" },
		ownWords: codex.OwnWords, asks: codex.Asks, abort: codex.Abort, careful: codex.Careful, own: codexTool,
	},
	"antigravity": {
		title: antigravity.Title, signInPage: antigravity.SignInPage, userDecides: antigravity.UserDecides,
		member: antigravity.SignedIn, own: antigravityTool,
		promptMeta: antigravity.SystemPrompt, env: antigravity.Env, family: nothing,
		reserved: func(string) bool { return false }, call: func(json.RawMessage) (string, string) { return "", "" },
	},
}

// Session is one conversation in one adapter process.
type Session struct {
	kind   kind
	order  Order
	proc   Process
	client *wire.Client
	over   chan struct{} // closed when the adapter says nothing more
	notes  []string      // set before Open returns

	mu       sync.Mutex
	id       string
	can      abilities
	options  []Option
	mode     string
	signedIn *bool // nil until the engine says something
	turn     *turn
	context  Room
	asks     map[string]*ask
	asked    int
	free     bool // Marshal says yes by itself
	ready    bool // the mode is chosen, so any other one is a change
	closing  bool
	gone     bool

	close    sync.Once
	closeErr error
}

type abilities struct{ pictures, texts, closes, quota bool }

// Open starts the adapter and opens a session in it. The error is a *Problem or
// the end of ctx.
func Open(ctx context.Context, o Order, start Starter) (*Session, error) {
	k, ok := kinds[o.Engine]
	if !ok {
		return nil, &Problem{Text: "Marshal does not know this engine."}
	}
	env, mode, problem := k.env(surroundings(o.Env), o.Folder, o.AskFirst)
	if problem != "" {
		return nil, &Problem{Text: problem}
	}
	proc, err := start(o.Program, o.Args, o.Folder, append(env, o.Extra...))
	if err != nil {
		return nil, &Problem{Text: k.title + " could not be started.", Adapter: true}
	}
	s := &Session{kind: k, order: o, proc: proc, over: make(chan struct{}), asks: map[string]*ask{},
		free: !o.AskFirst && (k.careful == nil || !k.careful(mode))}
	s.client = wire.New(proc.Input(), func() { _ = proc.Stop() })
	go s.listen()
	limited, cancel := context.WithTimeout(ctx, openLimit)
	defer cancel()
	if err := s.open(limited, mode); err != nil {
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
		text, signedOut := s.refusal(refused)
		if signedOut {
			s.mu.Lock()
			s.signed(false)
			s.mu.Unlock()
			return s.signInProblem()
		}
		return &Problem{Text: text}
	case errors.Is(err, context.DeadlineExceeded):
		return &Problem{Text: s.kind.title + " did not answer in time.", Adapter: true}
	}
	return &Problem{Text: s.kind.title + " ended before it opened a conversation.", Adapter: true}
}

// open agrees on the protocol, opens the session and makes the choices in it.
func (s *Session) open(ctx context.Context, mode string) error {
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
				Prompt json.RawMessage `json:"systemPrompt"`
				Close  json.RawMessage `json:"close"`
			} `json:"sessionCapabilities"`
			Prompt struct {
				Image    bool `json:"image"`
				Embedded bool `json:"embeddedContext"`
			} `json:"promptCapabilities"`
			Quota json.RawMessage `json:"quota"`
		} `json:"agentCapabilities"`
	}
	if json.Unmarshal(raw, &hello) != nil || hello.Version != protocol {
		return &Problem{Text: s.kind.title + " and Marshal do not speak the same version of their protocol.", Adapter: true}
	}
	offers := func(field json.RawMessage) bool { return len(field) > 0 && string(field) != "null" }

	wanted := s.order.Model
	if wanted == "" {
		wanted = s.kind.model
	}
	servers, notes := reachable(s.order.Servers)
	s.notes = notes
	params := map[string]any{"cwd": s.order.Folder, "mcpServers": servers}
	if s.kind.meta != nil {
		params["_meta"] = s.kind.meta(wanted, s.order.Effort, surroundings(s.order.Env), s.order.Folder, s.order.AskFirst)
	}
	if s.order.Instructions != "" {
		switch {
		case offers(hello.Agent.Sessions.Prompt):
			params["systemPrompt"] = map[string]any{"mode": "append", "content": []map[string]string{{"type": "text", "text": s.order.Instructions}}}
		case s.kind.promptMeta != nil:
			meta, _ := params["_meta"].(map[string]any)
			if meta == nil {
				meta = map[string]any{}
			}
			for key, val := range s.kind.promptMeta(s.order.Instructions) {
				meta[key] = val
			}
			params["_meta"] = meta
		default:
			return &Problem{Text: "This version of the " + s.kind.title + " adapter does not take Marshal's instructions.", Adapter: true}
		}
	}
	raw, err = s.client.Call(ctx, "session/new", params)
	if err != nil {
		return err
	}
	var opened struct {
		ID    string `json:"sessionId"`
		Modes struct {
			Current string `json:"currentModeId"`
		} `json:"modes"`
		Meta json.RawMessage `json:"_meta"`
	}
	if json.Unmarshal(raw, &opened) != nil || opened.ID == "" {
		return &Problem{Text: s.kind.title + " did not open a conversation.", Adapter: true}
	}
	s.mu.Lock()
	s.id, s.mode = opened.ID, opened.Modes.Current
	s.can = abilities{pictures: hello.Agent.Prompt.Image, texts: hello.Agent.Prompt.Embedded, closes: offers(hello.Agent.Sessions.Close), quota: offers(hello.Agent.Quota)}
	s.adopt(raw)
	if s.kind.member != nil && s.kind.member(opened.Meta) {
		s.signed(true)
	}
	signedOut := s.signedIn != nil && !*s.signedIn
	s.mu.Unlock()
	if signedOut { // Claude Code opens a session all the same, and refuses the first message
		return s.signInProblem()
	}
	if err := s.pickModel(ctx, wanted); err != nil {
		return err
	}
	if s.order.Effort != "" && s.Current(Effort) != s.order.Effort {
		if err := s.Choose(ctx, Effort, s.order.Effort); err != nil {
			return err
		}
	}
	unsafe := &Problem{Text: s.kind.title + " does not leave the decisions to Marshal and you, so Marshal did not start it.", Adapter: true}
	// Last, because a model can bring a mode of its own. It is chosen also when it
	// is there already: the engine then keeps to it in every turn.
	var refused *Problem
	if err := s.Choose(ctx, Mode, mode); err != nil && !errors.As(err, &refused) {
		return err
	} else if err != nil {
		return unsafe
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready = s.kind.userDecides(s.mode, s.order.AskFirst); !s.ready {
		return unsafe
	}
	return nil
}

// pickModel sees to it that no message reaches another kind of model than the user chose,
// and that a model which only the user may choose is not taken by itself.
func (s *Session) pickModel(ctx context.Context, wanted string) error {
	chosen, family := s.order.Model != "", s.kind.family(wanted)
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
	_ = s.proc.Stop() // without its output there is no conversation left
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
		if ask {
			ctx, cancel := context.WithTimeout(context.Background(), closeLimit)
			_, _ = s.client.Call(ctx, "session/close", map[string]string{"sessionId": s.id})
			cancel()
		}
		s.closeErr = s.proc.Stop()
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
