package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/usage"
)

// The modes of the Codex adapter in which the owner answers what goes past the
// sandbox. In its own first mode a model answers, and in another one nobody.
const (
	CodexReadOnly       = "read-only"
	CodexWorkspaceWrite = "workspace-write"
)

var codexOwnersModes = []string{CodexReadOnly, CodexWorkspaceWrite}

// codexInputMessage stands over every form with questions of Codex itself. The
// form of a tool server has the server's own words there.
const codexInputMessage = "Codex needs your input to continue."

// codexServerTool stands for the name of a tool of an MCP server until its input
// is read; see CodexToolName.
const codexServerTool = "MCP tool"

// ErrNotOwnersMode means that the adapter does not keep to the mode Marshal
// chose, so somebody else than the owner could approve. The version of the
// adapter need not be the reason: a company's rules for Codex can be.
var ErrNotOwnersMode = errors.New("Codex does not leave approvals to the owner")

// CodexOptions is what a host decides for a conversation with Codex over its
// adapter. The rest of the launch goes into the environment of the process.
type CodexOptions struct {
	// Version is Marshal's version, which the adapter is told.
	Version string
	// Mode is CodexReadOnly or CodexWorkspaceWrite. The environment has to name
	// the same one, so that no session opens in another.
	Mode string
	// Instructions are added to Codex's own instructions in every session.
	Instructions string
	// MCPServers are the servers Codex connects to in every session.
	MCPServers []MCPServer
	// Folders are more folders the agent may work in.
	Folders []string
}

// NewCodex returns an unstarted session driver for a conversation of the owner
// with Codex over its adapter. The arguments of the chattransport.Session start
// the adapter. It is also a chattransport.Configurer and a chattransport.Answerer.
//
// The driver puts every request on Events and answers none; see CodexToolName. A
// session that is not in the owner's mode is not handed over, and one that leaves
// it is ended.
func NewCodex(o CodexOptions, d chattransport.DriverOptions) (chattransport.SessionDriver, error) {
	if !slices.Contains(codexOwnersModes, o.Mode) {
		return nil, fmt.Errorf("%w: mode %q", ErrNotOwnersMode, o.Mode)
	}
	s := &codexSession{mode: o.Mode, out: make(chan chattransport.Observation, 512), drain: make(chan chan struct{}), ended: make(chan struct{})}
	s.Session = New(Options{
		Name: "Codex", Provider: "codex", Version: o.Version,
		MCPServers:   o.MCPServers,
		Folders:      o.Folders,
		KnownResume:  true,
		SystemPrompt: o.Instructions,
		Repeat:       true, // a new process does not know them any more
		Copies:       true,
		SignIn:       "codex login",
		Questions:    true,
		OwnAnswer:    "_note",
		Steer:        SessionSteering("Codex"),
		ToolName:     codexToolKind,
		Printed:      codexPrinted,
		Retry:        codexRetry,
		Limits:       &Limits{Main: "codex", From: "Codex over the ACP adapter", Window: codexLimit},
		ReadsAccount: true,
	}, d)
	go s.pass()
	return s, nil
}

// codexSession adds to a Session what is special about Codex: who approves, and
// how it names tools and questions.
type codexSession struct {
	*Session
	mode string

	out   chan chattransport.Observation
	drain chan chan struct{}
	ended chan struct{} // out is closed

	left uint64 // the last process that was ended for its mode; only pass uses it
}

func (s *codexSession) Events() <-chan chattransport.Observation { return s.out }

func (s *codexSession) Start(ctx context.Context, session chattransport.Session) error {
	return s.checked(ctx, s.Session.Start(ctx, session))
}

func (s *codexSession) Resume(ctx context.Context, ref chattransport.SessionRef) error {
	return s.checked(ctx, s.Session.Resume(ctx, ref))
}

// checked compares the mode in which a session has just opened with the one
// Marshal chose. Then it chooses it once more in the session, since Codex keeps
// to a chosen mode in every turn. What fails here has had no message.
func (s *codexSession) checked(ctx context.Context, err error) error {
	if err != nil {
		return err
	}
	mode := s.present()
	if mode == s.mode {
		if err = s.Session.Configure(ctx, chattransport.Choice{Option: chattransport.OptionMode, Value: s.mode}); err == nil {
			mode = s.present()
		}
	}
	var refused *rpcError
	if errors.Is(err, chattransport.ErrNotOffered) || errors.As(err, &refused) && refused.Code != codeSignIn {
		err = fmt.Errorf("%w: %w", ErrNotOwnersMode, err)
	}
	if err == nil && mode != s.mode {
		err = fmt.Errorf("%w: its mode is %q instead of %q", ErrNotOwnersMode, chattransport.OneLine(mode, 80), s.mode)
	}
	if err != nil {
		return chattransport.Refuse(errors.Join(err, s.endProcess()))
	}
	s.catchUp()
	return nil
}

func (s *codexSession) present() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur.known.facts.Mode.Current
}

// endProcess ends the present process without closing the driver, whose stream
// still has to say how the turn ended.
func (s *codexSession) endProcess() error {
	s.mu.Lock()
	g := s.cur
	g.finishLocked()
	s.mu.Unlock()
	return g.stop(context.Background(), stopGrace)
}

// Configure makes the owner's choice. A mode in which not the owner approves is
// not offered.
func (s *codexSession) Configure(ctx context.Context, c chattransport.Choice) error {
	if c.Option == chattransport.OptionMode && !slices.Contains(codexOwnersModes, c.Value) {
		return chattransport.Refuse(fmt.Errorf("%w: mode %q: %w", chattransport.ErrNotOffered, c.Value, ErrNotOwnersMode))
	}
	if err := s.Session.Configure(ctx, c); err != nil {
		return err
	}
	s.catchUp()
	return nil
}

// pass hands the stream on.
func (s *codexSession) pass() {
	defer close(s.ended)
	defer close(s.out)
	in := s.Session.Events()
	for {
		select {
		case o, ok := <-in:
			if !ok {
				return
			}
			s.hand(o)
		case done := <-s.drain:
			for more := true; more; {
				select {
				case o, ok := <-in:
					if !ok {
						close(done)
						return
					}
					s.hand(o)
				default:
					more = false
				}
			}
			close(done)
		}
	}
}

// catchUp returns when everything the session has already said is on Events.
func (s *codexSession) catchUp() {
	done := make(chan struct{})
	select {
	case s.drain <- done:
		<-done
	case <-s.ended:
	}
}

func (s *codexSession) hand(o chattransport.Observation) {
	send := func(o chattransport.Observation) {
		select {
		case s.out <- o:
		case <-s.life.Done():
		}
	}
	if len(o.Questions) > 0 && o.Ask != nil {
		o.Questions, o.Ask = codexQuestions(o.Questions, *o.Ask)
	} else if o.Ask != nil && o.Ask.ToolName == codexServerTool {
		ask := *o.Ask
		ask.ToolName = codexNamed(ask.Input)
		o.Ask = &ask
	}
	if o.Facts == nil {
		send(o)
		return
	}
	facts := *o.Facts
	facts.Mode.List = slices.DeleteFunc(slices.Clone(facts.Mode.List), func(m chattransport.ModeOption) bool { return !slices.Contains(codexOwnersModes, m.ID) })
	o.Facts = &facts
	send(o)
	if slices.Contains(codexOwnersModes, facts.Mode.Current) || s.left == o.Generation {
		return
	}
	s.left = o.Generation
	e := chattransport.Event{Kind: chattransport.EventError, TurnID: string(o.Turn), Text: fmt.Sprintf(
		"Marshal ended this Codex process: it went over to the mode %q, in which not you approve what Codex does.", chattransport.OneLine(facts.Mode.Current, 80))}
	e.Note = chattransport.NoteWarning
	send(chattransport.Observation{Generation: o.Generation, At: o.At, Turn: o.Turn, Event: &e})
	go func() {
		s.mu.Lock()
		same := s.cur != nil && s.cur.number == o.Generation
		s.mu.Unlock()
		if same {
			_ = s.endProcess()
		}
	}()
}

// codexToolKind tells a call of a server's tool from every other one. Only the
// adapter writes this mark; the rest of the call can hold words of the model.
func codexToolKind(meta json.RawMessage) string {
	var in struct {
		Server bool `json:"is_mcp_tool_call"`
	}
	if json.Unmarshal(meta, &in) == nil && in.Server {
		return codexServerTool
	}
	return ""
}

// codexPrinted is the next piece of a command's output, and how it ended when
// that was not well. The adapter sends both only here.
func codexPrinted(meta json.RawMessage) string {
	type piece struct {
		Data string `json:"data"`
	}
	var in struct {
		Delta piece `json:"terminal_output_delta"`
		Whole piece `json:"terminal_output"`
		Exit  struct {
			Code   *int    `json:"exit_code"`
			Signal *string `json:"signal"`
		} `json:"terminal_exit"`
	}
	if json.Unmarshal(meta, &in) != nil {
		return ""
	}
	out := in.Delta.Data + in.Whole.Data
	switch {
	case in.Exit.Signal != nil && *in.Exit.Signal != "":
		out += "\n(ended by " + *in.Exit.Signal + ")"
	case in.Exit.Code != nil && *in.Exit.Code != 0:
		out += fmt.Sprintf("\n(exit code %d)", *in.Exit.Code)
	}
	return out
}

// codexRetry reads that Codex tries again after an error, as in an overload.
func codexRetry(meta map[string]json.RawMessage) (string, bool) {
	var in struct {
		Error struct {
			Message string `json:"message"`
			Again   bool   `json:"willRetry"`
		} `json:"error"`
	}
	if json.Unmarshal(meta["codex"], &in) != nil || !in.Error.Again {
		return "", false
	}
	return in.Error.Message, true
}

// CodexToolName is the PermissionAsk.ToolName of a tool of an MCP server. A host
// that answers for its own tools compares the whole name with each of them.
func CodexToolName(server, tool string) string { return server + ": " + tool }

func codexNamed(input json.RawMessage) string {
	var in struct {
		Server string `json:"server"`
		Tool   string `json:"tool"`
	}
	if json.Unmarshal(input, &in) != nil || in.Server == "" || in.Tool == "" {
		return codexServerTool
	}
	return CodexToolName(in.Server, in.Tool)
}

// codexQuestions puts the words of Codex's own form in their places: it names the
// question as the title of a field and its short label as the description.
func codexQuestions(questions []chattransport.Question, ask chattransport.PermissionAsk) ([]chattransport.Question, *chattransport.PermissionAsk) {
	var form struct {
		Message string `json:"message"`
		Schema  struct {
			Properties map[string]struct {
				Title string `json:"title"`
				About string `json:"description"`
				Meta  struct {
					Codex struct {
						Secret bool `json:"isSecret"`
					} `json:"codex"`
				} `json:"_meta"`
			} `json:"properties"`
		} `json:"requestedSchema"`
	}
	if json.Unmarshal(ask.Input, &form) != nil || form.Message != codexInputMessage {
		return questions, &ask
	}
	questions = slices.Clone(questions)
	for i := range questions {
		q := &questions[i]
		field := form.Schema.Properties[q.ID]
		q.Secret = q.Secret || field.Meta.Codex.Secret
		if strings.TrimSpace(field.Title) != "" {
			q.Header, q.Text = field.About, field.Title
		}
	}
	ask.Summary = chattransport.OneLine(questions[0].Text, 160)
	return questions, &ask
}

// codexLimit names a window as every other reader of Codex's limits does. The
// credits have no period that could be waited for.
func codexLimit(pool, _ string, w usage.Window) (usage.Window, bool) {
	id := strings.TrimPrefix(pool, "limit:") // the adapter's way out of a clash of names
	switch pool {
	case "credits":
		return w, false
	case "codex":
		return w, true
	case "codex_bengalfox":
		w.Label = "GPT-5.3-Codex-Spark · " + w.Label
	default:
		w.Label = "Other Codex limit · " + w.Label
	}
	w.LimitID = usage.CodexLimitID(id)
	return w, true
}

var (
	_ chattransport.Configurer = (*codexSession)(nil)
	_ chattransport.Answerer   = (*codexSession)(nil)
)
