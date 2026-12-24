package conversation

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/history"
	"github.com/Zen1th53/marshal/internal/conversation/session"
	"github.com/Zen1th53/marshal/internal/conversation/watch"
)

// Needs is what this branch needs from outside. Every function must be set,
// except those that say what happens without them.
type Needs struct {
	Engine Engine
	Store  Store

	// Start is what a new conversation starts with, where the message leaves it
	// open. FileChanges of it also counts for existing conversations, so that a
	// changed setting takes effect with the next message. It is asked for each
	// message that leaves something open. It may be nil: then only the message and
	// the last turn count.
	Start func() EngineChoice
	// StartMode is the id of the permission mode a conversation starts in with an
	// engine, where the message leaves it open; "" for the engine's own start
	// mode. It is asked for a new conversation, and when a conversation goes over
	// to another engine. After an error, a sentence the user can read, the message
	// is saved but not sent, and the next one asks again. It may be nil: then it is the engine's own start mode.
	StartMode func(engine string) (mode string, err error)
	// Known is a text about the project, such as what is remembered of it, that
	// every new engine session is told before the first message; "" for nothing.
	// It may be nil.
	Known func() string
}

// Session is an open engine session. This branch only hands it back.
type Session any

// EngineChoice is what a session is opened with. Another choice in the same
// conversation opens another session, except for another PermissionMode when
// Engine.SetMode is set.
type EngineChoice struct {
	Engine      string
	Model       string      // empty is the engine's own default
	Effort      string      // empty is the engine's own default
	FileChanges FileChanges // never empty when a session is opened; replaced by PermissionMode

	// PermissionMode is the id of one of the engine's own permission modes. Empty
	// is the one the engine starts in. Needs.Start leaves it empty, see StartMode.
	PermissionMode string

	// Conversation is the one the session is opened for. Needs.Start leaves it empty.
	Conversation string
}

// EngineMessage is what an engine receives.
type EngineMessage struct {
	Text  string
	Files []File
}

// Failure is an error of Open or OpenTelling that one click can repair. Text is
// one plain sentence.
type Failure struct {
	Text   string
	Button *Button
}

func (f *Failure) Error() string { return f.Text }

// Engine reaches an engine. The text of an error from Open and of a Failed
// event is shown to the user, so it is one plain sentence. The error may be a
// *Failure.
type Engine struct {
	// Open opens a session in the project's folder. The context lives as long as
	// the session.
	Open func(context.Context, EngineChoice) (Session, error)
	// OpenTelling is Open, and says plain lines while it takes long, for example
	// during an installation. They become Progress events. say never waits, and
	// it can be called from any goroutine. When OpenTelling is set, Open is not
	// used.
	OpenTelling func(ctx context.Context, c EngineChoice, say func(line string)) (Session, error)
	// Alive reports whether an open session still takes messages. It is asked
	// before a session is used again, and a dead one is closed and replaced.
	// Without it every session counts as alive until two turns in a row failed.
	Alive func(Session) bool
	// Notes are plain sentences about a session that has just been opened, such as
	// a tool that is not available. They become Note events and stay with the
	// turn. It may be nil.
	Notes func(Session) []string
	// SetMode puts an open session into another of the engine's permission modes.
	// It is called between two turns, never during one, and ends when the context
	// does. After an error the message is not sent, and the text of the error,
	// which may be a *Failure, is shown to the user. It may be nil: then another
	// mode opens another session.
	SetMode func(ctx context.Context, s Session, mode string) error
	// Send starts one turn. The stream ends with one Finished or Failed and is
	// then closed, also after Cancel and when the context is cancelled.
	Send func(context.Context, Session, EngineMessage) <-chan Event
	// Answer passes the chosen choice of a question down. A No is an answer like
	// any other: the turn goes on, and ends with Finished.
	Answer func(s Session, question, choice string) error
	// Cancel asks the engine to end the running turn.
	Cancel func(Session) error
	// Close ends the session and everything it started.
	Close func(Session)
}

// Record is what the store keeps for this branch. Data is only for this branch.
// Kind and Key hold only the characters a-z, 0-9, "-" and ".".
type Record struct {
	Kind string
	Key  string
	Time time.Time
	Data []byte
}

// Store keeps records of the open project.
type Store struct {
	Save   func(Record) error // replaces a record with the same kind and key
	Load   func(kind, key string) (r Record, found bool, err error)
	List   func(kind string) ([]Record, error) // with Data, in any order
	Delete func(kind, key string) error        // no error when it is not there
}

// Connect gives the head what it needs. It is called once, before anything else.
func (h *Head) Connect(n Needs) {
	h.needs = n
	h.running = map[string]*running{}
	h.board = watch.New[Question]()
	var setMode func(context.Context, any, string) error
	if n.Engine.SetMode != nil {
		setMode = func(ctx context.Context, handle any, mode string) error { return n.Engine.SetMode(ctx, handle, mode) }
	}
	h.sessions = session.New(session.Engine{
		SetMode: setMode,
		Open: func(ctx context.Context, conversation string, c session.Choice, mode string, say func(string)) (any, error) {
			choice := EngineChoice{
				Engine: c.Engine, Model: c.Model, Effort: c.Effort, FileChanges: FileChanges(c.FileChanges),
				PermissionMode: mode, Conversation: conversation,
			}
			if n.Engine.OpenTelling != nil {
				return n.Engine.OpenTelling(ctx, choice, say)
			}
			return n.Engine.Open(ctx, choice)
		},
		Alive: func(handle any) bool { return n.Engine.Alive == nil || n.Engine.Alive(handle) },
		Close: func(handle any) { n.Engine.Close(handle) },
	})
	h.book = history.New(history.Store{
		Save: func(r history.Record) error { return n.Store.Save(Record(r)) },
		Load: func(kind, key string) (history.Record, bool, error) {
			r, found, err := n.Store.Load(kind, key)
			return history.Record(r), found, err
		},
		List: func(kind string) ([]history.Record, error) {
			records, err := n.Store.List(kind)
			all := make([]history.Record, len(records))
			for i, r := range records {
				all[i] = history.Record(r)
			}
			return all, err
		},
		Delete: n.Store.Delete,
	}, spokenText)
}
