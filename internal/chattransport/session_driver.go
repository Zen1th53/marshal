package chattransport

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// SessionDriver is one provider conversation as a session host sees it. It is
// built around the existing Transport, which stays as it is for the Board.
//
// Generations. Every provider process of a session has its own generation
// number. Start launches the first one and each Resume launches the next; a
// driver never launches a process on its own, so a turn cannot reach a process
// the host does not know about. Every Observation names the generation it came
// from. An observation of an older generation can still arrive after Resume:
// it may be recorded, but it never changes the state of the current one.
//
// Refusals. An error that matches ErrRefused promises that nothing reached the
// provider. After any other error from Send the delivery is uncertain and the
// message must not be repeated without the owner.
//
// Turns. One turn runs at a time. It ends with an EventResult or, without a
// result, with an EventExit; both name the turn. When Events closes while a
// turn is running, that turn has no known outcome. Silence is never an outcome:
// no method and no timer invents a result or answers a permission request.
//
// Facts. What a provider says about itself, such as its commands and models,
// comes as an EventFacts. A driver that takes the owner's choice of a model,
// level or mode is also a Configurer; see Configure.
//
// Questions. A provider's question to the owner is a permission request with
// Observation.Questions. It takes its answers through Answerer; see Answer.
//
// All methods can be called from different goroutines. A driver must keep
// Events drained; a full channel holds the provider back.
type SessionDriver interface {
	// Start launches the first process. Session.SessionID, when set, is the
	// provider session it continues. A successful Start happens once; after a
	// Start that launched nothing, it can be tried again.
	Start(context.Context, Session) error
	// Capabilities says which optional actions the provider supports. It can
	// be asked at any time; before Start it is what the driver knows without
	// asking the provider.
	Capabilities() Capabilities
	// Send delivers one owner turn. The turn needs an ID and text.
	Send(context.Context, Turn, Delivery) error
	// Interrupt stops the running turn, which still ends with its own event.
	Interrupt(context.Context, TurnID) error
	// Decide answers a permission request that this driver put on Events. A
	// request is answered at most once and dies with its process.
	Decide(context.Context, PermissionAsk, Decision) error
	// Events is the single, ordered stream of output and permission requests.
	// It closes after Close.
	Events() <-chan Observation
	// Resume ends the current process, if it still runs, and continues the
	// given provider session in a new generation. If it fails, no process of
	// this driver accepts turns and Resume can be tried again.
	Resume(context.Context, SessionRef) error
	// Fork copies a provider session and returns the copy.
	Fork(context.Context, SessionRef) (SessionRef, error)
	// Limits reads the provider's own usage report.
	Limits(context.Context) (usage.Quota, error)
	// Close ends the process and the stream. It can be called repeatedly.
	Close() error
}

// TurnID is the ID of an owner turn (Turn.ID).
type TurnID string

// SessionRef names a session in the provider's own numbering.
type SessionRef struct{ ID string }

// Delivery says how a turn reaches the provider. The zero value starts a new
// turn. Steer adds the text to the named turn instead, and is refused when that
// turn is no longer the running one.
//
// A driver refuses the whole message with ErrUnsupported when it cannot carry
// one of the attachments. Nothing is left out silently. A caller looks at
// Capabilities first: a driver that knows no attachments ignores them.
type Delivery struct {
	Steer       TurnID
	Attachments []Attachment
}

// Attachment is a picture or the text of a file that goes with a message. A
// media type of "image/..." makes it a picture (Capabilities.Pictures);
// everything else is a file (Capabilities.EmbeddedFiles).
type Attachment struct {
	Name      string // for the provider's eyes; can be empty
	MediaType string
	Data      []byte
}

// Picture reports whether the attachment is a picture.
func (a Attachment) Picture() bool { return strings.HasPrefix(a.MediaType, "image/") }

// Capabilities are the optional actions of a driver. A false field means the
// matching method refuses with ErrUnsupported. The second group has no method
// of its own: a false field there means that the caller must not try it.
type Capabilities struct {
	Steer       bool // Send with Delivery.Steer
	Interrupt   bool
	Permissions bool // permission requests on Events, answered with Decide
	Resume      bool
	Fork        bool
	Limits      bool

	Questions     bool // questions with choices for the owner
	Compact       bool // shortening the conversation
	Pictures      bool // pictures in a turn
	EmbeddedFiles bool // the text of files in a turn, apart from the message

	// NoWithoutWords says that a No cannot take Decision.Message to the model.
	NoWithoutWords bool
}

// Observation is one thing a provider process did. Exactly one of Event and Ask
// is set. Facts, Withdrawn and Usage add to an Event of the kind they name.
type Observation struct {
	Generation uint64
	At         time.Time // when the driver saw it; zero when it does not say
	Turn       TurnID    // the owner turn it belongs to, when known
	Call       string    // the provider's tool call ID, when known
	// Parent is the tool call of the helper (sub-agent) that did this. It is
	// empty for the conversation itself, and when the provider does not say.
	Parent string
	Event  *Event
	// Ask carries an ID made by the driver. It is unique for the driver's
	// generations, so an answer cannot reach another request.
	Ask *PermissionAsk
	// Questions, with Ask, says that the provider wants answers rather than a
	// permission. Allowing such a request without answers is refused; Decide
	// can only turn it down. Without Ask they are questions that the provider
	// wrote into its turn, with their text in Event: it waits for an ordinary
	// message of the owner, which has to be added to the turn while that runs.
	Questions []Question

	Facts     *Facts // with EventFacts
	Withdrawn string // with EventAskWithdrawn: the ID of the request
	Usage     *Usage // with EventResult: what the turn used; nil when unknown

	// OwnerTook is how long the turn had waited for the owner's answers when
	// this was seen. The host sets it, not a driver.
	OwnerTook time.Duration
}

// Question is one question of the provider to the owner. Its texts are written
// by the provider and untrusted.
type Question struct {
	ID       string // names it in an Answer
	Header   string // a very short label; can be empty
	Text     string
	Options  []QuestionOption // empty when only the owner's own words count
	Multiple bool             // more than one option can be chosen
	FreeText bool             // the owner can write an answer of their own
	Secret   bool             // the answer must not be shown or kept
}

type QuestionOption struct{ Label, Description string }

// Answer is the owner's answer to one question: the labels of the chosen
// options, or the owner's own words.
type Answer struct {
	Question string // Question.ID
	Values   []string
}

// Answerer is a SessionDriver that can put questions on Events.
type Answerer interface {
	// Answer answers every question of a request that waits. Like Decide it
	// works at most once for a request. It refuses what CheckAnswers refuses,
	// and the request then still waits.
	Answer(context.Context, PermissionAsk, []Answer) error
}

// AnswerQuestions passes the owner's answers to a driver, or refuses with
// ErrUnsupported when the driver takes none.
func AnswerQuestions(ctx context.Context, d SessionDriver, ask PermissionAsk, answers []Answer) error {
	if taker, ok := d.(Answerer); ok {
		return taker.Answer(ctx, ask, answers)
	}
	return Refuse(fmt.Errorf("answering a question is %w", ErrUnsupported))
}

// ErrBadAnswer refuses answers that do not fit the questions.
var ErrBadAnswer = errors.New("the answer does not fit the question")

// CheckAnswers refuses unless every question has exactly one Answer that fits
// it.
func CheckAnswers(questions []Question, answers []Answer) error {
	if len(questions) == 0 || len(answers) != len(questions) {
		return Refuse(fmt.Errorf("%w: %d questions, %d answers", ErrBadAnswer, len(questions), len(answers)))
	}
	for _, q := range questions {
		i := slices.IndexFunc(answers, func(a Answer) bool { return a.Question == q.ID })
		if i < 0 {
			return Refuse(fmt.Errorf("%w: a question has no answer", ErrBadAnswer))
		}
		values := answers[i].Values
		if len(values) == 0 || len(values) > 1 && !q.Multiple {
			return Refuse(fmt.Errorf("%w: %d values", ErrBadAnswer, len(values)))
		}
		for _, v := range values {
			offered := slices.ContainsFunc(q.Options, func(o QuestionOption) bool { return o.Label == v })
			if strings.TrimSpace(v) == "" || !offered && !q.FreeText {
				return Refuse(fmt.Errorf("%w: a value is not offered", ErrBadAnswer))
			}
		}
	}
	return nil
}

var (
	// ErrRefused marks an action that was refused before anything reached the
	// provider.
	ErrRefused = errors.New("refused")
	// ErrUnsupported marks an action the provider does not offer.
	ErrUnsupported = errors.New("not supported by this provider")
	// ErrNotRunning means no provider process can take the action.
	ErrNotRunning = errors.New("the provider session is not running")
	// ErrAlreadyStarted refuses a second Start.
	ErrAlreadyStarted = errors.New("the provider session was already started")
	// ErrDriverClosed refuses every action after Close.
	ErrDriverClosed = errors.New("the provider session is closed")
	// ErrNotPending refuses an answer to a request that is not waiting.
	ErrNotPending = errors.New("the permission request is not waiting for an answer")
)

// Refuse marks err as a refusal: nothing reached the provider.
func Refuse(err error) error { return fmt.Errorf("%w: %w", ErrRefused, err) }

// Unsupported is the refusal of an action a provider does not offer.
func Unsupported(provider, action string) error {
	return Refuse(fmt.Errorf("%s: %s is %w", provider, action, ErrUnsupported))
}
