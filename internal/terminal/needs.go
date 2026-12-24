package terminal

import (
	"context"
	"errors"
	"time"
)

// Needs is everything the window needs from outside. All of it is called away
// from the painting, so it may take its time. What may be nil says so. An error
// is never shown as it is: the window says in its own words what failed.
type Needs struct {
	// Send gives a message to the conversation that it names and returns the reply
	// as a stream: any events, then exactly one Finished or Failed, then the
	// sender closes the channel. Cancelling ctx stops the turn; the window reads
	// on until the channel is closed.
	Send func(ctx context.Context, m Message) <-chan Event
	// AnswerIn gives the chosen choice of a question of a conversation back.
	AnswerIn func(ctx context.Context, conversationID, questionID, choiceID string) error
	// Answer does the same without the conversation. It is used only while
	// AnswerIn is nil; one of the two is needed.
	Answer func(ctx context.Context, questionID, choiceID string) error
	// Press passes on the click on the button of a failure and returns one plain
	// sentence to show, "" for none. While it is nil no such button is shown.
	Press func(ctx context.Context, b Button) string

	// Conversations lists the newest first; find is "" for all of them.
	Conversations func(ctx context.Context, find string) ([]Conversation, error)
	// OpenConversation returns what was said in a conversation. The messages after
	// it name that conversation.
	OpenConversation func(ctx context.Context, id string) ([]Past, error)
	// NewConversation makes the next message begin a new conversation. It can be
	// nil, since the message says so itself.
	NewConversation func(ctx context.Context) error

	// Engines returns the engines to choose from and the choice to begin with,
	// which can be empty: then it is the first engine with what is usual there.
	// Once the user has chosen here, only that counts.
	Engines func(ctx context.Context) ([]Engine, Choice, error)
	// Choose tells which engine, model and effort the user has chosen. It can be
	// nil, since every message says it itself.
	Choose func(ctx context.Context, c Choice) error

	// Project returns the project that is open.
	Project func(ctx context.Context) Project
	// WebAddress returns the address of the Web window, "" when there is none. It
	// is asked until there is one, and again at every click on "Open in browser".
	WebAddress func(ctx context.Context) string
	// OpenBrowser passes on the click on "Open in browser". When it is nil or
	// fails, the window shows the address instead.
	OpenBrowser func(ctx context.Context, address string) error
}

// Message is what the user sends and where it goes.
type Message struct {
	Text  string
	Files []File

	Conversation  string // "" begins a new one
	Engine        string // ID of the engine on the screen; "" while none is known
	Model, Effort string // IDs the user has chosen; "" is what is usual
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
	Failed                         // Text is one plain sentence, and Button can be set; the last event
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
	Kind         EventKind
	Conversation string // the one it belongs to, on every event; the next message goes there
	Text         string
	On           bool
	Title        string
	State        ActivityState
	QuestionID   string
	Choices      []QuestionChoice
	Facts        Facts
	Button       *Button // nil when no click helps
}

// Button is the one thing to click under a failure. Does says what the click
// does, in the words of whoever carries it out: the window neither reads nor
// shows it, it gives the button back through Needs.Press.
type Button struct{ Title, Does string }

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
	Stopped    bool           // the user stopped this reply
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
	Usual    string // ID of the model that is used when none is chosen; "" when not known
}

// Model is a model with the efforts it knows, the lowest first; none when there
// is nothing to choose.
type Model struct {
	ID, Name    string
	Levels      []Effort
	UsualEffort string   // ID of the one that is used when none is chosen; "" when not known
	Efforts     []string // efforts without names; used only while Levels is empty
}

// Effort is an effort. The Name is shown, the ID goes with the messages.
type Effort struct{ ID, Name string }

// Choice is an engine with a model and an effort, by their IDs. "" leaves it to
// the engine.
type Choice struct{ EngineID, ModelID, Effort string }

// Project is the project's name and folder.
type Project struct{ Name, Folder string }

func (n Needs) check() error {
	if n.Send == nil || n.Answer == nil && n.AnswerIn == nil || n.Conversations == nil || n.OpenConversation == nil ||
		n.Engines == nil || n.Project == nil || n.WebAddress == nil {
		return errors.New("the terminal window is not connected to the rest of Marshal")
	}
	return nil
}
