package terminal

import (
	"context"
	"errors"
	"time"
)

// Needs is everything the window needs from outside. All of it is called away
// from the painting, so it may take its time. Only OpenBrowser may be nil. An
// error is never shown as it is: the window says in its own words what failed.
type Needs struct {
	// Send gives a message to the open conversation, or to a new one when none
	// was opened, and returns the reply as a stream: any events, then exactly one
	// Finished or Failed, then the sender closes the channel. Cancelling ctx
	// stops the turn; the window reads on until the channel is closed.
	Send func(ctx context.Context, m Message) <-chan Event
	// Answer gives the chosen choice of a question back.
	Answer func(ctx context.Context, questionID, choiceID string) error

	// Conversations lists the newest first; find is "" for all of them.
	Conversations func(ctx context.Context, find string) ([]Conversation, error)
	// OpenConversation makes one the open conversation and returns what was said.
	OpenConversation func(ctx context.Context, id string) ([]Past, error)
	// NewConversation makes the next message begin a new conversation.
	NewConversation func(ctx context.Context) error

	// Engines returns the engines to choose from and the present choice.
	Engines func(ctx context.Context) ([]Engine, Choice, error)
	// Choose sets engine, model and effort for the next messages.
	Choose func(ctx context.Context, c Choice) error

	// Project returns the project that is open.
	Project func(ctx context.Context) Project
	// WebAddress returns the address of the Web window, "" when there is none.
	WebAddress func(ctx context.Context) string
	// OpenBrowser passes on the click on "Open in browser". When it is nil or
	// fails, the window shows the address instead.
	OpenBrowser func(ctx context.Context, address string) error
}

// Message is what the user sends.
type Message struct {
	Text  string
	Files []File
}

// File is a file that goes with a message.
type File struct{ Path, Name string }

// EventKind is the kind of an event of a reply.
type EventKind int

const (
	TextPiece EventKind = iota + 1 // Text is to be appended to the answer
	Thinking                       // On, and Text when the engine shows its thinking
	Activity                       // Title and State of one use of a tool
	Question                       // QuestionID, Text and Choices
	Finished                       // Facts; the last event
	Failed                         // Text is one plain sentence; the last event
)

// ActivityState is how far the use of a tool is.
type ActivityState int

const (
	ActivityStarted ActivityState = iota + 1
	ActivityDone
	ActivityFailed
)

// Event is one event of a reply; its kind says which fields count. An activity
// is started and ended under the same title.
type Event struct {
	Kind       EventKind
	Text       string
	On         bool
	Title      string
	State      ActivityState
	QuestionID string
	Choices    []QuestionChoice
	Facts      Facts
}

// QuestionChoice is one answer to a question.
type QuestionChoice struct{ ID, Label string }

// Facts stand under a finished reply. 0 tokens or time means not known.
type Facts struct {
	Engine, Model       string
	TokensIn, TokensOut int
	Took                time.Duration
}

// Conversation is one row of the list.
type Conversation struct {
	ID, Title string
	At        time.Time // of the last message
}

// Past is one message of a conversation that was opened again.
type Past struct {
	FromUser   bool
	At         time.Time
	Text       string
	Files      []File         // of the user
	Activities []PastActivity // of a reply
	Facts      Facts          // of a finished reply
	Failure    string         // of a failed reply: one plain sentence
}

// PastActivity is one use of a tool in an earlier reply.
type PastActivity struct {
	Title string
	State ActivityState
}

// Engine is an engine with its models.
type Engine struct {
	ID, Name string
	Models   []Model
}

// Model is a model with the efforts it knows, the lowest first; none when there
// is nothing to choose.
type Model struct {
	ID, Name string
	Efforts  []string
}

// Choice is an engine with a model and an effort. "" leaves it to the engine.
type Choice struct{ EngineID, ModelID, Effort string }

// Project is the project's name and folder.
type Project struct{ Name, Folder string }

func (n Needs) check() error {
	if n.Send == nil || n.Answer == nil || n.Conversations == nil || n.OpenConversation == nil || n.NewConversation == nil ||
		n.Engines == nil || n.Choose == nil || n.Project == nil || n.WebAddress == nil {
		return errors.New("the terminal window is not connected to the rest of Marshal")
	}
	return nil
}
