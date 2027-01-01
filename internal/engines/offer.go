package engines

import (
	"context"
	"time"
)

// Needs is what this branch gets from outside.
type Needs struct {
	// AdapterFolder is the absolute path of a folder in which Marshal may keep the
	// adapters that it installs. It belongs to the user, not to a project.
	AdapterFolder string
	// Progress gets one line at a time while an adapter is being installed. It
	// can be nil, and it can be called from any goroutine. An empty line is the
	// last one of an opening: nothing is being installed for it any more. For the
	// lines of one opening see Head.OpenTelling.
	Progress func(engine, line string)
}

// SignIn is what is known about the user's sign-in at an engine.
type SignIn string

const (
	SignInUnknown SignIn = "unknown" // the engine has not been opened yet
	SignedIn      SignIn = "signed-in"
	SignedOut     SignIn = "signed-out"
)

// Engine is one engine that Marshal can use.
type Engine struct {
	// Install is available only for a missing engine. Call it on a press, then Check.
	Install func(ctx context.Context, say func(string)) error `json:"-"`

	Name  string // for Order and ModelsOf: "claude", "codex", "antigravity"
	Title string // for the screen: "Claude Code", "Codex", "Antigravity"
	Found bool   // the engine's own program is on this computer
	// Version is that of the engine's own program, such as "2.1.358". It is read from
	// where the program is installed; "" when that does not tell it.
	Version string
	Adapter string // the version of its installed adapter, "built-in", or ""; OpenTelling installs it
	SignIn  SignIn // of the usual account; for the others see Head.Accounts
	// Line is how it stands with the engine, in one plain line for the screen.
	Line string
	// Button is what one click does about it: get the engine, or sign in. nil when
	// nothing is to be done.
	Button *Button
	// SignsIn says that Head.SignIn can start its sign-in by one click. On Linux none can.
	SignsIn bool
	// Leads marks the one engine that a new conversation starts with, when the
	// user chose none.
	Leads bool
	// Doing is what Marshal does at this moment to get the engine ready or to read its
	// models, in one plain line, such as "Installing what Claude Code needs. This can
	// take some minutes."; "" when it does nothing. While it is set, an empty list of
	// Models does not say that the engine offers none.
	Doing string
	// Models is what Head.ModelsOf read last, with the usual model and the usual
	// effort of each. It is empty until then; see Models.Read.
	Models Models
	// Soon are the models by name while Models is not read yet, from the first session on:
	// the engine tells the names at once, but the efforts of a model only when it is set.
	// So a model without Efforts may have some all the same. Usual and UsualEffort are ""
	// where they are not known yet. It is empty again when Models is read. Both are of the
	// usual account; for another one see Head.Known.
	Soon Models
	// Modes are the permission modes reported by a fresh session that can lead,
	// or the known adapter modes before that. Now is empty here.
	Modes Modes
	// Advice says how it is as one that only advises, such as the second of two models.
	Advice Advice
}

// Advice is what is known of an engine before it is opened with Order.Advises.
type Advice struct {
	// Can is false when it has no mode for that, or when nothing but its own word would hold
	// it there. Then it is not offered for it, and opening it so fails with Line.
	// With Codex a tool server of the user's own is not covered, where his settings allow it
	// to change something without a question.
	Can bool
	// Line is why it is not offered, in one plain line; "" when Can.
	Line string
}

// Order says what to open.
type Order struct {
	Engine  string
	Account string // ID of an Account; empty for the usual one
	Folder  string // where the engine works; an absolute path
	Model   string // ID of a Model; empty for the usual one
	Effort  string // ID of an Effort; empty for the usual one
	// Tools are the tool servers that the engine may use. One that is not there
	// does not keep the session from opening; see Head.Notes.
	Tools []ToolServer
	// ToolTitle gives the use of a tool of Tools a title for the screen, such as
	// "Remember: Deployment schedule", or "" to keep the engine's own words. server is the
	// Name of the ToolServer. arguments are JSON; they can be nil, or not whole yet. It can
	// be nil. It is called often and from another goroutine, must return at once and must
	// not call the Head.
	ToolTitle func(server, tool string, arguments []byte) string
	// Env are more variables for the commands that the engine runs, as NAME=value, such
	// as GOCACHE for a folder that it may write to. They count before the user's own. The
	// engine and its tools get them too.
	Env []string
	// Mode is the ID of a Mode, which decides what the engine asks about. Empty
	// leaves the engine in the one that it starts in by the user's own settings; so
	// set it only when the user chose one. The tools of Tools are never asked about.
	Mode string
	// ModesChanged is told when the engine itself changed the mode of the open session
	// or the list, also between two messages; a change by SetMode can come here too. It
	// can be nil. It is called from another
	// goroutine, one call at a time, possibly before OpenTelling has returned.
	ModesChanged func(Modes)
	// Resume goes on with an earlier conversation of the engine, by the ID of
	// Head.EngineID or of a Talk. When the engine does not have it any more, the Failure
	// is Gone; nothing else is opened instead. It belongs to one engine and one account.
	// Copy leaves that conversation as it is and goes on with a copy of it.
	Resume string
	Copy   bool
	// Services leaves the services of the user's Claude account on, such as mail and
	// drive. They cost tokens in every message, so they are off otherwise. The other
	// engines have none.
	Services bool
	// Advises is for a session that must change nothing, such as that of the second of two
	// models. It is opened in the engine's own reading mode and stays there; Mode and Services
	// do not count. A request gets no yes any more, except for the tools of Tools, so give it
	// only tools that look things up. A reply that changes a file all the same is ended with
	// KindFailed. When the engine has no such mode, does not take it, or cannot be held in
	// it, opening fails. See Engine.Advice.
	Advises bool
	// TellStart lets OpenTelling say "Starting Codex…" at once, also when nothing is
	// installed. The engine starts then, until OpenTelling returns.
	TellStart bool
}

// ToolServer is an MCP server over stdio, which the engine starts.
type ToolServer struct {
	Name    string
	Command string   // an absolute path, or the name of a program in PATH
	Args    []string // may be empty
	Env     []string // NAME=value; may be empty
}

// Session is the handle of an open conversation with an engine.
type Session string

// Failure is why something did not work: one sentence for the user, and a button
// where one click helps. nil means that it worked.
type Failure struct {
	// Uncertain means Add got no confirmation. Keep the message for the user
	// to decide whether to send again.
	Uncertain bool
	Text      string
	Button    *Button // nil when no click helps
	// Gone says that the engine does not have the conversation of Order.Resume.
	Gone bool
	// Missing says that the engine's program is not on this computer, so to send the same
	// again does not help: the user gets it, or chooses another engine.
	Missing bool
	// AccountGone says that Order.Account is not on this computer any more. Nothing was
	// opened with another one: the user chooses, for example one of Head.WithRoom.
	AccountGone bool
	Limit       LimitReached
}

// Button opens a page. Where SignIn is set, one click can do more: Head.SignIn with
// that engine and account; then the page is only for when that does not work.
type Button struct {
	Label, Page string
	SignIn      string // name of an engine, or ""
	Account     string // ID of an Account; empty for the usual one
}

// LimitReached says that a limit of the account is used up. Its zero value says that
// this is not the reason. When a reply ends with it, the figures of the account have just
// been asked for again, so Accounts and Limits tell nothing older than the refusal.
type LimitReached struct {
	Reached bool
	Engine  string    // whose limit it is
	Account string    // ID of an Account; empty for the usual one
	Model   bool      // only a model or a group of models is used up, so another model can go on
	Resets  time.Time // when it is free again; zero when the engine does not tell
}

// Message is what the user says.
type Message struct {
	Text  string
	Files []File
	// Context asks for KindContext events in the reply. Who does not know that
	// kind leaves it false.
	Context bool
	// Steps asks for KindTodo, KindRetry and KindQuiet events in the same way.
	Steps bool
	// Waits asks for KindWaits events in the same way. The first one comes at once.
	Waits bool
	// Anew asks for KindAnew events in the same way. Without them such a text stays, and the
	// new one follows it as another paragraph.
	Anew bool
}

// File is an attached file.
type File struct{ Path, Name string }

// Kind tells the events of a reply apart.
type Kind string

const (
	KindText     Kind = "text"
	KindThinking Kind = "thinking"
	KindActivity Kind = "activity"
	KindQuestion Kind = "question"
	KindFinished Kind = "finished"
	KindFailed   Kind = "failed"
	KindContext  Kind = "context" // only when Message.Context asks for it
	KindTodo     Kind = "todo"    // this one and the next two only when Message.Steps asks for them
	KindRetry    Kind = "retry"
	KindQuiet    Kind = "quiet"
	KindWaits    Kind = "waits" // only when Message.Waits asks for it
	KindAnew     Kind = "anew"  // only when Message.Anew asks for it
)

// Event is one step of a reply. The field for its Kind is set; the others are
// empty. The last event is KindFinished or KindFailed.
type Event struct {
	Kind     Kind
	Text     string // KindText: a piece to append, line breaks included
	Thinking Thinking
	Activity Activity
	Question Question
	Finished Finished
	Failed   Failed
	Context  Context
	Todo     []TodoStep // KindTodo: the whole list each time; empty when there is none any more
	Retry    string     // KindRetry: why the engine tries again by itself
	Quiet    Quiet
	// Waits is of KindWaits: what is waited for while the engine says nothing, in one plain
	// line, such as "Waiting for the first word of Codex…". It holds until the next event of
	// another kind than KindContext, and is told again where the silence goes on.
	Waits string
	// Anew is of KindAnew: the end of the text so far, exactly as it was told. The engine has
	// given it up and writes it anew, so it is taken away and the next text stands in its place.
	Anew string
}

// TodoStep is one line of the engine's own list of what there is to do.
type TodoStep struct {
	Text  string
	State State // Waiting, Started or Done
}

// Quiet is a command that runs and has printed nothing For some time, so that it may
// wait for somebody to type something. It is told once for a command.
type Quiet struct {
	Activity string // ID of the Activity
	Title    string
	For      time.Duration
}

// Context is how much of what the engine can keep in mind is used, in tokens. A
// Size of 0 means that it is not known.
type Context struct{ Used, Size int64 }

// Thinking says whether the engine thinks. Text is a piece to append, or empty.
type Thinking struct {
	On   bool
	Text string
}

// State is how far an activity is.
type State string

const (
	Started State = "started"
	Done    State = "done"
	Broken  State = "failed"
	Waiting State = "waiting" // only of a TodoStep
)

// Activity is the use of a tool. Its ID is the same at the start and at the end;
// several can run at once.
type Activity struct {
	// Command is the full command as supplied, including any shell. It may
	// contain secrets. Use Title for display.
	Command string
	// Code is the reported exit code. Nil means the engine gave none.
	Code  *int
	ID    string
	Title string
	State State
	// Took is how long an ended activity ran, without the wait for a yes. 0 means
	// that it is not known; then no time is shown.
	Took time.Duration
	// Output is what an ended command printed: lines without colours, keys hidden, at
	// most the last 64 KB. Cut says that its beginning is missing.
	Output string
	Cut    bool
	// Why is why an activity failed, in one sentence; empty when the engine does not
	// tell.
	Why string
	// Change is what an activity that is done changed in files, also when nobody was asked
	// about it: lines that begin with "- ", "+ " or two spaces, as in the Text of a
	// Question. With several changes the path of its file stands over each.
	Change string
	// Declined is of an activity that is Broken: it did not go wrong, but got a no from the
	// user, from Marshal, or from the mode in which the engine only reads.
	Declined bool
	// Helper marks a helper that the engine gave work to. Of is the ID of the helper
	// that does this, or "" when the engine does it itself or does not tell.
	Helper bool
	Of     string
}

// Question waits for one click. Its text can have several lines, such as the
// change of a file that the user is asked to allow.
type Question struct {
	// About is the activity ID for a permission, empty for other questions.
	About string
	// Withdrawn retires the earlier question with this ID. Only ID is set with it.
	Withdrawn bool
	ID        string
	Text      string
	// Reason is why the engine asks, or what it says that a command does: one line in
	// the engine's own words, so not a fact. Text does not repeat it. Mostly it is empty.
	Reason string
	// Plan is the engine's plan when the question asks for a yes to it, as Markdown with
	// headings and lists; otherwise it is empty. Text has the whole plan too, as plain
	// lines under its first line, so a window shows one of the two.
	// Antigravity's stands in a file of its own and is asked about by Marshal, at the end of
	// the reply: after a yes the same reply goes on, and after a no it ends.
	Plan string
	// Form marks a request for information. Its answers are values, even when
	// labelled Yes or No. Only skipping the question sets Choice.No.
	Form    bool
	Choices []Choice
}

// Choice is one answer to a question.
type Choice struct {
	ID, Label string
	No        bool // it refuses or skips
}

// Finished are the facts of a reply. A count of 0 is not known.
type Finished struct {
	Engine, Model string // for the screen; Model is the one that has answered, never "Default"
	TokensIn      int64  // with what came from the engine's cache
	TokensOut     int64
	Duration      time.Duration
}

// Failed is one sentence for the user.
type Failed struct {
	Text    string
	Stopped bool    // the user ended the reply; nothing went wrong
	Button  *Button // nil when no click helps

	Engine, Model string // as in Finished; empty when no session was there
	TokensIn      int64  // until it ended, as in Finished
	TokensOut     int64
	Duration      time.Duration
	Limit         LimitReached
}

// Models is what an engine lets the user choose.
type Models struct {
	List  []Model
	Usual string // ID of the one that is used when the user chooses none
	// Read says that the engine has told its list. Only then an empty List means that it
	// offers no choice.
	Read bool
}

// Model is one model. Name is what its adapter calls it.
type Model struct {
	ID, Name, About string
	// Runs is the name of the model that does the work when this one is chosen: "Opus
	// 5.6" for Claude Code's "Default (recommended)". For every other one it is Name.
	Runs        string
	Efforts     []Effort // empty when it has no levels
	UsualEffort string
}

// Modes are the permission modes of an engine, in its own words and order.
type Modes struct {
	List  []Mode
	Usual string // ID of the one that a new session starts in when none is chosen
	Now   string // ID of the one that an open session is in
	// Told says that the engine told this itself. Until then the list is the one in
	// its adapter's source, and the user's own settings can name another Usual.
	Told bool
}

// Mode is one permission mode. About can be empty.
type Mode struct{ ID, Name, About string }

// Effort is a level of thinking.
type Effort struct{ ID, Name string }
