package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/askform"
)

const (
	protocolVersion = 1

	// stopGrace is how long an agent may use to end by itself after its input
	// closed. A kill can leave a command of the agent running, so it has to be
	// the exception. stopWait bounds the wait for a killed one to be reaped.
	stopGrace = 5 * time.Second
	stopWait  = 5 * time.Second

	maxAsks      = 64       // permission requests waiting at one time
	maxTools     = 256      // tool calls remembered at one time
	maxToolBytes = 64 << 20 // bytes of their input; past either, all are forgotten
	maxFailure   = 2000     // characters of what a failed command printed
	maxText      = 1 << 20  // bytes collected before a text block is cut
)

var (
	// ErrSignIn means that the agent wants the owner to sign in first. The
	// session never signs in by itself.
	ErrSignIn = errors.New("the provider needs a sign-in")
	// errChoice refuses an answer the agent gave no option for.
	errChoice = errors.New("the provider offers no permission for this one time only")
)

// Options is what an adapter knows about its provider.
type Options struct {
	// Name is the provider's name for messages and permission requests.
	Name string
	// Provider is Marshal's own ID of the provider. The limits and the plan of
	// the account are read under it.
	Provider string
	// Command are the arguments that start the protocol. They come before
	// the arguments of the chattransport.Session.
	Command []string
	// Version is Marshal's version, which the agent is told.
	Version string
	// MCPServers are the servers the agent connects to in every session.
	MCPServers []MCPServer
	// Folders are more folders the agent may work in. An agent that does not
	// take them is refused, because leaving one out would go unnoticed.
	Folders []string
	// KnownResume says that this provider can continue a saved session. It
	// only answers Capabilities before the agent runs; then what the agent
	// advertises replaces it.
	KnownResume bool
	// ResumeOnly continues a saved session with session/resume or not at all.
	// It is for an agent whose session/load accepts an ID it does not know.
	ResumeOnly bool
	// Meta is the _meta of a new session, such as instructions in a form that
	// only this provider knows. A continued session gets it only with Repeat.
	Meta map[string]any
	// SystemPrompt is added to the agent's own instructions in a new session,
	// in the field that the protocol has for it. An agent that does not take it
	// is refused. A continued session gets it only with Repeat.
	SystemPrompt string
	// Repeat sends Meta and SystemPrompt also when a session is continued or
	// copied. It is for an agent that does not keep them with the session.
	Repeat bool
	// Choices are set in every new process before its session is handed over.
	// The launch fails unless the agent confirms each of them. A later
	// Configure of the same option replaces the choice here; after another
	// model, the level is the one the agent then has.
	Choices []chattransport.Choice
	// Copies lets Marshal copy a session when the agent offers it.
	Copies bool
	// TakesMeta, when set, can refuse an agent that would not read Meta. It
	// gets the _meta of the agent's capabilities, before a new session opens.
	TakesMeta func(meta json.RawMessage) error
	// Compaction is the _meta key under which the agent says that it shortens
	// the conversation. "" means that this provider has no such mark.
	Compaction string
	// Closes asks an agent that offers it to close its session before the process
	// is ended.
	Closes bool
	// Notices offers the agent to send what its program has to say, and the
	// compaction of the conversation, as updates of their own. Without it an
	// agent writes them into its answer.
	Notices bool
	// ModelNotice is the title of the notice that another model answers.
	ModelNotice string
	// Retrying is the _meta key under which the agent says that it tries a
	// request again. "" means that this provider has no such mark.
	Retrying string
	// Check, when set, can refuse the binary before its first start. The
	// starts after it rely on Accept.
	Check func(ctx context.Context, runner chattransport.Runner, binary string) error
	// Accept, when set, can refuse the version the agent names. "" means that
	// it names none.
	Accept func(version string) error
	// Plan, when set, reads the name of the account's plan from the _meta of
	// the reply that opens a session. "" means unknown.
	Plan func(meta json.RawMessage) string
	// Refused is for an agent that ends its turn when a request is refused. It
	// is Marshal's own line: the text of a turn that ended without a word, and
	// the reason of one that the agent reports as cancelled. "" adds nothing.
	Refused string
	// RefusedNote is for an agent whose cancelled turn stays an interrupted one:
	// a line of its own that says why the turn ended with the refusal.
	RefusedNote string
	// SignIn is the command with which the owner signs in. It is only named
	// in the error.
	SignIn string
	// Questions lets the agent ask the owner questions, which it sends as a
	// form.
	Questions bool
	// OwnAnswer is the end of the name of a form field that takes the owner's
	// own words instead of a choice of the field before it. "" means that this
	// provider has no such fields.
	OwnAnswer string
	// Steer, when set, is the provider's way to add to a running turn.
	Steer *Steering
	// Helpers, when set, reads what the provider says about its sub-agents.
	Helpers *Helpers
	// ToolName, when set, reads the real name of a tool from the _meta of a tool
	// call. "" means that it is not there.
	ToolName func(meta json.RawMessage) string
	// Limits, when set, reads the limits of the account from an agent that
	// offers them.
	Limits *Limits
	// ReadsAccount takes the account, its plan and the sign-in from the agent's
	// own notifications.
	ReadsAccount bool
}

// Steering is a provider's own request that adds a message to a running turn.
// It has the parameters of session/prompt.
type Steering struct {
	Method string
	// Meta is the _meta of every such request.
	Meta map[string]any
	// Offered reads the _meta of the greeting.
	Offered func(meta json.RawMessage) bool
	// Taken reads the reply. An error that matches chattransport.ErrRefused
	// promises that nothing was added. After any other one the delivery is
	// uncertain.
	Taken func(reply json.RawMessage) error
}

// ErrStartedTurn means that no turn ran any more and the agent began one of its
// own with the message. The agent has the message, so it is not a refusal.
var ErrStartedTurn = errors.New("the agent began a new turn with the message")

// SessionSteering is the request with which several agents add to a running
// turn. When none runs, it asks the agent to give the message back instead of
// starting a turn that Marshal does not know. name is the provider's.
func SessionSteering(name string) *Steering {
	return &Steering{
		Method: "_session/steering",
		Meta:   map[string]any{"steering": map[string]any{"idleBehavior": "promptRequired"}},
		Offered: func(meta json.RawMessage) bool {
			var in struct {
				Steering struct {
					Supported bool `json:"supported"`
				} `json:"steering"`
			}
			return json.Unmarshal(meta, &in) == nil && in.Steering.Supported
		},
		Taken: func(reply json.RawMessage) error {
			var in struct {
				Outcome string `json:"outcome"`
			}
			switch _ = json.Unmarshal(reply, &in); in.Outcome {
			case "injected":
				return nil
			case "promptRequired":
				return chattransport.Refuse(fmt.Errorf("%w: %s has no running turn", chattransport.ErrNotRunning, name))
			case "startedNewTurn":
				return ErrStartedTurn
			}
			return fmt.Errorf("%s did not say whether it took the message", name)
		},
	}
}

// MCPServer is a tool server that the agent starts on its own pipes.
type MCPServer struct {
	Name    string
	Command string
	Args    []string
	Env     []EnvVar
}

// EnvVar is one variable of an MCPServer.
type EnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// MarshalJSON writes empty lists as lists, which the protocol requires.
func (m MCPServer) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Name    string   `json:"name"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
		Env     []EnvVar `json:"env"`
	}{m.Name, m.Command, append([]string{}, m.Args...), append([]EnvVar{}, m.Env...)})
}

// Session is the SessionDriver of any agent that speaks the protocol. Each
// generation is one agent process with one session in it.
//
// Assistant text arrives in pieces without an end mark. Each piece is an
// EventTextDelta, and the whole is an EventText as soon as the agent goes on to
// something else: another message, a thought, a tool call or the end of the
// turn. Thinking text is handled in the same way with its own events.
//
// It is a chattransport.Configurer. The options are found by their category.
type Session struct {
	options Options
	runner  chattransport.Runner
	out     chan chattransport.Observation
	life    context.Context // ends with Close
	end     context.CancelFunc

	closeOnce sync.Once
	closeErr  error

	emitMu sync.Mutex // orders the stream and guards closing it
	shut   bool

	mu        sync.Mutex
	session   chattransport.Session
	checked   string                 // the binary that passed Options.Check
	choices   []chattransport.Choice // the present Options.Choices
	caps      chattransport.Capabilities
	started   bool
	launching bool
	closed    bool
	next      uint64      // number of the next generation
	cur       *generation // the last one that got a session
	last      *generation // the last process, with or without a session
}

// generation is one agent process.
type generation struct {
	s      *Session
	proc   chattransport.Process
	client *client
	reaped chan struct{}
	ended  error // why it ended; read it after reaped is closed

	// Set once, on the reading goroutine, before ready.
	number uint64
	id     string // the agent's session ID

	// Session.mu guards these.
	known     known
	ready     bool // it has a session
	abandoned bool // it must not get one any more
	closes    bool // it can be asked to close its session
	leaving   bool // it was asked to
	replays   bool // the agent repeats the conversation before the session is open
	over      bool // it takes no more work
	running   chattransport.TurnID
	limits    accountLimits
	sent      bool                 // the running turn is on its way to the agent
	stopping  chattransport.TurnID // the turn the owner interrupted
	refused   chattransport.TurnID // the turn that got a no and has said nothing since
	asks      map[string]pendingAsk
	askSeq    int

	// Only the reading goroutine uses these.
	own     voice // the conversation itself
	helpers []*helper
	texts   int
	edits   []edit
	diffs   []toolContent // original changes for a later permission request
	ending  string        // exit status for the command record // that the running turn has made

	early      []json.RawMessage // notices from before ready
	retry      string            // the last retry of the running turn
	compacting []string          // compactions without an end
	compacted  []string          // the newest that have one
	cost       *float64          // of the whole session, said during the running turn
	ignored    []string          // options that Marshal does not know
	choosing   int               // model choices of the owner that have no reply yet
}

// voice is one speaker of a session: the conversation or one of its helpers.
// They can speak at the same time, so each has its own open text.
type voice struct {
	helper    *helper // nil for the conversation itself
	text      textBlock
	tools     map[string]*toolCall
	toolBytes int
	held      []heldCall // calls that say nothing yet, see tellHeld
}

type textBlock struct {
	open    bool
	thought bool
	agent   string // the agent's message ID, which it may leave out
	id      string
	turn    chattransport.TurnID
	text    strings.Builder
}

// pendingAsk is a request the agent waits for: for a permission, or for
// answers when it has a form.
type pendingAsk struct {
	id     json.RawMessage
	turn   chattransport.TurnID
	helper bool   // a helper asks, whose end is not the end of the turn
	allow  string // the option for this one time; "" when there is none
	reject string
	form   *askform.Form
}

// cancelled is the answer when the request is no longer wanted.
func (p pendingAsk) cancelled() any {
	if p.form != nil {
		return formReply{Action: "cancel"}
	}
	return outcomeCancelled
}

// no is the answer of an owner who refuses.
func (p pendingAsk) no() any {
	switch {
	case p.form != nil:
		return formReply{Action: "decline"}
	case p.reject != "":
		return selected(p.reject)
	}
	return outcomeCancelled
}

// New returns an unstarted session driver.
func New(o Options, d chattransport.DriverOptions) *Session {
	if d.Runner == nil {
		d.Runner = chattransport.ExecRunner{}
	}
	if d.Generation == 0 {
		d.Generation = 1
	}
	s := &Session{
		options: o, runner: d.Runner, next: d.Generation,
		out:     make(chan chattransport.Observation, 512),
		caps:    o.capabilities(o.KnownResume, o.Steer != nil),
		choices: slices.Clone(o.Choices),
	}
	s.life, s.end = context.WithCancel(context.Background())
	return s
}

// capabilities are the actions of the protocol: interrupting and permission
// requests belong to every agent, and questions to one that may ask them.
// Continuing a session and adding to a turn have to be advertised.
func (o Options) capabilities(resume, steer bool) chattransport.Capabilities {
	return chattransport.Capabilities{Interrupt: true, Permissions: true, Questions: o.Questions, Resume: resume, Steer: steer, NoWithoutWords: true}
}

func (s *Session) Capabilities() chattransport.Capabilities {
	s.mu.Lock()
	defer s.mu.Unlock()
	caps := s.caps
	if s.cur != nil {
		// Compacting is a command, if the agent has it.
		caps.Compact = slices.ContainsFunc(s.cur.known.facts.Commands, func(c chattransport.ProviderCommand) bool { return c.Name == "compact" })
	}
	return caps
}

func (s *Session) Events() <-chan chattransport.Observation { return s.out }

func (s *Session) Start(ctx context.Context, session chattransport.Session) error {
	s.mu.Lock()
	switch {
	case s.closed:
		s.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrDriverClosed)
	case s.started || s.launching:
		s.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrAlreadyStarted)
	}
	s.launching = true
	s.mu.Unlock()
	return s.launch(ctx, session)
}

func (s *Session) Resume(ctx context.Context, ref chattransport.SessionRef) error {
	if strings.TrimSpace(ref.ID) == "" {
		return chattransport.Refuse(errors.New("no session to resume"))
	}
	s.mu.Lock()
	switch {
	case s.closed:
		s.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrDriverClosed)
	case !s.started || s.launching:
		s.mu.Unlock()
		return chattransport.Refuse(chattransport.ErrNotRunning)
	case !s.caps.Resume:
		s.mu.Unlock()
		return s.unsupported("resuming a session")
	}
	s.launching = true
	s.cur.finishLocked()
	session := s.session
	s.mu.Unlock()
	session.SessionID = ref.ID
	return s.launch(ctx, session)
}

func (s *Session) unsupported(action string) error {
	return chattransport.Unsupported(s.options.Name, action)
}

// launch starts one process and opens its session. The caller has set
// launching, which keeps every other launch and every turn out.
func (s *Session) launch(ctx context.Context, session chattransport.Session) error {
	return s.launched(s.tryLaunch(ctx, session))
}

// launched is the end of a launch.
func (s *Session) launched(err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		// After a success launching was cleared with the first event, and by
		// now it can belong to the next launch.
		s.launching = false
		if s.closed {
			err = chattransport.ErrDriverClosed
		}
		// No turn can have reached a process that has no session.
		return chattransport.Refuse(err)
	}
	return nil
}

func (s *Session) tryLaunch(ctx context.Context, session chattransport.Session) error {
	if strings.TrimSpace(session.Binary) == "" {
		return fmt.Errorf("%w: no %s binary", chattransport.ErrUnqualified, s.options.Name)
	}
	if !filepath.IsAbs(session.Dir) {
		return errors.New("the session needs an absolute folder")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.life, cancel)()

	// Two processes must never continue one session, so the one before has to
	// be gone. What it still says is passed on under its own number.
	s.mu.Lock()
	before := s.last
	s.mu.Unlock()
	if before != nil {
		if err := before.stop(ctx, stopGrace); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	checked := s.checked == session.Binary
	s.mu.Unlock()
	if check := s.options.Check; check != nil && !checked {
		if err := check(ctx, s.runner, session.Binary); err != nil {
			return fmt.Errorf("%w: %s: %w", chattransport.ErrUnqualified, s.options.Name, err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		s.mu.Lock()
		s.checked = session.Binary
		s.mu.Unlock()
	}

	// The process outlives this call, so it does not get the caller's ctx.
	life, release := context.WithCancel(context.WithoutCancel(ctx))
	args := append(append([]string{}, s.options.Command...), session.Args...)
	proc, err := s.runner.Start(life, session.Binary, session.Dir, args, session.Env)
	if err != nil {
		release()
		return fmt.Errorf("start %s: %w", s.options.Name, err)
	}
	g := &generation{
		s: s, proc: proc, reaped: make(chan struct{}),
		asks: map[string]pendingAsk{}, own: voice{tools: map[string]*toolCall{}},
	}
	g.client = newClient(proc.Stdin(), func() { _ = g.stop(context.Background(), stopGrace) })
	s.mu.Lock()
	s.last = g
	s.mu.Unlock()
	go g.run(release)

	err = g.open(ctx, session)
	if err == nil {
		return nil
	}
	s.mu.Lock()
	ready := g.ready
	g.abandoned = true
	s.mu.Unlock()
	if ready {
		return nil // the session was opened at the same moment
	}
	if stopErr := g.stop(context.Background(), 0); stopErr != nil {
		return errors.Join(err, stopErr)
	}
	if errors.Is(err, errLost) && g.ended != nil {
		return fmt.Errorf("%s ended before it opened a session: %w", s.options.Name, g.ended)
	}
	return err
}

type sessionReply struct {
	SessionID string `json:"sessionId"`
}

// open agrees on the protocol and creates or continues the session.
func (g *generation) open(ctx context.Context, session chattransport.Session) error {
	name := g.s.options.Name
	client := map[string]any{
		"fs":       map[string]bool{"readTextFile": false, "writeTextFile": false},
		"terminal": false,
	}
	if g.s.options.Questions {
		client["elicitation"] = map[string]any{"form": struct{}{}}
	}
	if g.s.options.Notices {
		client["session"] = map[string]any{"notices": struct{}{}, "compaction": struct{}{}}
	}
	if h := g.s.options.Helpers; h != nil && h.Capability != "" {
		client["_meta"] = map[string]bool{h.Capability: true}
	}
	raw, err := g.client.call(ctx, "initialize", map[string]any{
		"protocolVersion":    protocolVersion,
		"clientCapabilities": client,
		"clientInfo":         map[string]string{"name": "marshal", "title": "Marshal", "version": g.s.options.Version},
	})
	if err != nil {
		return g.failed("initialize", err)
	}
	var hello struct {
		Version int `json:"protocolVersion"`
		Agent   struct {
			Load     bool `json:"loadSession"`
			Sessions struct {
				Resume  json.RawMessage `json:"resume"`
				Fork    json.RawMessage `json:"fork"`
				Folders json.RawMessage `json:"additionalDirectories"`
				Prompt  json.RawMessage `json:"systemPrompt"`
				Close   json.RawMessage `json:"close"`
			} `json:"sessionCapabilities"`
			Quota json.RawMessage `json:"quota"`
		} `json:"agentCapabilities"`
	}
	if err := json.Unmarshal(raw, &hello); err != nil {
		return fmt.Errorf("%w: %s sent an unreadable greeting", chattransport.ErrUnqualified, name)
	}
	if hello.Version != protocolVersion {
		return fmt.Errorf("%w: %s speaks version %d of the protocol, Marshal version %d", chattransport.ErrUnqualified, name, hello.Version, protocolVersion)
	}

	var more struct {
		Info struct {
			Version string `json:"version"`
		} `json:"agentInfo"`
		Agent struct {
			Prompt struct {
				Image    bool `json:"image"`
				Embedded bool `json:"embeddedContext"`
			} `json:"promptCapabilities"`
			Meta json.RawMessage `json:"_meta"`
		} `json:"agentCapabilities"`
		Meta json.RawMessage `json:"_meta"`
	}
	_ = json.Unmarshal(raw, &more) // what cannot be read is not offered
	version := chattransport.OneLine(more.Info.Version, 80)
	if accept := g.s.options.Accept; accept != nil {
		if err := accept(version); err != nil {
			return fmt.Errorf("%w: %s: %w", chattransport.ErrUnqualified, name, err)
		}
	}
	g.note(false, func(k *known) { k.facts.CLIVersion = version })

	resume := !absent(hello.Agent.Sessions.Resume)
	load := hello.Agent.Load && !g.s.options.ResumeOnly
	steer := g.s.options.Steer
	caps := g.s.options.capabilities(resume || load, steer != nil && steer.Offered(more.Meta))
	caps.Fork = g.s.options.Copies && !absent(hello.Agent.Sessions.Fork)
	caps.Limits = g.s.options.Limits != nil && !absent(hello.Agent.Quota)
	caps.Pictures, caps.EmbeddedFiles = more.Agent.Prompt.Image, more.Agent.Prompt.Embedded
	method := "session/new"
	params := map[string]any{"cwd": session.Dir, "mcpServers": append([]MCPServer{}, g.s.options.MCPServers...)}
	if folders := g.s.options.Folders; len(folders) > 0 {
		if absent(hello.Agent.Sessions.Folders) {
			return fmt.Errorf("%w: this version of %s takes no more folders; open the conversation without them", chattransport.ErrUnsupported, name)
		}
		params["additionalDirectories"] = folders
	}
	if session.SessionID == "" || g.s.options.Repeat {
		if takes := g.s.options.TakesMeta; takes != nil && len(g.s.options.Meta) > 0 {
			if err := takes(more.Agent.Meta); err != nil {
				return fmt.Errorf("%w: %s: %w", chattransport.ErrUnqualified, name, err)
			}
		}
		if g.s.options.SystemPrompt != "" && absent(hello.Agent.Sessions.Prompt) {
			return fmt.Errorf("%w: this version of %s does not take Marshal's instructions", chattransport.ErrUnqualified, name)
		}
		g.s.options.instruct(params)
	}
	if session.SessionID != "" {
		params["sessionId"] = session.SessionID
		switch {
		case resume:
			method = "session/resume"
		case load:
			// It repeats the whole conversation before its reply. The host
			// has it already, so nothing is passed on before ready.
			method = "session/load"
		default:
			// A new session instead would silently lose the conversation.
			return fmt.Errorf("%s: resuming a session is %w", name, chattransport.ErrUnsupported)
		}
	}
	g.s.mu.Lock()
	g.replays, g.closes = method == "session/load", g.s.options.Closes && !absent(hello.Agent.Sessions.Close)
	g.s.mu.Unlock()
	choices := g.s.launchChoices()
	handOver := func() error { return g.handOver(session, caps) }
	err = g.client.exchange(ctx, method, params, nil, func(raw json.RawMessage, err error) error {
		if err == nil {
			err = g.opened(session.SessionID, raw)
		}
		if err == nil && len(choices) == 0 {
			err = handOver()
		}
		return err
	})
	if err != nil {
		return g.failed(method, err)
	}
	for i := range choices {
		then := func() error { return nil }
		if i == len(choices)-1 {
			then = handOver
		}
		if err := g.setAtLaunch(ctx, choices[:i+1], then); err != nil {
			return err
		}
	}
	return nil
}

// instruct adds Meta and SystemPrompt to a request that opens a session.
func (o Options) instruct(params map[string]any) {
	if len(o.Meta) > 0 {
		params["_meta"] = o.Meta
	}
	if o.SystemPrompt != "" {
		params["systemPrompt"] = map[string]any{"mode": "append", "content": []map[string]string{{"type": "text", "text": o.SystemPrompt}}}
	}
}

func (g *generation) failed(method string, err error) error {
	var refused *rpcError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &refused) && refused.Code == codeSignIn:
		return fmt.Errorf("%s: %w%s: %w", g.s.options.Name, ErrSignIn, g.s.options.signInHint(), err)
	}
	return fmt.Errorf("%s: %s: %w", g.s.options.Name, method, err)
}

func (o Options) signInHint() string {
	if o.SignIn == "" {
		return ""
	}
	return " (run: " + o.SignIn + ")"
}

// opened reads the reply that creates or continues the session.
func (g *generation) opened(id string, raw json.RawMessage) error {
	var reply sessionReply
	if json.Unmarshal(raw, &reply) != nil {
		return errors.New("the reply is unreadable")
	}
	if id == "" {
		id = reply.SessionID
	} else if reply.SessionID != "" && reply.SessionID != id {
		return fmt.Errorf("the agent opened session %s instead of %s", chattransport.OneLine(reply.SessionID, 80), id)
	}
	if id == "" {
		return errors.New("the reply names no session")
	}
	g.id = id
	g.learnSession(raw)
	return nil
}

// handOver makes this the current generation. It runs on the reading goroutine,
// so the first thing on the stream is the session.
func (g *generation) handOver(session chattransport.Session, caps chattransport.Capabilities) error {
	s := g.s
	s.mu.Lock()
	if s.closed || g.abandoned {
		s.mu.Unlock()
		return context.Canceled
	}
	g.number, g.ready = s.next, true
	s.next++
	s.cur, s.caps, s.session = g, caps, session
	s.started, s.launching = true, false
	facts := g.known.facts
	s.mu.Unlock()
	g.event("", chattransport.Event{Kind: chattransport.EventSession, SessionID: g.id, Model: facts.Model.Current})
	if !reflect.DeepEqual(facts, chattransport.Facts{}) {
		g.report()
	}
	for _, notice := range g.early {
		g.noticed(notice)
	}
	g.early = nil
	if caps.Limits {
		g.askLimits()
	}
	return nil
}

// run reads the process to its end and reaps it.
func (g *generation) run(release context.CancelFunc) {
	err := g.client.read(g.proc.Stdout(), g)
	g.s.mu.Lock()
	turn, ready, wanted := g.running, g.ready, g.over
	if !g.sent {
		turn = "" // its sender is told that it never left
	}
	g.finishLocked()
	g.s.mu.Unlock()
	// Without output there is no conversation left to wait for.
	_ = g.proc.Stdin().Close()
	grace := stopGrace
	if err != nil {
		grace = 0
	}
	kill := time.AfterFunc(grace, func() { _ = g.proc.Kill() })
	g.ended = errors.Join(err, g.proc.Wait())
	kill.Stop()
	release()
	close(g.reaped)
	if !ready {
		return
	}
	g.closeTexts()
	if !wanted {
		g.lastWords(turn)
	}
	text := g.s.options.Name + " exited"
	if turn != "" {
		text += " before completing message " + string(turn)
	}
	if g.ended != nil {
		text += ": " + chattransport.OneLine(g.ended.Error(), 160)
	}
	g.event(turn, chattransport.Event{Kind: chattransport.EventExit, Text: text, IsError: turn != "" || g.ended != nil})
}

// stop ends the process and waits until it is reaped.
func (g *generation) stop(ctx context.Context, grace time.Duration) error {
	if grace > 0 {
		g.closeSession(ctx)
	}
	_ = g.proc.Stdin().Close()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-g.reaped:
		return nil
	case <-ctx.Done():
	case <-timer.C:
	}
	_ = g.proc.Kill()
	timer.Reset(stopWait)
	select {
	case <-g.reaped:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("the previous %s process has not ended: %w", g.s.options.Name, ctx.Err())
	case <-timer.C:
		return fmt.Errorf("the %s process has not ended", g.s.options.Name)
	}
}

// finishLocked ends the generation for new work. The turn it leaves open is
// named by its last event.
func (g *generation) finishLocked() {
	g.over = true
	clear(g.asks)
}

// usableLocked returns the generation that takes work.
func (s *Session) usableLocked() (*generation, error) {
	if s.closed {
		return nil, chattransport.Refuse(chattransport.ErrDriverClosed)
	}
	if s.launching || s.cur == nil || s.cur.over {
		return nil, chattransport.Refuse(chattransport.ErrNotRunning)
	}
	return s.cur, nil
}

func (s *Session) Send(ctx context.Context, t chattransport.Turn, how chattransport.Delivery) error {
	if t.ID == "" || strings.TrimSpace(t.Text) == "" {
		return chattransport.Refuse(errors.New("a message needs an ID and text"))
	}
	if err := ctx.Err(); err != nil {
		return chattransport.Refuse(err)
	}
	if how.Steer != "" {
		return s.steer(ctx, t, how)
	}
	turn := chattransport.TurnID(t.ID)
	s.mu.Lock()
	g, err := s.usableLocked()
	if err == nil && g.running != "" {
		err = chattransport.Refuse(fmt.Errorf("%w: message %s", chattransport.ErrTurnBusy, g.running))
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	prompt, err := s.promptLocked(t.Text, how.Attachments)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	g.running, g.sent = turn, false
	s.mu.Unlock()

	err = g.client.start(ctx, "session/prompt", map[string]any{
		"sessionId": g.id,
		"prompt":    prompt,
	}, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		g.sent = !g.over
		return g.sent
	}, func(raw json.RawMessage, err error) { g.turnEnded(turn, raw, err) })
	switch {
	case err == nil:
		return nil
	case !errors.Is(err, errNotSent):
		return fmt.Errorf("delivery of message %s is uncertain: %w", t.ID, err)
	}
	s.mu.Lock()
	if g.running == turn {
		g.running = ""
	}
	s.mu.Unlock()
	return chattransport.Refuse(err)
}

// steer adds a message to the running turn. The agent answers whether it took
// it; when the turn has ended by then, the message is refused and not kept.
func (s *Session) steer(ctx context.Context, t chattransport.Turn, how chattransport.Delivery) error {
	over := chattransport.Refuse(fmt.Errorf("%w: turn %s", chattransport.ErrNotRunning, how.Steer))
	s.mu.Lock()
	if s.options.Steer == nil || !s.caps.Steer {
		s.mu.Unlock()
		return s.unsupported("steering a running turn")
	}
	g, err := s.usableLocked()
	if err == nil && (g.running != how.Steer || !g.sent || g.stopping == how.Steer) {
		err = over
	}
	if err == nil {
		// A command would arrive as plain text.
		if name := commandIn(t.Text, g.known.facts.Commands); name != "" {
			err = chattransport.Refuse(fmt.Errorf("/%s cannot be added to a running turn", name))
		}
	}
	var prompt []map[string]any
	if err == nil {
		prompt, err = s.promptLocked(t.Text, how.Attachments)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	stale := false
	params := map[string]any{"sessionId": g.id, "prompt": prompt}
	if len(s.options.Steer.Meta) > 0 {
		params["_meta"] = s.options.Steer.Meta
	}
	err = g.client.exchange(ctx, s.options.Steer.Method, params, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		stale = g.over || g.running != how.Steer || g.stopping == how.Steer
		return !stale
	}, func(raw json.RawMessage, err error) error {
		if err != nil {
			return err
		}
		return s.options.Steer.Taken(raw)
	})
	var refused *rpcError
	switch {
	case err == nil, errors.Is(err, chattransport.ErrRefused):
		return err
	case stale:
		return over
	case errors.Is(err, errNotSent),
		errors.As(err, &refused) && (refused.Code == codeInvalidParams || refused.Code == codeMethodNotFound):
		return chattransport.Refuse(err)
	}
	return fmt.Errorf("delivery of message %s is uncertain: %w", t.ID, err)
}

// commandIn returns the command that a message runs, if it is one of these.
func commandIn(text string, commands []chattransport.ProviderCommand) string {
	name, ok := strings.CutPrefix(strings.TrimSpace(text), "/")
	if !ok {
		return ""
	}
	if end := strings.IndexFunc(name, unicode.IsSpace); end >= 0 {
		name = name[:end]
	}
	if slices.ContainsFunc(commands, func(c chattransport.ProviderCommand) bool { return c.Name == name }) {
		return name
	}
	return ""
}

// promptLocked is the content of a message. The text comes first, because the
// agent looks for a command at its beginning.
func (s *Session) promptLocked(text string, attachments []chattransport.Attachment) ([]map[string]any, error) {
	blocks := []map[string]any{{"type": "text", "text": text}}
	for i, a := range attachments {
		switch {
		case a.Picture() && !s.caps.Pictures:
			return nil, s.unsupported("a picture in a message")
		case !a.Picture() && !s.caps.EmbeddedFiles:
			return nil, s.unsupported("a file in a message")
		case a.Picture() && len(a.Data) == 0:
			return nil, chattransport.Refuse(errors.New("the picture is empty"))
		case a.Picture():
			blocks = append(blocks, map[string]any{"type": "image", "mimeType": a.MediaType, "data": a.Data}) // written as base64
		case !utf8.Valid(a.Data):
			return nil, s.unsupported("a file that is not text")
		default:
			name := a.Name
			if name == "" {
				name = fmt.Sprintf("attachment-%d", i+1)
			}
			if !filepath.IsAbs(name) {
				name = filepath.Join(s.session.Dir, name)
			}
			file := map[string]string{"uri": (&url.URL{Scheme: "file", Path: filepath.ToSlash(name)}).String(), "text": string(a.Data)}
			if a.MediaType != "" {
				file["mimeType"] = a.MediaType
			}
			blocks = append(blocks, map[string]any{"type": "resource", "resource": file})
		}
	}
	return blocks, nil
}

// turnEnded handles the reply to a prompt, which is the end of its turn.
func (g *generation) turnEnded(turn chattransport.TurnID, raw json.RawMessage, err error) {
	g.s.mu.Lock()
	leaving := g.leaving
	g.s.mu.Unlock()
	g.closeTexts()
	g.edits = nil
	for _, id := range slices.Clone(g.compacting) {
		g.compactionOver(turn, id, "interrupted", "")
	}
	g.retry = ""
	g.own.forgetTools()
	g.helpersOver()
	var reply struct {
		Reason string `json:"stopReason"`
	}
	if leaving && (err != nil || json.Unmarshal(raw, &reply) != nil || reply.Reason == "cancelled") {
		return // Marshal ends the process inside the turn; its exit names it
	}
	if err == nil && json.Unmarshal(raw, &reply) != nil {
		err = errors.New("the agent ended the turn with an unreadable reply")
	}
	e := chattransport.Event{Kind: chattransport.EventResult, SessionID: g.id, IsError: true, CostUSD: g.cost}
	g.cost = nil
	signIn := chattransport.SignInUnknown // no error is no proof of an account
	var refused *rpcError
	switch {
	case errors.As(err, &refused) && refused.Code == codeSignIn:
		e.Text = ErrSignIn.Error() + g.s.options.signInHint() + ": " + refused.Error()
		signIn = chattransport.SignedOut
	case errors.As(err, &refused) && refused.Code == codeQuota && g.s.options.Limits != nil:
		// The host has to see that this is a limit, whatever words the agent has.
		e.Text = "usage limit reached: " + refused.Error()
		g.limitRefused(refused.Data)
	case err != nil:
		e.Text = err.Error()
	case reply.Reason == "end_turn":
		e.IsError = false
	case reply.Reason == "cancelled":
		e.Text = "interrupted"
	case reply.Reason == "max_tokens":
		e.Text = "the answer reached the model's length limit"
	case reply.Reason == "max_turn_requests":
		e.Text = "the turn reached the provider's limit of model requests"
	case reply.Reason == "refusal":
		e.Text = "the model refused to continue"
	default:
		e.Text = "the turn stopped without a known reason: " + chattransport.OneLine(reply.Reason, 80)
	}
	g.s.mu.Lock()
	refusal := g.refused == turn && g.stopping != turn
	silent := g.refused == turn && !e.IsError
	g.refused = ""
	e.Answered = g.known.facts.Model.Current
	g.s.mu.Unlock()
	line := g.s.options.Refused
	if line != "" && refusal && err == nil && reply.Reason == "cancelled" {
		e.Text = line // nobody interrupted it
	}
	if said := g.s.options.RefusedNote; said != "" && refusal && err == nil && reply.Reason == "cancelled" {
		note := chattransport.Event{Kind: chattransport.EventError, SessionID: g.id, Text: said}
		note.Note = chattransport.NoteWarning
		g.event(turn, note)
	}
	if line != "" && silent {
		g.event(turn, chattransport.Event{Kind: chattransport.EventText, MessageID: g.nextText(), Text: line})
	}
	if !e.IsError {
		g.limitOver()
	}
	g.note(false, func(k *known) {
		if signIn == chattransport.SignInUnknown {
			signIn = k.signIn // what the agent itself has said, if anything
		}
		k.facts.SignIn = signIn
	})
	// Nobody waits for these any more. A helper can work on after the turn.
	g.withdraw(func(p pendingAsk) bool { return p.turn == turn && !p.helper })
	g.s.mu.Lock()
	if g.running == turn {
		g.running, g.stopping = "", ""
	}
	g.s.mu.Unlock()
	o := chattransport.Observation{Turn: turn}
	if err == nil {
		o.Usage = used(raw)
	}
	g.observe(o, e)
}

func (s *Session) Interrupt(ctx context.Context, turn chattransport.TurnID) error {
	refusal := chattransport.Refuse(fmt.Errorf("%w: turn %s", chattransport.ErrNotRunning, turn))
	s.mu.Lock()
	g, err := s.usableLocked()
	if err == nil && (turn == "" || g.running != turn) {
		err = refusal
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	// The protocol cancels whatever runs, not a named turn. So the turn is
	// checked again when nothing else can be written in between.
	stale := false
	err = g.client.notify(ctx, "session/cancel", map[string]string{"sessionId": g.id}, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		stale = g.over || g.running != turn || !g.sent
		if !stale {
			g.stopping = turn
		}
		return !stale
	})
	switch {
	case stale:
		return refusal
	case errors.Is(err, errNotSent):
		return chattransport.Refuse(err)
	}
	// The protocol wants the requests of the turn answered as cancelled.
	s.mu.Lock()
	var waiting []pendingAsk
	for id, ask := range g.asks {
		if ask.turn == turn {
			waiting = append(waiting, ask)
			delete(g.asks, id)
		}
	}
	s.mu.Unlock()
	for _, ask := range waiting {
		g.client.answerLater(ask.id, ask.cancelled(), nil)
	}
	if err != nil {
		return fmt.Errorf("the interrupt of turn %s is uncertain: %w", turn, err)
	}
	return nil
}

// Fork copies a session. The copy stays with no turn: whoever wants to go on
// with it resumes it.
func (s *Session) Fork(ctx context.Context, ref chattransport.SessionRef) (chattransport.SessionRef, error) {
	if !s.Capabilities().Fork {
		return chattransport.SessionRef{}, s.unsupported("copying a session")
	}
	if strings.TrimSpace(ref.ID) == "" {
		return chattransport.SessionRef{}, chattransport.Refuse(errors.New("no session to copy"))
	}
	s.mu.Lock()
	g, err := s.usableLocked()
	if err == nil && ref.ID == g.id && g.running != "" {
		err = chattransport.Refuse(fmt.Errorf("%w: message %s", chattransport.ErrTurnBusy, g.running))
	}
	dir := s.session.Dir
	s.mu.Unlock()
	if err != nil {
		return chattransport.SessionRef{}, err
	}
	params := map[string]any{"sessionId": ref.ID, "cwd": dir, "mcpServers": append([]MCPServer{}, s.options.MCPServers...)}
	if len(s.options.Folders) > 0 {
		params["additionalDirectories"] = s.options.Folders
	}
	if s.options.Repeat {
		s.options.instruct(params)
	}
	raw, err := g.client.call(ctx, "session/fork", params)
	if err != nil {
		return chattransport.SessionRef{}, g.failed("session/fork", err)
	}
	var reply sessionReply
	if json.Unmarshal(raw, &reply) != nil || reply.SessionID == "" || reply.SessionID == ref.ID {
		return chattransport.SessionRef{}, fmt.Errorf("%s: the reply names no new session", s.options.Name)
	}
	return chattransport.SessionRef{ID: reply.SessionID}, nil
}

type outcome struct {
	Outcome struct {
		Kind   string `json:"outcome"`
		Option string `json:"optionId,omitempty"`
	} `json:"outcome"`
}

func selected(option string) (o outcome) {
	o.Outcome.Kind, o.Outcome.Option = "selected", option
	return o
}

var outcomeCancelled = func() (o outcome) { o.Outcome.Kind = "cancelled"; return o }()

// Decide answers for this one time only: an option that the agent would
// remember is never chosen. The protocol cannot carry Decision.Message. A
// question can only be turned down here; see Answer.
func (s *Session) Decide(ctx context.Context, ask chattransport.PermissionAsk, answer chattransport.Decision) error {
	return s.settle(ctx, ask, !answer.Allow, func(p pendingAsk) (any, error) {
		switch {
		case !answer.Allow:
			return p.no(), nil
		case p.form != nil:
			return nil, fmt.Errorf("%w: a question needs answers", chattransport.ErrBadAnswer)
		case p.allow == "":
			return nil, errChoice
		}
		return selected(p.allow), nil
	})
}

// Answer sends the owner's answers to the questions of a request.
func (s *Session) Answer(ctx context.Context, ask chattransport.PermissionAsk, answers []chattransport.Answer) error {
	if !s.options.Questions {
		return s.unsupported("answering a question")
	}
	return s.settle(ctx, ask, false, func(p pendingAsk) (any, error) {
		if p.form == nil {
			return nil, fmt.Errorf("%w: the request is not a question", chattransport.ErrBadAnswer)
		}
		content, err := p.form.Answer(answers)
		if err != nil {
			return nil, err
		}
		return formReply{Action: "accept", Content: content}, nil
	})
}

// settle answers a request once. With an error from reply it stays open.
func (s *Session) settle(ctx context.Context, ask chattransport.PermissionAsk, no bool, reply func(pendingAsk) (any, error)) error {
	if err := ctx.Err(); err != nil {
		return chattransport.Refuse(err)
	}
	s.mu.Lock()
	g, err := s.usableLocked()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	pending, ok := g.asks[ask.ID]
	if !ok {
		s.mu.Unlock()
		return chattransport.Refuse(fmt.Errorf("%w: %s", chattransport.ErrNotPending, ask.ID))
	}
	result, err := reply(pending)
	if err != nil {
		s.mu.Unlock()
		if errors.Is(err, chattransport.ErrRefused) {
			return err
		}
		return chattransport.Refuse(err)
	}
	delete(g.asks, ask.ID)
	s.mu.Unlock()

	interrupted := func() bool { return pending.turn != "" && g.stopping == pending.turn }
	err = g.client.answer(ctx, pending.id, result, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		if interrupted() {
			return false // no yes may follow the owner's interrupt
		}
		if no && !pending.helper && pending.turn != "" && g.running == pending.turn {
			// The turn can end before the write returns.
			g.refused = pending.turn
		}
		return true
	})
	switch {
	case err == nil:
		return nil
	case !errors.Is(err, errNotSent):
		return fmt.Errorf("the answer to %s is uncertain: %w", ask.ID, err)
	}
	s.mu.Lock()
	cancel := interrupted()
	if !g.over && !cancel {
		g.asks[ask.ID] = pending
	}
	s.mu.Unlock()
	if cancel {
		g.client.answerLater(pending.id, pending.cancelled(), nil)
	}
	return chattransport.Refuse(err)
}

func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		g := s.last
		if g != nil {
			g.finishLocked()
		}
		s.mu.Unlock()
		s.end()
		if g != nil {
			s.closeErr = g.stop(context.Background(), stopGrace)
		}
		s.emitMu.Lock()
		s.shut = true
		close(s.out)
		s.emitMu.Unlock()
	})
	return s.closeErr
}

func (s *Session) emit(o chattransport.Observation) {
	s.emitMu.Lock()
	defer s.emitMu.Unlock()
	if s.shut {
		return
	}
	o.At = time.Now()
	select {
	case s.out <- o:
	case <-s.life.Done():
	}
}

func (g *generation) event(turn chattransport.TurnID, e chattransport.Event) {
	g.observe(chattransport.Observation{Turn: turn}, e)
}

// observe puts an event with what belongs to it on the stream.
func (g *generation) observe(o chattransport.Observation, e chattransport.Event) {
	e.TurnID = string(o.Turn)
	o.Generation, o.Call, o.Event = g.number, e.ToolID, &e
	g.s.emit(o)
}

func (g *generation) turn() chattransport.TurnID {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	return g.running
}

// request serves the agent's requests. Files and terminals are not offered to
// it, and questions only when Options says so.
func (g *generation) request(id json.RawMessage, method string, params json.RawMessage) *rpcError {
	switch {
	case method == "session/request_permission":
	case method == "elicitation/create" && g.s.options.Questions:
		return g.question(id, params)
	default:
		return &rpcError{Code: codeMethodNotFound, Message: "unsupported method: " + chattransport.OneLine(method, 80)}
	}
	var in struct {
		SessionID string          `json:"sessionId"`
		ToolCall  json.RawMessage `json:"toolCall"`
		Options   []struct {
			ID   string `json:"optionId"`
			Kind string `json:"kind"`
		} `json:"options"`
	}
	var update toolUpdate
	if json.Unmarshal(params, &in) != nil || json.Unmarshal(in.ToolCall, &update) != nil || update.ID == "" {
		return &rpcError{Code: codeInvalidParams, Message: "unreadable permission request"}
	}
	if !g.ready || in.SessionID != g.id {
		return &rpcError{Code: codeInvalidParams, Message: "unknown session"}
	}
	pending := pendingAsk{id: append(json.RawMessage{}, id...)}
	for _, o := range in.Options {
		switch {
		case o.Kind == "allow_once" && pending.allow == "":
			pending.allow = o.ID
		case o.Kind == "reject_once" && pending.reject == "":
			pending.reject = o.ID
		}
	}
	v := &g.own
	if child, ok := g.childIn(in.ToolCall); ok {
		v = &g.helper(child).voice
		pending.helper = true
	}
	tool := g.tool(v, update, true)
	g.tellHeld(v)
	g.closeText(v)
	input := tool.input
	switch {
	case len(input) > 0 && g.s.options.Provider == "claude":
		input = withChanges(input, tool.edits)
	case len(input) > 0:
	case string(update.Input) == "{}" && len(tool.changes()) == 0:
		input = json.RawMessage("{}") // the tool takes nothing
	default:
		input = tool.asked(in.ToolCall)
		if edits := tool.changes(); len(edits) > 0 {
			input = editInput(input, edits)
		}
	}
	return g.wait(pending, chattransport.Observation{Call: update.ID, Parent: v.parent()}, chattransport.PermissionAsk{
		ToolName: tool.name(), Input: input, Summary: tool.summary(),
	})
}

// wait puts a request on the stream and keeps it until it is settled.
func (g *generation) wait(pending pendingAsk, o chattransport.Observation, ask chattransport.PermissionAsk) *rpcError {
	s := g.s
	s.mu.Lock()
	pending.turn = g.running
	switch {
	case pending.turn != "" && g.stopping == pending.turn:
		s.mu.Unlock()
		g.client.answerLater(pending.id, pending.cancelled(), nil)
		return nil
	case g.over || len(g.asks) >= maxAsks:
		s.mu.Unlock()
		return &rpcError{Code: codeInvalidParams, Message: "nothing can be asked now"}
	}
	g.askSeq++
	ask.ID, ask.Provider = fmt.Sprintf("ask-%d-%d", g.number, g.askSeq), s.options.Name
	g.asks[ask.ID] = pending
	s.mu.Unlock()
	o.Generation, o.Turn, o.Ask = g.number, pending.turn, &ask
	s.emit(o)
	return nil
}

func (g *generation) notification(method string, params json.RawMessage) {
	switch method {
	case "$/cancel_request":
		var in struct {
			ID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(params, &in) == nil {
			g.withdraw(func(p pendingAsk) bool { return string(p.id) == string(in.ID) })
		}
	case "session/update":
		var in struct {
			SessionID string          `json:"sessionId"`
			Update    json.RawMessage `json:"update"`
		}
		// Before the session is open its ID can still be missing here.
		if json.Unmarshal(params, &in) == nil && (in.SessionID == g.id || g.id == "") {
			g.update(in.Update)
		}
	case "quota/status_update":
		g.limitsSaid(params)
	case "auth/status_update":
		g.accountSaid(params)
	case "_auth/status_update":
		g.identitySaid(params)
	default:
		if h := g.s.options.Helpers; h != nil && h.Method != "" && method == h.Method {
			g.childSaid(params)
		}
	}
}

// withdraw closes the requests that match: the agent took them back, or its turn
// is over.
func (g *generation) withdraw(match func(pendingAsk) bool) {
	g.s.mu.Lock()
	withdrawn := map[string]pendingAsk{}
	for key, ask := range g.asks {
		if match(ask) {
			delete(g.asks, key)
			withdrawn[key] = ask
		}
	}
	g.s.mu.Unlock()
	for _, key := range slices.Sorted(maps.Keys(withdrawn)) {
		ask := withdrawn[key]
		g.client.answerLater(ask.id, ask.cancelled(), nil)
		g.observe(chattransport.Observation{Turn: ask.turn, Withdrawn: key}, chattransport.Event{Kind: chattransport.EventAskWithdrawn})
	}
}

func (g *generation) update(raw json.RawMessage) {
	var kind struct {
		Kind string `json:"sessionUpdate"`
	}
	if json.Unmarshal(raw, &kind) != nil {
		return
	}
	if child, ok := g.childIn(raw); ok {
		// What it says about itself is not about this session.
		if g.ready {
			g.converse(&g.helper(child).voice, kind.Kind, raw)
		}
		return
	}
	// A conversation that is repeated while the session opens is not passed on.
	if g.learn(kind.Kind, raw) || !g.ready {
		return
	}
	g.converse(&g.own, kind.Kind, raw)
}

// converse reads an update that is part of the conversation.
func (g *generation) converse(v *voice, kind string, raw json.RawMessage) {
	switch kind {
	case "agent_message_chunk", "agent_thought_chunk":
		var chunk struct {
			Message string `json:"messageId"`
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &chunk) == nil && chunk.Content.Type == "text" && chunk.Content.Text != "" {
			g.say(v, kind == "agent_thought_chunk", chunk.Message, chunk.Content.Text)
		} else if kind == "agent_thought_chunk" && !v.text.thought {
			g.closeText(v) // a thought without text still ends the message
		}
	case "user_message_chunk":
		g.closeText(v)
	case "tool_call", "tool_call_update":
		var t toolUpdate
		if json.Unmarshal(raw, &t) == nil && t.ID != "" {
			tool := g.tool(v, t, kind == "tool_call")
			g.madeBy(t, tool)
		}
	}
}

// say adds one piece to the open text, or opens the next one.
func (g *generation) say(v *voice, thought bool, message, text string) {
	turn := g.turn()
	g.tellHeld(v)
	b := &v.text
	if b.open && (b.thought != thought || b.agent != message || b.turn != turn) {
		g.closeText(v)
	}
	if !b.open {
		id := message
		if id == "" {
			id = g.nextText()
		}
		b.open, b.thought, b.agent, b.id, b.turn = true, thought, message, id, turn
	}
	b.text.WriteString(text)
	if v.helper == nil && !thought && strings.TrimSpace(text) != "" {
		g.s.mu.Lock()
		g.refused = ""
		g.s.mu.Unlock()
	}
	kind := chattransport.EventTextDelta
	if thought {
		kind = chattransport.EventThinkingDelta
	}
	g.spoken(v, turn, chattransport.Event{Kind: kind, MessageID: b.id, Text: text})
	if b.text.Len() >= maxText {
		g.closeText(v)
	}
}

// nextText is the ID of a message that the agent gave none.
func (g *generation) nextText() string {
	g.texts++
	return fmt.Sprintf("text-%d-%d", g.number, g.texts)
}

// closeTexts ends every open text, since a text belongs to one turn.
func (g *generation) closeTexts() {
	g.closeText(&g.own)
	for _, h := range g.helpers {
		g.closeText(&h.voice)
	}
}

func (g *generation) closeText(v *voice) {
	b := &v.text
	defer g.tellHeld(v)
	if !b.open {
		return
	}
	text := b.text.String()
	b.open = false
	b.text.Reset()
	kind := chattransport.EventText
	if b.thought {
		kind = chattransport.EventThinking
	}
	if strings.TrimSpace(text) != "" {
		g.spoken(v, b.turn, chattransport.Event{Kind: kind, MessageID: b.id, Text: text})
	}
}

// toolUpdate is a tool call or a change to one. Fields left out keep what was
// said before.
type toolUpdate struct {
	ID      string          `json:"toolCallId"`
	Name    string          `json:"name"`
	Title   string          `json:"title"`
	Kind    string          `json:"kind"`
	Status  string          `json:"status"`
	Input   json.RawMessage `json:"rawInput"`
	Content []toolContent   `json:"content"`
	Places  []struct {
		Path string `json:"path"`
	} `json:"locations"`
	Output json.RawMessage `json:"rawOutput"`
	Meta   json.RawMessage `json:"_meta"`
}

// toolCall is what the agent has said about one call.
type toolCall struct {
	tool, title, kind string
	input             json.RawMessage
	told, done        bool

	edits   []edit
	diffs   []toolContent // original changes for a later permission request
	ending  string        // exit status for the command record
	places  []string      // the files it names
	printed string        // the output of a command so far
	exit    *int
}

func (t *toolCall) name() string {
	for _, name := range []string{t.tool, t.kind} {
		if name != "" {
			return chattransport.OneLine(name, 80)
		}
	}
	return "tool"
}

// asked is what a request is about when the call has no input: what the agent
// did say, with the changes it showed when the call began.
func (t *toolCall) asked(call json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage
	if len(t.diffs) == 0 || json.Unmarshal(call, &fields) != nil || !absent(fields["content"]) {
		return append(json.RawMessage{}, call...)
	}
	diffs, err := json.Marshal(t.diffs)
	if err != nil {
		return append(json.RawMessage{}, call...)
	}
	fields["content"] = diffs
	whole, err := json.Marshal(fields)
	if err != nil {
		return append(json.RawMessage{}, call...)
	}
	return whole
}

// words are the title of a call without an input, with the files that it leaves
// out: nobody can say yes to "Edit files".
func (t *toolCall) words() string {
	if len(t.places) == 0 && t.saysNothing() {
		return ""
	}
	if t.tool == codexCommand && len(t.input) == 0 && t.title != "" {
		return codexDescribes + t.title
	}
	var missing []string
	for _, place := range t.places {
		if !strings.Contains(t.title, filepath.Base(place)) {
			missing = append(missing, place)
		}
	}
	if len(missing) == 0 {
		return t.title
	}
	return t.title + ": " + strings.Join(missing, ", ")
}

// summary prefers the real input to the agent's own description of it.
func (t *toolCall) summary() string {
	if len(t.input) > 0 {
		return chattransport.Summarize(t.input, 160)
	}
	if t.tool == codexCommand && t.title != "" {
		return chattransport.OneLine(t.words(), 160)
	}
	if len(t.places) > 0 && t.title != "" && (len(t.diffs) == 0 || t.diffs[0].Meta.Kind == "") {
		return chattransport.OneLine(t.words(), 160)
	}
	if edits := t.changes(); len(edits) > 0 {
		return chattransport.OneLine(describeEdits(edits), 160)
	}
	return chattransport.OneLine(t.words(), 160)
}

// saysNothing reports a title that only repeats the name of the tool.
func (t *toolCall) saysNothing() bool {
	return t.title == t.tool || t.tool == "Bash" && t.title == "Terminal" || t.tool == "Read" && t.title == "Read File"
}

func (t *toolCall) record() chattransport.EventRecord {
	record := chattransport.LineRecord(t.words())
	if len(t.input) > 0 {
		record = chattransport.CallRecord(t.input)
	} else if edits := t.changes(); len(edits) > 0 {
		record = chattransport.LineRecord(describeEdits(edits))
	}
	switch t.kind {
	case "read":
		record.Quiet = chattransport.QuietRead
	case "search":
		record.Quiet = chattransport.QuietSearch
	}
	return record
}

// heldCall is a call that is not on the stream yet, with the turn it began in.
type heldCall struct {
	id   string
	call *toolCall
	turn chattransport.TurnID
}

// says reports whether the line of a call can say what it does. Claude Code
// reports a call when the model begins to write it: the input is empty then, and
// comes field by field in the updates after it. A line is written only once.
func (t *toolCall) says(provider string) bool {
	if provider != "claude" {
		return true
	}
	var fields map[string]json.RawMessage
	if len(t.input) == 0 || json.Unmarshal(t.input, &fields) != nil {
		return false
	}
	switch t.kind {
	case "execute":
		return fields["command"] != nil
	case "edit", "read":
		return fields["file_path"] != nil || fields["path"] != nil || fields["notebook_path"] != nil
	}
	return true
}

// tellHeld puts the held calls on the stream as they are known now. It comes
// before anything else that the voice says, so the order stays.
func (g *generation) tellHeld(v *voice) {
	held := v.held
	v.held = nil
	for _, h := range held {
		h.call.told = true
		g.spoken(v, h.turn, chattransport.Event{Kind: chattransport.EventToolUse, ToolID: h.id, ToolName: h.call.name(), ToolInput: h.call.summary(), EventRecord: h.call.record()})
	}
}

func (g *generation) interrupted(turn chattransport.TurnID) bool {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	return turn != "" && g.stopping == turn
}

func (v *voice) forgetTools() {
	clear(v.tools)
	v.toolBytes = 0
}

// tool merges an update and puts what is new on the stream: the call itself
// once, and its result once. announce is false for a change to a call that
// should have been seen already.
func (g *generation) tool(v *voice, u toolUpdate, announce bool) *toolCall {
	final := u.Status == "completed" || u.Status == "failed"
	t := v.tools[u.ID]
	if t == nil {
		if len(v.tools) >= maxTools || v.toolBytes >= v.maxToolBytes() {
			g.tellHeld(v)
			v.forgetTools()
		}
		t = &toolCall{told: final && !announce}
		v.tools[u.ID] = t
	}
	if read := g.s.options.ToolName; read != nil && !absent(u.Meta) {
		if name := read(u.Meta); name != "" {
			u.Name = name
		}
	}
	for _, f := range []struct {
		to   *string
		from string
	}{{&t.tool, u.Name}, {&t.title, u.Title}, {&t.kind, u.Kind}} {
		if f.from != "" {
			*f.to = f.from
		}
	}
	if !absent(u.Input) && string(u.Input) != "{}" {
		v.toolBytes += len(u.Input) - len(t.input)
		t.input = append(json.RawMessage{}, u.Input...)
	}
	if t.done {
		return t // all it had to say was taken
	}
	if edits := readEdits(u.Content); len(edits) > 0 {
		for _, e := range t.edits {
			v.toolBytes -= len(e.diff)
		}
		for _, e := range edits {
			v.toolBytes += len(e.diff)
		}
		t.edits = edits
		for _, c := range t.diffs {
			v.toolBytes -= c.diffBytes()
		}
		t.diffs = nil
		for _, c := range u.Content {
			if c.Type == "diff" && c.Path != "" {
				v.toolBytes += c.diffBytes()
				t.diffs = append(t.diffs, c)
			}
		}
	}
	if len(u.Places) > 0 {
		t.places = nil
		for _, place := range u.Places {
			if place.Path != "" && !slices.Contains(t.places, place.Path) {
				t.places = append(t.places, place.Path)
			}
		}
	}
	v.toolBytes -= len(t.printed)
	t.terminal(u)
	v.toolBytes += len(t.printed)
	turn := g.turn()
	switch held := slices.ContainsFunc(v.held, func(h heldCall) bool { return h.call == t }); {
	case t.told:
	case final || t.says(g.s.options.Provider):
		if !held {
			g.closeText(v)
			v.held = append(v.held, heldCall{u.ID, t, turn})
		}
		g.tellHeld(v)
	case !held:
		g.closeText(v)
		v.held = append(v.held, heldCall{u.ID, t, turn})
	}
	if len(t.edits) > 0 && u.Status == "completed" {
		g.edited(t.edits)
	}
	if final {
		t.done = true
		var parts []string
		for _, c := range u.Content {
			if text := c.Content.Text; text != "" {
				if g.s.options.Provider == "claude" {
					text = unfenced(text)
				}
				parts = append(parts, text)
			}
		}
		text := strings.Join(parts, " ")
		record := chattransport.OutputRecord(strings.Join(parts, "\n"))
		if t.printed != "" {
			text, record = t.printed, chattransport.OutputRecord(t.printed)
		}
		if t.ending != "" && g.s.options.Provider == "codex" {
			record = chattransport.OutputRecord(text + t.ending)
		} else if text == "" && u.Status == "completed" && len(t.edits) > 0 {
			record = chattransport.DiffRecord(patch(t.edits, g.dir()))
		}
		if u.Status == "failed" && g.s.options.Provider == "claude" && g.interrupted(turn) && claudeStopped(u.Meta, text) {
			text, record = claudeStoppedCall, chattransport.EventRecord{}
		}
		switch {
		case u.Status == "completed":
			text = chattransport.OneLine(text, 160)
		case t.exit != nil:
			text = chattransport.OneLine(strings.TrimSuffix(fmt.Sprintf("exit code %d: %s", *t.exit, text), ": "), maxFailure)
		case text == "":
			text = "failed"
		}
		t.edits, t.diffs, t.printed = nil, nil, ""
		g.spoken(v, turn, chattransport.Event{Kind: chattransport.EventToolResult, ToolID: u.ID, Text: text, IsError: u.Status == "failed", EventRecord: record})
		g.helperEnded(u.ID, u.Status == "failed")
	}
	return t
}

var _ chattransport.SessionDriver = (*Session)(nil)
