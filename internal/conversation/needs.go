package conversation

import (
	"cmp"
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation/history"
	"github.com/Zen1th53/marshal/internal/conversation/limit"
	"github.com/Zen1th53/marshal/internal/conversation/replay"
	"github.com/Zen1th53/marshal/internal/conversation/session"
	"github.com/Zen1th53/marshal/internal/conversation/watch"
)

// Replay is the permission for one engine. Missing permission withholds history.
type Replay = replay.Policy

func (h *Head) replay(engine string) Replay {
	if h.needs.ReplayFor != nil {
		p := h.needs.ReplayFor(engine)
		if p.Allow != nil && p.Revision != "" {
			return p
		}
	}
	return Replay{}
}

// Needs is what this branch needs from outside. Every function must be set,
// except those that say what happens without them.
type Needs struct {
	// TreeProtocol returns the tree rules for the lead’s own changes. Return
	// an empty string or leave it nil when the project is not held to a tree.
	TreeProtocol func() string
	// ReplayFor returns fresh permission for each recipient, including the adviser. It is
	// also asked each time a window opens a conversation, so it has to be quick, and it may
	// not call this head.
	ReplayFor func(engine string) Replay
	// Previous optionally selects earlier project turns for either voice.
	// Keep turn IDs and omit titles. Supply these separately from KnownFor.
	Previous func(conversation, engine string) []Said
	Engine   Engine
	Store    Store

	// Start is what a new conversation starts with, where the message leaves it
	// open. It is asked with each message. It may be nil: then only the message and the
	// last turn count.
	Start func() EngineChoice
	// DefaultAccount resolves the settings choice to the account ID that OpenTelling
	// must use. It may be nil for engines without account selection.
	DefaultAccount func(engine string) string
	// StartMode is the id of the permission mode a conversation starts in with an
	// engine, where the message leaves it open; "" for the engine's own start
	// mode. It is asked for a new conversation, and when a conversation goes over
	// to another engine. After an error, a sentence the user can read, the message
	// is saved but not sent, and the next one asks again. It may be nil: then it is the engine's own start mode.
	StartMode func(engine string) (mode string, err error)
	// TitlesFor names the engine and model for one account until the engine names
	// itself. It is asked on every turn. A nil function or empty name leaves the id.
	TitlesFor func(engine, account, model string) (engineTitle, modelTitle string)
	// UsualEffort is the id of the effort that the windows show for a model when none was
	// chosen, by the ids of the engine and the model; "" when the model has none or it is not
	// known. A message, a choice or a second model that names a model without an effort gets
	// it, so that the engine does what the screen says. It is asked in every turn and while
	// the user chooses, so it has to be quick, and it may not call this head. It may be nil:
	// then the effort stays open.
	UsualEffort func(engine, model string) string
	// With AllowText set, both introductions must already be filtered by memory.
	// KnownFor is a text about the project, such as what is remembered of it, that every new
	// engine session is told before the first message; "" for nothing. It is for one
	// conversation and the engine whose session is told, so that it can leave out this
	// conversation, which the session is told anyway, and what this engine may not know. It
	// may be nil.
	KnownFor func(conversation, engine string) string
	// KnownForSecond is KnownFor for the second of two models. It has none of the tools with
	// which the lead keeps memories or orders work, so the text should name none of them. It
	// may be nil.
	KnownForSecond func(conversation, engine string) string
	// Work is a text about what goes on in the project now, in plain sentences:
	// plans, builds, reviews and merges with their state, and what waits for the
	// user. The engine is told it with the next message whenever it has changed;
	// "" is nothing. It is asked before every message, so it has to be quick, and
	// it should hold no running clock. It may be nil.
	Work func() string
	// Outcome is what was done in a turn that still runs, as far as it is known outside. It is
	// asked when the lead has come to an end and an adviser can look at the result. It may be
	// nil: then only the steps that changed a file count.
	Outcome func(conversation, turn string) Outcome
	// Advised gets every exchange of the lead and its adviser once, when it is over, and
	// every answer of the adviser alone. An error is one plain sentence for the user, and
	// then the words go to nobody but the user, not now and not later. The words are not yet
	// passed on when it is called, and a Stop can still keep them back. It may be nil.
	Advised func(Exchange) error
	// Alone reports whether a message goes to the lead without its adviser, such as one that
	// begins the plan of a tree. It is asked for each message that would go to both, and it
	// may not call this head. It may be nil: then none does.
	Alone func(Message) bool
	// TakeOver offers alternatives when a limit is reached or the engine or account
	// is gone. It can include other accounts of the same engine. It may be nil.
	TakeOver func(engine, account string) []OtherEngine
	// Tell gets a plain sentence for the user that belongs to no turn, such as
	// that old conversations were removed. It may be nil: then none are removed.
	Tell func(sentence string)
}

// Outcome is what the lead did in a turn. Work of a worker that still runs is not in it, only
// the order.
type Outcome struct {
	Look    bool     // there is something to look at, such as a changed folder
	Unseen  bool     // the folder could not be compared, so that Changes is empty says nothing
	Changes string   // what changed in the folder, with the list of the files first; "" when it is not known
	Orders  []string // the title and the task of each piece of work that the lead gave to workers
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
	Engine string
	Model  string // empty is the engine's own default
	Effort string // empty is the engine's own default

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
	// ReplayRevision accompanies Resume only. The root checks it against
	// current permission at dispatch under the same lock as Forget.
	ReplayRevision string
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
	// ReplayRevision is checked by the root at dispatch as for Resume.
	// It is never included in text sent to an engine.
	ReplayRevision string
	Text           string
	Files          []File
}

// Failure is an error of OpenTelling that one click can repair. Text is
// one plain sentence.
type Failure struct {
	Text   string
	Button *Button
	SignIn *SignIn // set when a sign-in helps, as in Event
	Limit  *Limit  // set when a usage limit is reached, as in Event
	// Missing says that the engine is not on this computer. The user is then asked, inside
	// the same turn, which other one of Needs.TakeOver is to answer.
	Missing bool
	// AccountGone asks for a replacement, including another account of this engine.
	AccountGone bool
}

func (f *Failure) Error() string { return f.Text }

// Engine reaches an engine. The text of an error from OpenTelling and of a Failed
// event is shown to the user, so it is one plain sentence. The error may be a
// *Failure.
type Engine struct {
	// OpenTelling opens a session in the project's folder. The context lives as long as the
	// session. It says plain lines while it takes long, for example during an installation;
	// they become Progress events. say never waits, and it can be called from any goroutine.
	OpenTelling func(ctx context.Context, c EngineChoice, say func(line string)) (Session, error)
	// Alive reports whether an open session still takes messages. It is asked
	// before a session is used again, and a dead one is closed and replaced.
	// Without it every session counts as alive until two turns in a row failed.
	Alive func(Session) bool
	// ProcessAlive checks the engine process during a reply. It must be safe
	// alongside Send and Close. Leave nil when process state is unavailable.
	ProcessAlive func(Session) bool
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
	// is asked when the user chooses, so it has to be quick. It may be nil: then no second
	// model answers.
	Reads func(engine string) Reading
	// Send starts one turn. The stream ends with one Finished or Failed and is
	// then closed, also after Cancel and when the context is cancelled.
	Send func(context.Context, Session, EngineMessage) <-chan Event
	// Add adds a message to the running turn, for engines that take one in between.
	// It is called from another goroutine while Send runs. Return ErrUnconfirmed
	// if delivery is uncertain. That, cancellation and a timeout hold the message
	// for a click. Any other error means the engine did not get the message and
	// it can go out next. Without Add every message waits for its own turn.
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

// titles are Needs.TitlesFor, or the ids.
func (h *Head) titles(engine, account, model string) (string, string) {
	engineTitle, modelTitle := "", ""
	if engine != "" && h.needs.TitlesFor != nil {
		engineTitle, modelTitle = h.needs.TitlesFor(engine, account, model)
	}
	return cmp.Or(engineTitle, engine), cmp.Or(modelTitle, model)
}

// Connect gives the head what it needs. It is called once, before anything else.
func (h *Head) Connect(n Needs) {
	h.needs = n
	h.running, h.left = map[string]*running{}, map[string][]leftBehind{}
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
					Engine: c.Engine, Account: c.Account, Model: c.Model, Effort: c.Effort,
					PermissionMode: mode, Conversation: conversation, Resume: from.Session, ResumeCopy: from.Copy, Advises: advises,
				}
				if from.Session != "" {
					if h.replay(c.Engine).Revision != c.Revision {
						return nil, errHeld
					}
					choice.ReplayRevision = c.Revision
				}
				return n.Engine.OpenTelling(ctx, choice, say)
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
	h.room = cmp.Or(h.room, usualRoom)
	h.spare, h.look = cmp.Or(h.spare, limit.Spare), cmp.Or(h.look, 5*time.Second)
	h.within = within{cmp.Or(h.within.guidance, 3*time.Minute), cmp.Or(h.within.answer, 2*time.Minute), cmp.Or(h.within.look, 5*time.Minute)}
	h.patience, h.every = cmp.Or(h.patience, 20*time.Second), cmp.Or(h.every, 2*time.Second)
	h.grace = cmp.Or(h.grace, 2*time.Second)
}
