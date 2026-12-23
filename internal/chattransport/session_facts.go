package chattransport

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Unknown is a state of its own in this file. A nil pointer, a nil list and an
// empty text or state mean "the provider did not say". A pointer to zero and an
// empty list that is not nil are what the provider did say.

const (
	// EventFacts brings a new report about the session in Observation.Facts.
	EventFacts EventKind = "facts"
	// EventAskWithdrawn means that the provider took back the permission
	// request named by Observation.Withdrawn. It no longer takes an answer,
	// and nobody has answered it.
	EventAskWithdrawn EventKind = "ask_withdrawn"
	// EventThinkingDelta is a streamed fragment of the provider's thinking
	// text.
	EventThinkingDelta EventKind = "thinking_delta"
	// EventThinking is one complete block of thinking text. It supersedes the
	// fragments of the same message.
	EventThinking EventKind = "thinking"
	// EventDiff is what the turn has changed in the files so far, in Output. It
	// replaces the one before it. OutputCut says that its end was left out.
	EventDiff EventKind = "diff"
)

// Usage is what one owner turn used, on the EventResult that ends the turn.
// The driver makes it from the provider's own counts and never estimates.
type Usage struct {
	OutputTokens *int64
	// InputTokens leaves out what the two counts of the cache have.
	InputTokens      *int64
	CacheReadTokens  *int64
	CacheWriteTokens *int64
	// ModelMs is the time the models worked, without the time of tools. A
	// provider that only knows the two together leaves it unknown.
	ModelMs *int64
}

// Rate is the output tokens per second of model time. ok is false unless the
// provider reported both and both are above zero.
func (u *Usage) Rate() (rate float64, ok bool) {
	if u == nil || u.OutputTokens == nil || u.ModelMs == nil || *u.OutputTokens <= 0 || *u.ModelMs <= 0 {
		return 0, false
	}
	return float64(*u.OutputTokens) * 1000 / float64(*u.ModelMs), true
}

// Facts is everything one provider process has said about its session so far.
// Each report is complete: it replaces the one before it, and what it leaves
// out is unknown. A new process starts with nothing known. Nobody changes a
// report, or a list in it, after it was put on the stream.
//
// All texts are written by the provider and untrusted.
type Facts struct {
	CLIVersion string
	Account    string // a label the driver has masked, never a full address
	Plan       string
	SignIn     SignInState

	Commands []ProviderCommand
	// ScreenOnly names the commands that need the provider's own screen. They
	// are not among Commands, because they do not work in a message.
	ScreenOnly []string

	Model ModelFacts
	Level LevelFacts
	Mode  ModeFacts

	Context ContextFacts

	Helpers []Helper
	Title   string
	Steps   []Step // the provider's to-do list or plan
	Servers []ToolServer
	Tools   *int // how many tools the model can call, those of Servers included
}

// SignInState says whether the provider has an account to work with.
type SignInState string

const (
	SignInUnknown SignInState = ""
	SignedIn      SignInState = "signed_in"
	SignedOut     SignInState = "signed_out"
)

// ProviderCommand is a command of the provider. It is run by sending its name
// as a turn.
type ProviderCommand struct {
	Name        string // without the leading slash
	Description string
	Kind        CommandKind
}

// CommandKind tells the provider's own commands from skills.
type CommandKind string

const (
	CommandProvider CommandKind = "command"
	CommandSkill    CommandKind = "skill"
)

// ModelFacts is the present model and the ones that can be chosen.
type ModelFacts struct {
	Current  string // the ID
	List     []ModelOption
	ChosenBy ChosenBy
	// Exact is the full name of the present model when Current is only a short
	// name for it, such as "default".
	Exact string
}

type ModelOption struct{ ID, Name string }

// ChosenBy says whose choice the present model is.
type ChosenBy string

const (
	ChosenUnknown   ChosenBy = ""
	ChosenByOwner   ChosenBy = "owner"
	ChosenByDefault ChosenBy = "default"
)

// LevelFacts is the present thinking level and those of the present model.
type LevelFacts struct {
	Current string
	List    []string
	// Names are the provider's own names of levels in List, where they differ
	// from the value.
	Names map[string]string
}

// ModeFacts is the present mode and the ones the provider has.
type ModeFacts struct {
	Current string // the ID
	List    []ModeOption
}

type ModeOption struct {
	ID, Name, Meaning string
	// Forbidden is the reason why Marshal's rules do not allow this mode here.
	// Empty means allowed. The host fills it in; a driver does not know the
	// rules.
	Forbidden string
}

// ContextFacts is one reading of how full the conversation is, in tokens.
type ContextFacts struct {
	Used, Size *int64
	At         time.Time // zero when there was no reading
}

// Helper is a sub-agent or a background job of the provider. It is not one of
// Marshal's workers.
type Helper struct {
	Name  string
	State HelperState
	Call  string // the tool call it belongs to, when known
	Kind  HelperKind
}

// HelperKind tells an agent from a background job. Empty is not known.
type HelperKind string

const (
	HelperAgent      HelperKind = "agent"
	HelperBackground HelperKind = "background"
)

type HelperState string

const (
	HelperUnknown HelperState = ""
	HelperRunning HelperState = "running"
	HelperDone    HelperState = "done"
	HelperFailed  HelperState = "failed"
)

// Step is one line of the provider's to-do list or plan.
type Step struct {
	Text  string
	State StepState
}

type StepState string

const (
	StepUnknown StepState = ""
	StepPending StepState = "pending"
	StepRunning StepState = "running"
	StepDone    StepState = "done"
)

// ToolServer is a tool server (MCP) the provider uses.
type ToolServer struct {
	Name  string
	State ServerState
}

type ServerState string

const (
	ServerUnknown   ServerState = ""
	ServerConnected ServerState = "connected"
	ServerFailed    ServerState = "failed"
)

// Option is something the owner can choose for a session.
type Option string

const (
	OptionModel Option = "model"
	OptionLevel Option = "level"
	OptionMode  Option = "mode"
)

// Choice is one pick of the owner: the ID of a model or a mode, or a level.
type Choice struct {
	Option Option
	Value  string
}

// ErrNotOffered refuses a choice that is not in the provider's present list, or
// that Marshal's rules forbid.
var ErrNotOffered = errors.New("this choice is not offered")

// Offers refuses a choice these facts do not list. While the list is unknown
// every choice is refused.
func (f Facts) Offers(c Choice) error {
	found := false
	switch c.Option {
	case OptionModel:
		found = slices.ContainsFunc(f.Model.List, func(m ModelOption) bool { return m.ID == c.Value })
	case OptionLevel:
		found = slices.Contains(f.Level.List, c.Value)
	case OptionMode:
		i := slices.IndexFunc(f.Mode.List, func(m ModeOption) bool { return m.ID == c.Value })
		if found = i >= 0; found && f.Mode.List[i].Forbidden != "" {
			return Refuse(fmt.Errorf("%w: mode %q: %s", ErrNotOffered, c.Value, f.Mode.List[i].Forbidden))
		}
	default:
		return Refuse(fmt.Errorf("%w: unknown option %q", ErrNotOffered, c.Option))
	}
	if !found || c.Value == "" {
		return Refuse(fmt.Errorf("%w: %s %q", ErrNotOffered, c.Option, c.Value))
	}
	return nil
}

// Configurer is a SessionDriver whose session takes a new choice.
type Configurer interface {
	// Configure sets one option of the present process, only ever because the
	// owner chose it. It refuses what Facts.Offers refuses, and a refusal
	// changes nothing.
	//
	// Before it returns nil, the provider's answer is on Events as an
	// EventFacts. The answer can differ from the choice, so the caller compares
	// them. After any other error it is not known which value is set; the next
	// report says it. A new process forgets every choice: the caller makes them
	// again after Start and Resume.
	Configure(context.Context, Choice) error
}

// Configure passes the owner's choice to a driver, or refuses with
// ErrUnsupported when the driver takes none.
func Configure(ctx context.Context, d SessionDriver, c Choice) error {
	if taker, ok := d.(Configurer); ok {
		return taker.Configure(ctx, c)
	}
	return Refuse(fmt.Errorf("choosing a %s is %w", c.Option, ErrUnsupported))
}

// FactsView keeps the facts of the newest process of one session. The zero
// value knows nothing. It is not safe for use from several goroutines.
type FactsView struct {
	generation uint64
	facts      Facts
}

// Apply takes every observation of the session in the order of its stream. It
// reports whether the facts changed. The first observation of a new process
// makes everything unknown; facts of an older process are not applied.
func (v *FactsView) Apply(o Observation) bool {
	changed := false
	if o.Generation > v.generation {
		v.generation, v.facts, changed = o.Generation, Facts{}, true
	}
	if o.Generation < v.generation || o.Facts == nil {
		return changed
	}
	v.facts = *o.Facts
	return true
}

// Facts returns what is known, and the generation of the process that said it.
func (v *FactsView) Facts() (Facts, uint64) { return v.facts, v.generation }
