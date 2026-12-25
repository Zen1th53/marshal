package conversation

import (
	"cmp"
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/history"
	"github.com/Zen1th53/marshal/internal/conversation/limit"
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
	// Titles are the names of an engine and one of its models for the screen, by their
	// ids. They stand in Facts until the engine names itself, also when it never does.
	// It is asked in every turn, so it has to be quick; "" leaves the id. It may be
	// nil: then it is the ids.
	Titles func(engine, model string) (engineTitle, modelTitle string)
	// UsualEffort is the id of the effort that the windows show for a model when none was
	// chosen, by the ids of the engine and the model; "" when the model has none or it is not
	// known. A message, a choice or a second model that names a model without an effort gets
	// it, so that the engine does what the screen says. It is asked in every turn and while
	// the user chooses, so it has to be quick, and it may not call this head. It may be nil:
	// then the effort stays open.
	UsualEffort func(engine, model string) string
	// Known is a text about the project, such as what is remembered of it, that
	// every new engine session is told before the first message; "" for nothing.
	// It may be nil.
	Known func() string
	// KnownFor is Known for one conversation and the engine whose session is told,
	// so that the text can leave out this conversation, which the session is told
	// anyway, and what this engine may not know. With it Known is not used. It may
	// be nil.
	KnownFor func(conversation, engine string) string
	// KnownForSecond is KnownFor for the second of two models. It has none of the tools with
	// which the lead keeps memories or orders work, so the text should name none of them. It
	// may be nil: then it is told KnownFor or Known, and that those tools are not its own.
	KnownForSecond func(conversation, engine string) string
	// Work is a text about what goes on in the project now, in plain sentences:
	// plans, builds, reviews and merges with their state, and what waits for the
	// user. The engine is told it with the next message whenever it has changed;
	// "" is nothing. It is asked before every message, so it has to be quick, and
	// it should hold no running clock. It may be nil.
	Work func() string
	// OtherEngines are the engines that could go on when a limit of the given one
	// is reached. It may be nil: then none is offered.
	OtherEngines func(engine string) []OtherEngine
	// TakeOver is OtherEngines for one account of the engine, as in
	// EngineChoice.Account, and can also offer other accounts of the same engine.
	// With it OtherEngines is not used. It may be nil.
	TakeOver func(engine, account string) []OtherEngine
	// Tell gets a plain sentence for the user that belongs to no turn, such as
	// that old conversations were removed. It may be nil: then none are removed.
	Tell func(sentence string)
	// Room is how many bytes the saved conversations of the project may take. 0 is
	// 256 MiB, and less than 0 is no limit. Near it the oldest conversations lose
	// all but their last turn.
	Room int64
}

// OtherEngine is an engine that is offered to the user.
type OtherEngine struct {
	ID    string // as in Message.Engine
	Title string // for the screen; with Account it names the account too

	// Account is the one to go on with, as in Message.Account, also when it is empty.
	Account string
}

// Session is an open engine session. This branch only hands it back.
type Session any

// EngineChoice is what a session is opened with. Another choice in the same
// conversation opens another session, except for another PermissionMode when
// Engine.SetMode is set, and another Model or Effort when Engine.SetModel is.
type EngineChoice struct {
	Engine      string
	Model       string      // empty is the engine's own default
	Effort      string      // empty is the engine's own default
	FileChanges FileChanges // never empty when a session is opened; replaced by PermissionMode

	// PermissionMode is the id of one of the engine's own permission modes. Empty
	// is the one the engine starts in. Needs.Start leaves it empty, see StartMode.
	PermissionMode string

	// Account is the id of the engine's account that the user chose for this
	// conversation when a limit was reached. Empty is the one that
	// Marshal uses with the engine everywhere.
	Account string

	// Conversation is the one the session is opened for. Needs.Start leaves it empty.
	Conversation string

	// Resume is what Key said of the session in which this conversation went on
	// last with this engine, or empty. The engine may open that one again, also
	// with another model; Resumed then says so. Needs.Start leaves it empty.
	// Another account of the engine never gets it.
	Resume string
	// ResumeCopy says that Resume is a session the user had with the engine itself, see
	// Message.Origin. It has to stay as it is, so the engine goes on with a copy of it.
	// Resumed then says whether the copy knows what was said there. When it does not, the
	// first message of the conversation is not sent.
	ResumeCopy bool

	// Advises says that the session is for the second of two models, which must change
	// nothing. It gets no tool of Marshal that orders work or changes anything, and its
	// mode is never told to ModeMoved. A second session of the same conversation can be
	// open meanwhile: the one of the lead. Needs.Start leaves it empty.
	Advises bool
}

// Mode is one of an engine's permission modes, in the engine's own words.
type Mode struct {
	ID    string
	Name  string
	About string // its description; may be empty
}

// Modes are the permission modes of an open session, and the one that it is in.
type Modes struct {
	List []Mode
	Now  string // the id
}

// Reading is what an engine can promise as the second of two models.
type Reading struct {
	// Modes are its permission modes, as an open session tells them; empty when they are
	// not known yet. The session is opened in the one that only reads and plans.
	Modes []Mode
	// Holds says that in that mode the engine cannot change anything, also not without
	// asking, because something other than the model's own word prevents it. Without it the
	// engine is refused as the second.
	Holds bool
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
	SignIn *SignIn // set when a sign-in helps, as in Event
	Limit  *Limit  // set when a usage limit is reached, as in Event
	// Missing says that the engine is not on this computer. The user is then asked, inside
	// the same turn, which other one of Needs.TakeOver is to answer.
	Missing bool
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
	// SetModel sets an open session to another model and effort without a new session, by
	// their ids; an empty effort is the engine's own for that model. It is never called while
	// a turn runs in the session, and ends when the context does. After an error, which nobody
	// is told, the session is closed and another one is opened. It may be nil: then every other
	// model and effort opens another session.
	SetModel func(ctx context.Context, s Session, model, effort string) error
	// Chosen tells the ids of the model and the effort that an open session is set to, also
	// where the choice left them to the engine; "" is not known. It may be nil: then a
	// message that names what an earlier one left open opens another session.
	Chosen func(Session) (model, effort string)
	// Modes tells the permission modes of an open session. The second of two models is put
	// into the one that only reads and plans, and gets no message when the engine names
	// none or is not in it. It may be nil: then no second model answers.
	Modes func(Session) Modes
	// Reads tells what holds of an engine as the second of two models, without a session. It
	// is asked when the user chooses, so it has to be quick. It may be nil: then the session
	// is opened in the engine's own start mode and put into the one that only reads
	// afterwards, and Head.Advising is never sure.
	Reads func(engine string) Reading
	// Send starts one turn. The stream ends with one Finished or Failed and is
	// then closed, also after Cancel and when the context is cancelled.
	Send func(context.Context, Session, EngineMessage) <-chan Event
	// Add adds a message to the running turn, for engines that take one in between.
	// It is called from another goroutine while Send runs. An error that comes
	// before the context ends means that the engine surely did not get it; the
	// message is then sent in its turn. After the end nobody knows, and it is sent
	// only after a click. It may be nil: then every message waits for
	// the end of the turn.
	Add func(context.Context, Session, EngineMessage) error
	// Key is the engine's own name of a session, by which it can open the session
	// again after a restart, or "". It is asked after each turn. It may be nil.
	Key func(Session) string
	// Resumed reports whether a session that was opened with EngineChoice.Resume
	// still knows what was said in it. Otherwise it is told the earlier turns. It
	// may be nil: then no session does.
	Resumed func(Session) bool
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

// titles are Needs.Titles, or the ids.
func (h *Head) titles(engine, model string) (string, string) {
	if h.needs.Titles == nil || engine == "" {
		return engine, model
	}
	engineTitle, modelTitle := h.needs.Titles(engine, model)
	return cmp.Or(engineTitle, engine), cmp.Or(modelTitle, model)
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
	var setModel func(context.Context, any, string, string) error
	if n.Engine.SetModel != nil {
		setModel = func(ctx context.Context, handle any, model, effort string) error {
			return n.Engine.SetModel(ctx, handle, model, effort)
		}
	}
	var chosen func(any) (string, string)
	if n.Engine.Chosen != nil {
		chosen = func(handle any) (string, string) { return n.Engine.Chosen(handle) }
	}
	keeper := func(advises bool) *session.Keeper {
		return session.New(session.Engine{
			SetMode:  setMode,
			SetModel: setModel,
			Starting: h.startingLine,
			Open: func(ctx context.Context, conversation string, c session.Choice, mode string, from session.Resume, say func(string)) (any, error) {
				choice := EngineChoice{
					Engine: c.Engine, Account: c.Account, Model: c.Model, Effort: c.Effort, FileChanges: FileChanges(c.FileChanges),
					PermissionMode: mode, Conversation: conversation, Resume: from.Session, ResumeCopy: from.Copy, Advises: advises,
				}
				if n.Engine.OpenTelling != nil {
					return n.Engine.OpenTelling(ctx, choice, say)
				}
				return n.Engine.Open(ctx, choice)
			},
			Chosen: chosen,
			Alive:  func(handle any) bool { return n.Engine.Alive == nil || n.Engine.Alive(handle) },
			Close:  func(handle any) { n.Engine.Close(handle) },
		})
	}
	h.sessions, h.seconds = keeper(false), keeper(true)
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
	h.line = h.newLine(n.Store)
	h.spare, h.look = cmp.Or(h.spare, limit.Spare), cmp.Or(h.look, 5*time.Second)
	h.patience, h.every = cmp.Or(h.patience, 20*time.Second), cmp.Or(h.every, 2*time.Second)
}
