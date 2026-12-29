package conversation

import (
	"context"
	"time"

	"github.com/Zen1th53/marshal/internal/web/sections/conversation/pair"
)

// Needs is what the Web window needs from outside. Every function must be set,
// except those that say what happens without them.
// The text of an error and of a failed event is shown to the user as it is, so
// it is one plain sentence.
type Needs struct {
	// Send takes the user's message and returns the reply. The sender closes the
	// channel after the last event. Cancelling the context stops the reply.
	Send func(context.Context, Message) <-chan Event
	// Answer passes on the choice the user pressed.
	Answer func(conversation, question, choice string) error
	// Stop ends the running reply.
	Stop func(conversation string)
	// StopTurn, when connected, compares the saved turn ID before cancelling.
	StopTurn func(conversation, turn string) error

	// Conversations lists what is kept, last used first.
	Conversations func() ([]Summary, error)
	// Open reads one conversation with its turns, oldest first.
	Open func(conversation string) ([]Turn, error)
	// Search lists the conversations a text stands in. It gives up when ctx ends: the
	// user has written other words, or has closed the list.
	Search func(ctx context.Context, text string) ([]Found, error)
	Rename func(conversation, title string) error
	// Delete ends a running reply of the conversation as well.
	Delete func(conversation string) error

	// Engines lists the engines that can lead a conversation, with their models. It
	// may answer at once with what is known: while an engine has no Models it is asked
	// again, every second as long as one of them has Coming.
	Engines func(context.Context) ([]Engine, error)
	// Project tells what the frame shows of the open project. It is asked again
	// after every reply.
	Project func() (Project, error)
	// Uploads names a private project directory and all upload paths still in use.
	// Called on opening and again before cleanup of inactive folders.
	// A nil list skips cleanup. An initial error disables uploads.
	Uploads func() (directory string, referenced []string, err error)

	// Start tells what a new conversation starts with. An empty value leaves it
	// to the first engine, or to the engine's own default. It is asked for every
	// new conversation and answers at once. Nil is like three empty values.
	Start func() (engine, model, effort string)
	// StartModes tells the permission mode a new conversation starts with, by the ID
	// of the engine. An engine that is not in it starts in its own start mode. It is
	// asked together with Start and answers at once. Nil: none was chosen.
	StartModes func() map[string]string
	// Remarked names conversations with newly saved lines.
	Remarked func(context.Context) <-chan string

	// Follow gives the running reply of a conversation from its beginning, and
	// then as it goes on. It is false when none runs. The end of the context ends
	// the following and not the reply. Nil: a reply that another window started is
	// shown as far as it was kept.
	Follow func(ctx context.Context, conversation string) (<-chan Event, bool)
	// News are sentences of Marshal that belong to no reply, until ctx ends. They stand
	// over the conversation until the user closes them. One that stands there already is not
	// shown twice. Nil: none come.
	News func(ctx context.Context) <-chan string
	// Told are sentences like News that can have lines under them and a button, and that
	// can be changed or taken back: those there are when ctx begins, and each new one until
	// it ends. Every one stands by itself until the user closes it. That it was closed is not
	// kept: what is to be told once in a project is not given again after a start. Nil: none
	// come.
	Told func(ctx context.Context) <-chan Notice
	// PutAway tells the ID of a Notice that the user has closed here, so that it goes from
	// the other windows too. It answers at once. Nil: it stays there.
	PutAway func(id string)
	// ModesMoved tells, until ctx ends, when an engine has put a conversation into
	// another of its permission modes while no reply ran. The next message then goes
	// out with that one, unless the user has picked one. Nil: it is not known here,
	// and the next message sets the old mode again. The mode of a second model is not
	// told here.
	ModesMoved func(ctx context.Context) <-chan ModeMoved
	// Waiting are the conversations of this project in which a question waits, in
	// whatever window it was asked. It is asked every five seconds and answers at
	// once. Nil: only questions of replies that this window follows are told.
	Waiting func() ([]Waiting, error)

	// Files finds files of the project by a piece of their path, the best ones
	// first; an empty text gives any. more says that there are others. Nil: the
	// message box offers none.
	Files func(ctx context.Context, text string) (paths []string, more bool, err error)
	// AnswerWith is Answer with words of the user, such as why they said No. Nil: a
	// question is answered without words.
	AnswerWith func(conversation, question, choice, words string) error
	// Pin keeps a conversation at the top of the list, or no longer. Nil: it is not
	// offered.
	Pin func(conversation string, on bool) error
	// Queue holds the messages that wait where every window sees them. It has to be set,
	// and Follow too: what goes out is seen through it.
	Queue *Queue
	// SendAgain sends the message of a turn that has CutOff once more, with two models
	// only to those whose reply was cut off, and Leave
	// lets it be. Nil: nothing is offered for such a turn.
	SendAgain func(conversation, turn string) error
	Leave     func(conversation, turn string) error
	// CutOffs are all conversations whose last turn has CutOff, so that the first page can
	// name them. It is asked once, at the start, together with SendAgain and Leave. Nil:
	// such a turn is told only in its own conversation.
	CutOffs func() ([]CutOff, error)
	// Copy makes a new conversation with everything that was said in another one or,
	// with the ID of a kept turn, with what was said before that turn. The other one
	// stays as it is. Nil: neither is offered.
	Copy func(conversation, before string) (Copied, error)
	// GoesOn tells that of a kept conversation when it is opened; false when it is not
	// known. Nil: the last turn says it, and in one without a turn nothing does.
	GoesOn func(conversation string) (GoesOn, bool)
	// Elsewhere looks for the talks that the user had with the engines themselves in
	// this folder, the newest first, with a sentence for each thing that is missing.
	// It is asked only on a press and can take a while. Nil: it is not offered.
	Elsewhere func(ctx context.Context) (talks []Talk, notes []string, err error)
	// GetReady tells what the next message of the open conversation will go out with, so
	// that its engine can be opened before it is sent: when a conversation is opened or a
	// new one begun, and as soon as another model, effort, permission mode or second model
	// is chosen. It is not told at the start, or when the usual one changes: then nobody
	// has chosen here, and the usual one is to be ready. It is a Message without words; an empty Conversation is
	// the next new one. The last one counts and takes the place of those before it. The same
	// can be told again and is then nothing to do. It is not told while a reply of that
	// conversation runs here, but at its end. It answers at once and reports nothing: what
	// goes wrong shows with the message. Nil: the engine is opened when a message is sent.
	GetReady func(Message)
	// Two lets two models answer in one conversation. Nil: a second one is not offered,
	// and no Message has one.
	Two *Two
}

// Notice is one sentence of Marshal that belongs to no reply.
type Notice struct {
	// ID tells it apart. Another one with the same ID takes its place, unless the user has
	// closed it: then it stays closed. With an empty Text it is taken back, and a later one
	// with this ID is new.
	ID    string
	Text  string
	Lines []string // a list under the sentence, one short line each; may be empty
	// Place is where its one button leads. Empty: it has none.
	Place NoticePlace
}

// NoticePlace is a place in the window.
type NoticePlace string

// The places a Notice can lead to.
const (
	ToBranches NoticePlace = "branches" // Tasks, with the branches that WorkNeeds.Branches finds
	ToTasks    NoticePlace = "tasks"
	ToMemory   NoticePlace = "memory"
	ToSettings NoticePlace = "settings"
)

// Two is what the window needs for two models in one conversation: the lead, which is
// the Marshal of it, and the second, which only advises. Every function has to be set but
// the last one.
type Two struct {
	// Keep saves the models of a kept conversation as soon as the user has pressed, also
	// when it has only one; second is nil then. Before the first message nothing is
	// kept: then the Message brings them.
	Keep func(conversation string, lead Voice, second *Voice) error
	// Kept tells them, also with one model. It is asked when a conversation is opened
	// and then every second while it is open, so that a press in another window shows
	// here, and answers at once. known is false when nothing is saved: then the last turn says it.
	Kept func(conversation string) (lead Voice, second *Voice, known bool)
	// Stop ends one of two running replies, who is OnlyLead or OnlySecond. The other
	// one goes on. Needs.Stop ends both.
	Stop func(conversation string, who Who) error
	// StopTurn compares the saved turn ID before stopping one model.
	StopTurn func(conversation, turn string, who Who) error
	// Advising tells what the user should know before a model of this engine becomes the
	// second. It is asked every second and answers at once. Nil: the page says of every
	// engine that it is not certain that it changes nothing.
	Advising func(engine string) Advising
}

// Voice is one model that answers, by IDs, and Who says to which of two models a
// message goes.
type (
	Voice = pair.Voice
	Who   = pair.Who
)

// The choices of Who. Empty: only one model is chosen.
const (
	Both       = pair.Both
	OnlyLead   = pair.OnlyLead
	OnlySecond = pair.OnlySecond
)

// What the two models say to each other.
type (
	Exchange       = pair.Exchange
	ExchangeKind   = pair.ExchangeKind
	ExchangeResult = pair.ExchangeResult
)

// The kinds of an Exchange, and how it ended.
const (
	ExchangeGuidance   = pair.ExchangeGuidance
	ExchangeToAdviser  = pair.ExchangeToAdviser
	ExchangeAnswer     = pair.ExchangeAnswer
	ExchangeLook       = pair.ExchangeLook
	ExchangeRepair     = pair.ExchangeRepair
	ExchangeSecondLook = pair.ExchangeSecondLook
	ExchangeDirect     = pair.ExchangeDirect

	ResultGiven        = pair.ResultGiven
	ResultNothingToAdd = pair.ResultNothingToAdd
	ResultAnswered     = pair.ResultAnswered
	ResultAgreed       = pair.ResultAgreed
	ResultObjected     = pair.ResultObjected
	ResultNoVerdict    = pair.ResultNoVerdict
	ResultNotReached   = pair.ResultNotReached
	ResultStopped      = pair.ResultStopped
	ResultAsked        = pair.ResultAsked
	ResultWentOn       = pair.ResultWentOn
)

// ModeMoved is one move of an engine to another permission mode between replies.
type ModeMoved struct {
	Conversation string
	Turn         string // the ID of its last turn, which has ended; may be empty
	Mode         string // the ID of the mode
}

// Copied is a conversation made from another one. After going back, Text and Files
// are the message it ends before: the text comes back into the message box.
type Copied struct {
	ID    string // for Open
	Text  string
	Files []File
	// GoesOn is what the new conversation goes on with. The page needs it when the
	// first one is not open; of the open one it keeps what stands in the message box.
	GoesOn GoesOn
}

// GoesOn is what the next message of a conversation goes out with. An empty Engine
// says that nothing is known.
type GoesOn struct {
	Engine, Model, Effort string // their IDs
	Mode                  string // the ID of the permission mode
}

// Talk is a conversation with an engine outside Marshal.
type Talk struct {
	ID     string // for Open; empty when Marshal cannot show it by itself
	Title  string
	Engine string // the ID of the engine
	Last   time.Time
}

// CutOff is a conversation whose last reply was cut off by the end of Marshal.
type CutOff struct {
	Conversation string
	Title        string
	Second       bool // only the reply of the second of two models was
}

// Queue are the messages that wait in a conversation. Every function has to be set.
type Queue struct {
	// Add puts a message behind the others. It goes out after the running reply.
	Add func(Message) error
	// List is asked once a second and answers at once.
	List   func(conversation string) ([]Queued, error)
	Edit   func(conversation, id, original, text string) error
	Move   func(conversation, id, before string) error // before is the ID of another one
	Remove func(conversation, id string) error
	GoOn   func(conversation string) error // lets the held ones go
	// SendNow sends one before all others, or adds it to the running reply.
	SendNow func(conversation, id string) error
}

// Queued is one message that waits.
type Queued struct {
	ID    string
	Text  string
	Files []File
	Held  bool   // it goes only after GoOn or SendNow
	About string // the AboutName of the Message; empty when that is not kept
	Who   Who    // as in Message
	// Discuss is that of the Message.
	Discuss bool
}

// Message is what the user says to the Marshal.
type Message struct {
	Conversation string // empty begins a new conversation
	Text         string
	About        string // what the user pointed at on the map; for the engine, not to be shown as typed
	AboutName    string // its name on the map, which the page shows with the message; to be kept for Turn.About
	Files        []File
	Engine       string // empty when no engine is known yet
	Model        string // empty is the engine's own default
	Effort       string // empty is the engine's own default
	// Mode is the ID of the permission mode; empty is the engine's own start mode.
	Mode string
	// Second is the model that advises beside this one; Engine, Model, Effort and Mode
	// are always those of the lead. Nil: only one model is chosen.
	Second *Voice
	Who    Who // to which of the two it goes; empty without Second
	// Discuss asks the two to discuss this message before the lead changes anything. It
	// is set only with Who Both, and never by GetReady.
	Discuss bool
}

// File is one file attached to a message.
type File struct {
	Path string
	Name string
}

// EventKind says what an Event is.
type EventKind string

// The kinds of events. A reply ends with Finished, Failed or FailedWithButton.
const (
	TextPiece    EventKind = "text"     // Text is added to the reply
	Thinking     EventKind = "thinking" // On, and Text when the engine tells its thoughts
	ActivityStep EventKind = "activity" // Activity; the same ID again is a new state of it
	Asked        EventKind = "question" // Question
	Finished     EventKind = "finished" // Facts; Stopped when the user stopped the reply
	Failed       EventKind = "failed"   // Text

	// Progress is a line about what has to be done before the reply can go on.
	// Text takes the place of the line before; the line goes when the reply comes.
	Progress EventKind = "progress"
	// ContextFigure tells during a reply how full the conversation is:
	// Facts.ContextUsed and Facts.ContextSize. Finished tells it as well.
	ContextFigure EventKind = "context"
	// Answered tells that a question was answered, here or in another window:
	// Question.ID and Question.Answer. Asked again with an Answer means the same.
	Answered EventKind = "answered"
	// Note is a sentence about the reply that stays with it. Text.
	Note EventKind = "note"
	// ModeChanged tells the permission mode that the engine works in now, after it
	// changed the mode by itself: Mode. The next message goes out with it.
	ModeChanged EventKind = "mode"
	// FailedWithButton is Failed with one Button that helps.
	FailedWithButton EventKind = "failed-button"
	// CommandsTold tells the engine's own functions that a message can begin with,
	// after it told or changed them: Commands.
	CommandsTold EventKind = "commands"
	// Added tells that the user added words to the running reply, here or in another
	// window: Added.
	Added EventKind = "added"
	// StepsTold is the engine's own list of what there is to do: Steps, the whole list
	// each time. An empty one takes it away.
	StepsTold EventKind = "steps"
	// TriesAgain says that the engine tries something again by itself: why, in Text. It
	// stands until something else of the reply comes, or another such line.
	TriesAgain EventKind = "retry"
	// CommandQuiet says that a running command has printed nothing for a while: Quiet.
	// It stands with that command until something new comes of it.
	CommandQuiet EventKind = "quiet"
	// WrittenAnew says that the engine has given up the end of its reply so far and writes it
	// anew: Text, which is taken away, also behind a thought.
	WrittenAnew EventKind = "anew"
	// Exchanged tells that an Exchange between the two models begins and, once more with the
	// same Number, how it ended: Exchange. What the model says in it comes between the two.
	// Both replies end only when the whole discussion is over.
	Exchanged EventKind = "exchange"
)

// Event is one event of a reply.
type Event struct {
	// Progress while waiting for the first word. Nil means the process state is unknown.
	SilentFor    time.Duration
	ProcessAlive *bool
	Kind         EventKind
	Conversation string // the conversation the reply belongs to, on the first event at the latest
	Text         string
	On           bool
	Activity     Activity
	Question     Question
	Facts        Facts
	Stopped      bool
	// Unchanged is with Finished, as in Turn.
	Unchanged bool
	// EndedByMarshal is with Stopped, as in Turn: Marshal, or the window that sent the message, ended.
	EndedByMarshal bool
	Button         Button
	Mode           string // the ID of a permission mode
	Commands       []Command
	// Limited comes with Failed and FailedWithButton: a usage limit was the reason, so
	// there is no fault to report.
	Limited bool
	// Held comes with the same: Marshal itself kept the message back. No engine was asked, so
	// none fell silent and nothing is broken.
	Held  bool
	Added *AddedWords
	Turn  string // the ID that the reply is kept under, as in Turn.ID; may be empty
	Steps []Step
	Quiet Quiet
	// SignIn comes with Failed and FailedWithButton when a sign-in helps.
	SignIn *SignIn
	// Missing comes with Failed and FailedWithButton: the engine's program is not on this
	// computer, so to send the same message again cannot help.
	Missing bool
	// Second: this is of the reply of the second model. With two models both replies
	// come mixed in one stream, each ends with its own Finished or Failed, and the
	// channel is closed after the last end. The second asks the user nothing: its
	// questions are not shown.
	Second bool
	// Exchange comes with Exchanged, in the reply of the model that speaks.
	Exchange Exchange
}

// SignIn says where a sign-in helps. One press starts it when Needs.SignIn of the
// team is set; otherwise, and when it did not work, the Button is shown.
type SignIn struct {
	Engine  string
	Account string // empty is the engine's usual one
}

// StepWaiting is the state of a Step that has not begun. The others are
// ActivityStarted and ActivityDone.
const StepWaiting = "waiting"

// Step is one line of the engine's own list of what there is to do.
type Step struct {
	Text  string
	State string
}

// Quiet is a command that runs and has printed nothing for some time.
type Quiet struct {
	Activity string // Activity.ID
	Title    string
	For      time.Duration
}

// AddedWords is what the user added to a running reply.
type AddedWords struct {
	Text  string
	Files []File
}

// Button opens a Web address in a new tab. Without a title, or with an address
// that is not http or https, it is not shown.
type Button struct {
	Title   string
	Address string
}

// The states of an Activity.
const (
	ActivityStarted = "started"
	ActivityDone    = "done"
	ActivityFailed  = "failed"
)

// Activity is one use of a tool. Without an ID its title tells it apart.
type Activity struct {
	ID    string
	Title string
	State string
	// Output is everything a command has written until now, or its end; Cut says
	// that the beginning is missing. It is shown when the user opens the line.
	Output string
	Cut    bool
	// Change is what the step changed in files, as a question about a change has it: lines
	// that begin with "- ", "+ " or two spaces, and the path of the file over each part when
	// there are several. It is shown in colours when the user opens the line. Output may
	// repeat it.
	Change string
	// At is when it began, for a kept turn. Took is how long it ran, without the wait for
	// an answer of the user; for a kept turn, or with the end of a step. Zero when that is
	// not known.
	At   time.Time
	Took time.Duration
	// Declined is with ActivityFailed: it did not go wrong, but was refused, as Marshal
	// refuses what the second of two models asks for. A No of the user needs no such word.
	Declined bool
}

// Question is answered with one press on one of its choices.
type Question struct {
	Withdrawn bool // Answered without a choice because the engine withdrew the question
	ID        string
	Text      string
	Reason    string // why the engine asks, in its own words; mostly empty
	// Plan is the plan that the question wants approved, whole and with its line
	// breaks, as Markdown; Text is then only its first line. Empty: it is no plan, or
	// it stands in Text.
	Plan string
	// At is when the engine asked. Zero: when the event came here.
	At      time.Time
	Choices []Choice
	Answer  string // in a kept turn: the ID of the pressed choice
	Words   string // in a kept turn: what the user wrote with it
}

// Choice is one possible answer.
type Choice struct {
	ID    string
	Label string
	No    bool // it refuses what was asked
}

// Facts is the line under a reply. A zero is a figure the engine did not tell.
type Facts struct {
	Engine    string
	Model     string
	TokensIn  int
	TokensOut int
	Duration  time.Duration
	// Worked is how long this model itself was at work in a discussion, without the time in
	// which it waited for the other one or for the user. Zero: not known, and outside of a
	// discussion it is the Duration.
	Worked      time.Duration
	Sent        time.Time // when the user's message was sent
	ContextUsed int       // tokens the conversation takes now
	ContextSize int       // tokens it can take at most; 0 when that is unknown
}

// Summary is one line in the list of conversations.
type Summary struct {
	ID    string
	Title string
	Last  time.Time
	Note  string // a word beside the title, such as "earlier version"
	// ReadOnly: it cannot be renamed or deleted, so neither is offered.
	ReadOnly bool
	Pinned   bool // the user keeps it at the top of the list
}

// Found is one conversation a searched text stands in.
type Found struct {
	Conversation string
	Title        string
	Excerpt      string
	Note         string // as in Summary
	ReadOnly     bool
}

// The states of a kept Turn.
const (
	TurnRunning  = "running"
	TurnFinished = "finished"
	TurnStopped  = "stopped"
	TurnFailed   = "failed"
)

// Turn is one kept message and the reply to it.
type Turn struct {
	After   []string // Saved lines below both replies, oldest first.
	ID      string
	Text    string
	About   string // the AboutName of the Message; empty when there was none, or it is not kept
	Files   []File
	Engine  string
	Model   string
	Effort  string
	Mode    string // the permission mode at the end of the reply; empty is the engine's own start mode
	Reply   []Part
	State   string
	Failure string  // one plain sentence
	Button  Button  // helps against the failure
	SignIn  *SignIn // as in Event
	Missing bool    // as in Event
	Limited bool    // as in Event
	Held    bool    // as in Event
	Steps   []Step  // as they were told last
	Facts   Facts
	// Withheld: engines are no longer told this turn, because the user forgot something after
	// it. The user still sees all of it. It counts for the replies of both models.
	Withheld bool
	CutOff   bool // Marshal closed before the reply came, and nobody has decided about it yet
	// EndedByMarshal says that Marshal ended before the reply did. Unlike CutOff it stays so
	// after the user has decided. Without it such a turn reads as stopped by the user.
	EndedByMarshal bool
	// Unchanged says that the two models discussed the message and that no change and no ordered
	// work was seen. If the message was an order, it can still be open. After then has one line
	// that says so.
	Unchanged bool
	// Who is that of the Message. Engine, Model, Effort and Mode are those of the lead,
	// also when only the second answered.
	Who Who
	// Second is the reply of the second model, with its Engine, Model, Effort, Reply,
	// State, Failure, Button, SignIn, Missing, Limited, Held, Steps, Facts, EndedByMarshal and CutOff; the
	// rest counts for nothing. With only its CutOff the lead was done: SendAgain and Leave
	// then decide about the second alone. Nil: it was not asked. While it runs, Engine and Model are known already.
	Second *Turn
}

// Part is a piece of a kept reply. One field is set.
type Part struct {
	Text     string
	Activity *Activity
	Question *Question
	Note     string // a sentence of Marshal about the reply
	Thought  string // what the engine told of its thoughts
	Added    *AddedWords
	// Exchange stands before the words that belong to it, in the reply of the model that
	// speaks, with its Result.
	Exchange *Exchange
}

// Engine is one engine in the model window. The page draws "claude", "codex",
// "antigravity" (also as "agy") and, in a conversation of an earlier Marshal, "opencode"
// with their own names.
type Engine struct {
	ID     string
	Model  string  // the model it uses when none is chosen, when known
	Models []Model // nil while they are not known
	// Coming says in one sentence what is done before the engine can tell its models,
	// such as that its connection is being installed. Empty when nothing is. With Models it
	// says that they are not all there yet, or that one without Efforts may have some.
	Coming string
	// Modes are its own permission modes, in its order and in its own words. Nil
	// while they are not known: then none is shown.
	Modes []Mode
	// Commands are its own functions that a message can begin with. Nil while they
	// are not known.
	Commands []Command
}

// Command is one of an engine's own functions. A message that begins with a
// slash and its name calls it.
type Command struct {
	Name  string // without the slash
	About string
	Hint  string // what can be written behind it, may be empty
}

// Mode is one of an engine's own permission modes.
type Mode struct {
	ID    string
	Name  string
	About string // the engine's one-line description, may be empty
	Start bool   // the engine starts in it when nobody chooses
}

// Model is one model of an engine, with the efforts it offers.
type Model struct {
	ID      string
	Name    string
	Meaning string // a few words on what it is good for, may be empty
	Effort  string // the effort it uses when none is chosen, when known
	Efforts []Effort
}

// Effort is one thinking level, the lowest first.
type Effort struct {
	ID   string
	Name string
}

// Project is the open project.
type Project struct {
	Name   string
	Folder string
	// What stands in the folder, when that is known: the branch, how many files are
	// changed, the lines added and removed, and the number of its pull request.
	Branch      string
	Dirty       int
	Added       int
	Removed     int
	PullRequest int
}
