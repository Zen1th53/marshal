package conversation

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/history"
	"github.com/Zen1th53/marshal/internal/conversation/session"
)

// Needs is what this branch needs from outside. Every function must be set.
type Needs struct {
	Engine Engine
	Store  Store
}

// Session is an open engine session. This branch only hands it back.
type Session any

// EngineChoice is the engine the user chose.
type EngineChoice struct {
	Engine string
	Model  string
	Effort string
}

// EngineMessage is what an engine receives.
type EngineMessage struct {
	Text  string
	Files []File
}

// Engine reaches an engine. The text of an error from Open and of a Failed
// event is shown to the user, so it is one plain sentence.
type Engine struct {
	// Open opens a session in the project's folder. The context lives as long as
	// the session.
	Open func(context.Context, EngineChoice) (Session, error)
	// Send starts one turn. The stream ends with one Finished or Failed and is
	// then closed, also after Cancel and when the context is cancelled.
	Send func(context.Context, Session, EngineMessage) <-chan Event
	// Answer passes the chosen choice of a question down.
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
	h.sessions = session.New(session.Engine{
		Open: func(ctx context.Context, c session.Choice) (any, error) {
			return n.Engine.Open(ctx, EngineChoice(c))
		},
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
