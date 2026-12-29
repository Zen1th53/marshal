package terminal

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/answers"
)

// Needs is everything the window needs from outside. Except for Removing, calls
// run away from painting and may take their time. What may be nil says so. An error
// is normally given in the window’s own words. Work, Install and Tree can
// supply plain failures for display.
type Needs struct {
	Tree Tree
	// Busy reports work in either window, including reading or drawing the map.
	// Without it Quit counts only the replies and jobs it knows about.
	Busy func() bool
	// Removing is a nonblocking check on the window goroutine. Set it before
	// checking for work, clear it on refusal and signal Changed on both edges.
	// It may be nil when removal is unavailable.
	Removing func() bool

	// Send gives a message to the conversation that it names and returns the reply
	// as a stream: any events, then exactly one Finished or Failed, then the
	// sender closes the channel. Cancelling ctx stops the turn; the window reads
	// on until the channel is closed.
	Send func(ctx context.Context, m Message) <-chan Event
	// AnswerIn gives the chosen choice of a question of a conversation back.
	AnswerIn func(ctx context.Context, conversationID, questionID, choiceID string) error
	// AnswerWith does what AnswerIn does and gives words of the user along with a
	// no. Without it a no has no button for words.
	AnswerWith func(ctx context.Context, conversationID, questionID, choiceID, words string) error
	// Press passes on the click on the button of a failure and returns one plain
	// sentence to show, "" for none. While it is nil no such button is shown.
	Press func(ctx context.Context, b Button) string

	// Follow gives the running turn of a conversation once more: first what has
	// come of it, then the rest, ended like the stream of Send. false when none
	// runs any more. The end of ctx ends only the following. Without it a turn
	// that runs elsewhere is named, but not shown.
	Follow func(ctx context.Context, conversation string) (<-chan Event, bool)
	// StopReply stops only the named turn and returns an error if it ended.
	// For a local turn the context of Send ends right after it. A followed
	// turn has no Stop without both this callback and a turn ID.
	StopReply func(ctx context.Context, conversation, turn string) error

	// News tells what goes on in the conversations, whichever window began it:
	// first one ReplyBegan (or ReplyAsks) for each reply that is coming now, then
	// each change, until ctx ends. With it a reply of another window is shown
	// without opening its conversation again, and a question that waits in another
	// conversation gets a button. When the stream closes earlier it is asked for
	// again. It may be nil.
	News func(ctx context.Context) <-chan News
	// Changed signals that something was changed that every window shows and News does not
	// tell: a result was accepted or declined, a worker has ended or met a limit, a copy, a
	// task, tree choice or memory came or went. It does not say what, and one signal can stand for
	// several. Without it the window looks every few seconds. It may be nil.
	// It ends with ctx.
	Changed func(ctx context.Context) <-chan struct{}
	// Says tells the sentences of Marshal that belong to no reply: first those that are
	// there already, then each new one as it comes, until ctx ends. A sentence stands on a
	// card until a click. It can lead to a page by a click, be put right and be taken back.
	// It may be nil.
	Says func(ctx context.Context) <-chan Said
	// PutAway tells that the user has put away the sentence with that ID here, so that the
	// other windows can take it away too. It may be nil.
	PutAway func(ctx context.Context, id string)

	// Conversations lists the newest first; find is "" for all of them.
	Conversations func(ctx context.Context, find string) ([]Conversation, error)
	// OpenConversation returns what was said in a conversation. The messages after
	// it name that conversation.
	OpenConversation func(ctx context.Context, id string) ([]Past, error)
	// RenameConversation, DeleteConversation and PinConversation change one that is
	// not ReadOnly. Each may be nil: then its button is not there.
	RenameConversation func(ctx context.Context, id, title string) error
	DeleteConversation func(ctx context.Context, id string) error
	PinConversation    func(ctx context.Context, id string, on bool) error
	// SendAgain sends the message of a reply that has Past.CutOff once more, and Leave
	// leaves it as it is, so that nobody is asked about it any more. Both or neither.
	SendAgain func(ctx context.Context, conversation, turn string) error
	Leave     func(ctx context.Context, conversation, turn string) error
	// CutOffs tells which conversations wait for one of the two, so that the first screen
	// can name them. When it is nil, none is named.
	CutOffs func(ctx context.Context) ([]CutReply, error)
	// CopyConversation makes a new conversation with everything that was said in
	// another one or, to go back, with what was said before the given turn. The first
	// one and the files of the project stay as they are. It may be nil.
	CopyConversation func(ctx context.Context, conversation, before string) (Copied, error)

	// Elsewhere looks for conversations that the user had with the engines themselves in
	// this folder, the newest first, with a sentence for each thing that is missing. It
	// is asked only on a click and can take a while. It may be nil.
	Elsewhere func(ctx context.Context) (talks []Talk, notes []string, err error)

	// Queue is the messages that wait for the end of a reply. Without its Add the
	// window keeps them itself for as long as it is open, and sends them.
	Queue Queue

	// Two is what two models in one conversation need. While it is empty, nothing about
	// them is shown.
	Two Two

	// Engines returns the engines to choose from and the choice to begin with,
	// which can be empty: then it is the first engine with what is usual there.
	// A new conversation takes a saved choice unless a local pick is still unsent.
	// While any engine reports Coming, the list refreshes and the user can
	// choose from the models already available.
	Engines func(ctx context.Context) ([]Engine, Choice, error)

	// GetReady tells what the next message goes to, before it is written, so that the engine
	// can be open for it: when a model, an effort, a permission mode or a second model is
	// chosen, in an earlier conversation also by another window, and when one is opened. Of a
	// new conversation only what the user has chosen in this window is told, not at the start
	// and not when one is begun: the rest is what Engines and Two.Next say. It returns
	// without waiting for the engine. The calls come one after the other; the newest counts,
	// and what was got ready before and not used can go. The same can be told again, and what
	// is open for it already then stays. Send need not wait for it, and says everything
	// itself. It may be nil.
	GetReady func(ctx context.Context, n Next)

	// Project returns the project that is open.
	Project func(ctx context.Context) Project
	// WebAddress returns the address of the Web window, "" when there is none. It
	// is asked until there is one, and again at every click on "Open in browser".
	WebAddress func(ctx context.Context) string
	// OpenBrowser passes on the click on "Open in browser". When it is nil or
	// fails, the window shows the address instead.
	OpenBrowser func(ctx context.Context, address string) error
	// Limits says in a few words what is left of the engine's limits, "" when it
	// is not known. It is asked at the start, after every reply and piece of work, and
	// once a minute while there is something to show. It may be nil.
	Limits func(ctx context.Context) string
	// LimitList tells the same for the page "Engines and limits", one by one. What
	// is known counts also when there is an error. It may be nil.
	LimitList func(ctx context.Context) ([]Limit, error)
	// EngineStates tells how each engine stands on this computer, also those that
	// cannot be used. It is asked when the page is opened, at each "Look again", and
	// for the page of the models, which then names the engines that Engines leaves
	// out. It may be nil.
	EngineStates func(ctx context.Context) ([]EngineState, error)
	// LookAtEngine looks at one engine anew, which EngineStates need not do: whether it
	// is there and signed in now. It may be nil.
	LookAtEngine func(ctx context.Context, engine string) (EngineState, error)
	// SignIn signs in to an engine: lines of what goes on, the last one Done or
	// Failed, then the channel is closed. Without it a signed-out engine has only
	// the Button of its state.
	SignIn func(ctx context.Context, engine string) <-chan StepLine
	// SignInAt does the same for the engine and the account that a failure names. A
	// failure with a SignIn has a button for it only when this is there.
	SignInAt func(ctx context.Context, at SignInPlace) <-chan StepLine
	// EngineFunctions lists what an engine itself offers beside the conversation,
	// such as making its memory shorter. It may be nil.
	EngineFunctions func(ctx context.Context, engine string) ([]EngineFunction, error)
	// Computer measures this computer. It is asked on the page and, while workers
	// are at work, once a minute for the Warnings. It may be nil.
	Computer func(ctx context.Context) ([]Reading, error)
	// Journal returns the last lines of what Marshal has done in this project, the
	// newest at the end. It may be nil.
	Journal func(ctx context.Context, most int) ([]JournalLine, error)
	// StatusItem gives the text of an item of the status line that the window does
	// not know itself, such as the branch, "" when it is not known. It is asked at
	// the start, after every reply and when the settings change. It may be nil.
	StatusItem func(ctx context.Context, item string) string

	// Each of these may be left empty, as a whole or in parts. What is missing is
	// then said on its page.
	Settings Settings
	Work     Work
	Memory   Memory
	Copies   Copies
	Install  Install
}

// Two lets two models answer in one conversation: the lead, which is the Marshal of it,
// and the second, which only advises. Send and Follow give both replies in ONE stream:
// each event of the second has Event.Second, each model that was asked ends with its own
// Finished or Failed, in any order, and the channel is closed after both. The end of the
// context of Send, and StopReply, stop both. ReplyEnded is told when both have ended.
//
// The two can also discuss inside a turn: they speak one after the other, each several
// times, in the same stream. Each model still ends once, when the discussion is over, and
// an Exchanged event tells who is about to say what; see Exchange.
type Two struct {
	// Choose keeps with a conversation which two models answer from the next message on.
	// Without an engine in second there is only one; it is told so too, that every window
	// knows it. The lead carries its Permission; "" says that it stays as it is. It
	// is also called while a reply is coming. A conversation that has no ID yet is not
	// told: its first Message says it. Without Choose there is nothing to choose.
	Choose func(ctx context.Context, conversation string, lead, second Choice) error
	// Stop stops one reply of the named turn, returning an error if it ended. The
	// stopped one ends with Finished and Stopped. It may be nil: then only both can be stopped.
	Stop func(ctx context.Context, conversation, turn string, second bool) error
	// Next is the second model that was chosen in another window for the next new conversation,
	// without an engine when there is none. It is asked together with Engines, whose choice is
	// the lead beside it, and by itself when a new conversation is begun: no message is sent
	// before that answer, so it must not take long. It may be nil, and is not asked without
	// Choose.
	Next func(ctx context.Context) Choice
}

// Who says which of two models are to answer a message.
type Who = answers.Who

const (
	Both       = answers.Both // "", also when only one model is chosen
	OnlyLead   = answers.Lead
	OnlySecond = answers.Second
)

// Limit is how much of one window of an engine's allowance is used.
type Limit struct {
	Engine string  // its name for the user
	Name   string  // of the window, such as "5h limit"
	Used   float64 // percent
	Resets time.Time
	Asked  time.Time // when the figure was given; zero for now
}

// EngineState is how an engine stands on this computer.
type EngineState struct {
	ID, Name  string
	Usable    bool
	Sentence  string // how it stands, in one plain sentence
	Account   string // who is signed in and with which plan, or ""
	Version   string // of what connects Marshal with it, or ""
	SignedOut bool   // a click on "Sign in" helps, when SignIn is there
	Button    *CheckButton
	// NoLimits is one plain sentence that says why LimitList has no figure of it, such as
	// that it does not tell its limits; "" when that is not known.
	NoLimits string
}

// SignInPlace is where a sign-in helps: the engine and, unless it is the engine's usual
// one, the account, both by their IDs.
type SignInPlace struct{ Engine, Account string }

// UsedUp says that a limit of an engine is used up, so that work could not go on.
type UsedUp struct {
	Until  time.Time // when it is free again; zero when that is not known
	Engine string    // ID of the engine whose limit it is
	Model  bool      // only that model is used up; another one of the same engine can go on
}

// Talk is a conversation with an engine outside Marshal.
type Talk struct {
	ID     string // for OpenConversation; "" when Marshal cannot show it
	Title  string
	Engine string // its name for the user, or ""
	At     time.Time
}

// StepLine is one line of something that is being done; the last one is Done or
// Failed. Web is a page the user has to look at for it, or "".
type StepLine struct {
	Line, Web    string
	Done, Failed bool
}

// EngineFunction is something an engine offers. Text is the message that calls
// it; with More the user still has something to write behind it.
type EngineFunction struct {
	Name, About, Text string
	More              bool
}

// Reading is one thing that was measured on this computer.
type Reading struct {
	Name, Value string
	From        string // where the figure comes from, or ""
	Warning     string // one plain sentence when it is too much, else ""
}

// JournalLine is one thing Marshal has done.
type JournalLine struct {
	At   time.Time
	Text string
}

// Queue is the messages that wait, kept by somebody who also sends each one when
// its turn has come; the window hears of that through News. Either all of it is
// there, or nothing.
type Queue struct {
	List func(ctx context.Context, conversation string) ([]Queued, error)
	Add  func(ctx context.Context, m Message) error // at the end of m.Conversation, which is never ""
	// Change replaces the text only if it still matches original.
	// Move puts one in front of another, or at the end when before is "".
	// SendNow sends one at once, whatever is under way.
	Change  func(ctx context.Context, conversation, id, original, text string) error
	Move    func(ctx context.Context, conversation, id, before string) error
	Remove  func(ctx context.Context, conversation, id string) error
	SendNow func(ctx context.Context, conversation, id string) error
	// GoOn lets those that are Held go out in their order. It alone may be nil.
	GoOn func(ctx context.Context, conversation string) error
}

// Copied is a conversation that was made from another one. When the user went back,
// Text and Files are the message before which it ends, for the message box.
type Copied struct {
	ID, Text string
	Files    []File
	// GoesOn is what the next message there goes on with, its Permission too. Without an
	// engine in it the messages of the copy tell. A copy of the conversation on the screen
	// goes on with what is shown there.
	GoesOn Choice
}

// Queued is a message that waits. One that is Held goes out only after a click.
type Queued struct {
	ID, Text string
	Files    []File
	Held     bool
}

// NewsKind is what has happened in a conversation.
type NewsKind int

const (
	ReplyBegan   NewsKind = iota + 1 // a message was sent, its reply is coming
	ReplyAsks                        // a question waits for the user
	ReplyGoesOn                      // no question waits there any more
	ReplyEnded                       // the reply is finished, failed or stopped, and saved
	QueueChanged                     // what waits there is not the same any more
	// PermissionMoved: the engine itself went into another permission mode while no reply
	// is coming, Permission. The next message goes on in it.
	PermissionMoved
	// PairChanged: a window has chosen another model or effort for the conversation, or
	// other two. Lead and Second say which; without an engine in Second there is only the lead.
	PairChanged
	// Settled: the user has decided about a reply with Past.CutOff, in whichever window.
	Settled
	Remarked // the saved lines after a turn changed
)

// News is one thing that has happened in a conversation.
type News struct {
	Conversation string
	Kind         NewsKind
	Permission   string // ID of the mode, only with PermissionMoved
	Lead, Second Choice // only with PairChanged; the Permission of Lead counts
}

// Message is what the user sends and where it goes.
type Message struct {
	PlanTree   bool // the user chose to plan this message as a first tree
	ChangePlan bool
	Text       string
	Files      []File

	Conversation string // "" begins a new one
	// IDs of what the window shows: chosen by the user, or what the conversation was held
	// with, or what is usual. "" is only what the window does not know (yet), such as the
	// effort while Engine.Coming.
	Engine, Model, Effort string
	// Permission is the ID of the engine's permission mode: the chosen one, or after
	// a change of the engine the one that engine begins in. Engine is then set too.
	// "" says that neither was done in this conversation: it goes on as it was.
	Permission string

	// Second is the model that advises beside the lead, which Engine, Model and Effort
	// name. Without an engine in it only one model is chosen.
	Second Choice
	To     Who // which of the two are to answer
	// Discuss, with To Both and a Second: the two are to discuss this message before the
	// lead changes anything. It is asked for with each message of its own.
	Discuss bool
}

// Next is what the next message goes to, in the fields that it will have itself, except that
// a Lead of which nobody chose anything yet is "": it is what is usual.
type Next struct {
	Conversation string // "" for a new one
	Lead, Second Choice // Lead has its Permission
}

// File is a file that goes with a message.
type File struct{ Path, Name string }

// EventKind is the kind of an event of a reply.
type EventKind int

const (
	TextPiece         EventKind = iota + 1 // Text is to be appended to the answer
	Thinking                               // On, and Text when the engine shows its thinking. At the start of a reply of a conversation On without Text only says that the message is under way: "Waiting for the first word"
	Activity                               // Title and State of one use of a tool
	Question                               // QuestionID, Text and Choices
	Finished                               // Facts; the last event
	Failed                                 // Text is one plain sentence, and Button can be set; the last event
	Progress                               // Text says what is done before the reply can begin; "" takes it away
	Context                                // Used and Size: how full the engine's memory of the conversation is
	Answered                               // QuestionID and Answer: somebody answered it; without Answer it is open again
	Note                                   // Text is one plain sentence about the engine that stays with the reply
	PermissionChanged                      // Permission: the engine itself went into another of its permission modes; also in the streams of Work
	AddedMessage                           // Text and Files: a message of the user that went into the reply that is coming
	ToDo                                   // Steps: the engine's own list of what there is to do, whole each time; none takes it away
	Retry                                  // Text is one plain sentence: why the engine tries again by itself
	Quiet                                  // Title and Took: this command runs and has printed nothing for so long
	Helpers                                // Steps: the helpers that the engine gave work to, whole each time; none takes them away
	Exchanged                              // Exchange: told before its words, and with the same Number and a Result after them
	WrittenAnew                            // Text, the end of the answer so far, is taken away, also behind a thought: the engine writes it anew
)

// Exchange is one time that one of the two models speaks to the other in the discussion
// about a message, or that the lead goes on after it. It belongs to the column of the one
// who speaks, and stands before the words.
type Exchange struct {
	Number int // within the turn, from 1, over both columns
	Kind   ExchangeKind
	Result ExchangeResult // empty while it goes on
	// CutShort says that the time for it was over, so its words are only a beginning. Why
	// is a plain sentence: why the adviser was not reached, or its words not passed on.
	CutShort bool
	Why      string
	Refused  bool // these words go to no other model, so nothing may offer to pass them on
}

// ExchangeKind is what an Exchange is.
type ExchangeKind string

// The kinds. The lead speaks in ToAdviser and Repair, the adviser in the others.
const (
	ExchangeGuidance   ExchangeKind = "guidance"   // before the lead begins
	ExchangeToAdviser  ExchangeKind = "to-adviser" // the lead works, or says what it has against the advice; the Result tells which
	ExchangeAnswer     ExchangeKind = "answer"
	ExchangeLook       ExchangeKind = "look"   // at the result
	ExchangeRepair     ExchangeKind = "repair" // or why not
	ExchangeSecondLook ExchangeKind = "second-look"
	ExchangeDirect     ExchangeKind = "direct" // to the user alone; told only where it was Refused
)

// ExchangeResult is how an Exchange ended.
type ExchangeResult string

// The results. Silence is not agreement, so a lead that goes on has only gone on.
const (
	ResultGiven        ExchangeResult = "guidance-given"
	ResultNothingToAdd ExchangeResult = "nothing-to-add"
	ResultAnswered     ExchangeResult = "answered"
	ResultAgreed       ExchangeResult = "agreed"
	ResultObjected     ExchangeResult = "objected"
	ResultNoVerdict    ExchangeResult = "no-verdict"
	ResultNotReached   ExchangeResult = "not-reached"
	ResultStopped      ExchangeResult = "stopped" // also when its time was over
	ResultAsked        ExchangeResult = "asked"
	ResultWentOn       ExchangeResult = "went-on"
)

// ActivityState is how far the use of a tool is.
type ActivityState int

const (
	ActivityStarted ActivityState = iota + 1
	ActivityDone
	ActivityFailed
	ActivityRefused // the user said no to it or, to the second of two models, Marshal
)

// Event is one event of a reply; its kind says which fields count. An activity
// is started and ended under the same title.
type Event struct {
	TreePlan     *TreePlan // non-nil on planning Progress and successful Finished
	Kind         EventKind
	Second       bool   // it belongs to the reply of the second model; see Two
	Conversation string // the one it belongs to, on every event; the next message goes there
	Job          string // the job it belongs to, on every event of Work
	Text         string
	On           bool
	StepID       string // of an activity: the same one again is the same step, also with a better title; "" goes by the title
	Title        string
	State        ActivityState
	Output       string        // of an activity: what it has printed so far, or ""
	Change       string        // of an activity: what it changed in files, in lines that begin with "- ", "+ " or two spaces; or ""
	Took         time.Duration // of an activity that has ended, and with Quiet; 0 is not known
	Steps        []ToDoStep
	Turn         string // the reply it belongs to, including for Stop; "" when not known
	QuestionID   string
	Withdrawn    bool   // Question with this ID is no longer open
	StartID      string // choice that starts the job, with the proposed settings below
	StartWith    Choice
	Reason       string // of a question: why the engine asks, in its own words, or ""
	// Plan, of a question: the plan that the engine wants to be approved, whole and with
	// its lines, in Markdown. Of Text only the first line is shown then.
	Plan    string
	At      time.Time // of a question: when it was asked, however late this window hears of it; zero is not known
	Choices []QuestionChoice
	Answer  string // ID of the choice that was given, also with a Question that is answered already
	Words   string // with Answer: what the user wrote with it, in whichever window, or ""
	Facts   Facts
	Stopped bool // with Finished: somebody stopped the turn
	// EndedByMarshal, with Stopped: it was not the user, Marshal itself ended.
	EndedByMarshal bool
	Used, Size     int          // tokens
	Button         *Button      // nil when no click helps
	SignIn         *SignInPlace // with Failed: a sign-in helps there; nil when it does not
	AccountGone    bool         // with Failed in the streams of Work: the chosen account is unavailable
	Limit          *UsedUp      // with Failed in the streams of Work: a used-up limit is the reason
	Limited        bool         // with Failed of a conversation: a used-up limit is the reason, so there is nothing to report
	Permission     string       // ID of the permission mode the engine is in now
	Files          []File
	Exchange       Exchange // of Exchanged
	// Held, with Failed: Marshal itself kept the message back, such as after a memory was
	// forgotten. The engine was not asked.
	Held bool
}

// ToDoStep is one line of the engine's own list. A State of 0 is not begun yet.
type ToDoStep struct {
	Text  string
	State ActivityState
}

// Button is the one thing to click under a failure. Does says what the click
// does, in the words of whoever carries it out: the window neither reads nor
// shows it, it gives the button back through Needs.Press.
type Button struct{ Title, Does string }

// QuestionChoice is one answer to a question.
type QuestionChoice struct {
	ID, Label string
	No        bool // it says no: what the engine then leaves out is not shown as failed
}

// saysNo reports whether a choice says no to the question. Where nobody has set No, a label
// that begins with the word does; not "No — …", which is one of the answers and what it means.
func saysNo(choices []QuestionChoice, i int) bool {
	if slices.ContainsFunc(choices, func(c QuestionChoice) bool { return c.No }) {
		return choices[i].No
	}
	word, rest, _ := strings.Cut(strings.TrimSpace(choices[i].Label), " ")
	return strings.TrimRight(word, ",.;:") == "No" && !strings.HasPrefix(rest, "—") && !strings.HasPrefix(rest, "–")
}

// firstNo is the place of the first one that does, -1 for none.
func firstNo(choices []QuestionChoice) int {
	for i := range choices {
		if saysNo(choices, i) {
			return i
		}
	}
	return -1
}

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
	Note      string    // a word or two beside it, such as "earlier version"; mostly ""
	ReadOnly  bool      // it can be opened, but not renamed, pinned or deleted
	Pinned    bool      // the user keeps it at the top
}

// Past is one message of a conversation that was opened again.
type Past struct {
	Withheld bool // on the user message, engines are no longer told this turn
	FromUser bool
	At       time.Time
	Text     string       // of the user; a reply has its Pieces
	Files    []File       // of the user
	Facts    Facts        // of a finished reply
	Failure  string       // of a failed reply: one plain sentence
	Button   *Button      // of a failed reply, or nil
	SignIn   *SignInPlace // of a failed reply: a sign-in helps there, or nil
	After    []string     // quiet lines after the entire turn, supplied once
	Notes    []string     // of a reply: the sentences of its Note events
	Stopped  bool         // the user stopped this reply
	Held     bool         // with Failure: as in Event
	Limited  bool         // with Failure: as in Event
	Answered string       // of a reply, failed or not: the model that answered, "" when not told
	// EndedByMarshal, with Stopped: it was not the user, Marshal itself ended. It stays
	// after the user has decided about a CutOff.
	EndedByMarshal bool
	// CutOff, on a reply: Marshal itself ended before the reply did, so nobody knows how
	// far the engine came, and the user has not decided about it yet. Stopped does not
	// count then.
	CutOff bool
	// Turn names the message and its reply for Stop, SendAgain, Leave and CopyConversation. It
	// stands on both, or is "" when that cannot be done with them.
	Turn string
	// Steps, on a reply: the engine's own list of what there was to do, as it was told last.
	Steps []ToDoStep
	// Pieces are the reply in the order it came.
	Pieces []PastPiece
	// Choice, on the user's message: what it was sent with. The last one is what
	// the next message goes to. When it is empty, that is left to Send. Its
	// Permission is the mode the conversation is in now, if the engine has changed
	// it since.
	Choice Choice
	// Second, on the user's message, is the second model as Choice is the lead: on the
	// last message it is what is chosen now, also when that has changed since. To is who
	// was to answer.
	Second Choice
	To     Who
	// Asked and AskedSecond, with Running: the two that answer this message, when others
	// have been chosen since. Empty: Choice and Second.
	Asked, AskedSecond Choice
	// By, on a reply: the model that wrote it, while two were chosen; else empty. BySecond:
	// it was the second. Both replies to a message come behind it as two of these.
	By       Choice
	BySecond bool
	// Running, on the user's message: its reply is still coming. The window asks
	// Follow for it, which tells both replies from their beginning; neither is in the list.
	Running bool
}

// PastPiece is one piece of an earlier reply. Exactly one field is set.
type PastPiece struct {
	Text     string
	Activity *PastActivity
	Question *PastQuestion
	Added    *Message // what the user said while the reply was coming; only its Text and Files count
	Thought  string   // what the engine thought
	Note     string   // one plain sentence that stands at this place of the reply
	// Exchange stands before the words it belongs to, with its Result when it has ended.
	Exchange *Exchange
}

// PastQuestion is a question that was asked, with the words of the answer, ""
// when none was given.
type PastQuestion struct {
	Text, Answer string
	Words        string // what the user wrote with the answer, or ""
	No           bool   // the answer said no
	Reason       string // as in Event
	Plan         string // as in Event
}

// PastActivity is one use of a tool in an earlier reply.
type PastActivity struct {
	Title  string
	State  ActivityState
	Output string
	Change string        // as in Event
	Took   time.Duration // 0 is not known
}

// Engine is an engine with its models.
type Engine struct {
	ID, Name string
	Models   []Model
	Usual    string // ID of the model that is used when none is chosen; "" when not known
	// Coming says that more is being asked: Models may be missing, or lack their efforts and
	// the usual ones. What is there can be chosen already.
	Coming bool
	// Permissions are the engine's own permission modes, in its order and with its
	// words. None means that they are not known: then nothing about them is shown.
	Permissions     []Permission
	UsualPermission string // ID of the one a new conversation begins in; "" when not known
	// WorkPermission is the ID of the one that the settings give to work ordered on a page:
	// workers, plans and reviews. While it is "", a page says that it is not known, and the
	// order names none unless the user chooses one.
	WorkPermission string
	// AsSecond is what is said in plain words that the user has to know before this engine becomes
	// the second of two models, such as that nothing keeps it from changing files; "" when it
	// has a mode in which it cannot change anything. With NotSecond it cannot be the second at
	// all, and AsSecond says why.
	AsSecond  string
	NotSecond bool
}

// Permission is a permission mode of an engine: it decides what the engine asks
// about. About is the engine's one line on it, or "".
type Permission struct{ ID, Name, About string }

// Model is a model with the efforts it knows, the lowest first; none when there
// is nothing to choose.
type Model struct {
	ID, Name    string
	Levels      []Effort
	UsualEffort string // ID of the one that is used when none is chosen; "" when not known
	// Stands is the name of the model that this one stands for now, of an entry such as
	// "Default"; "" when it is a model itself or the engine does not tell.
	Stands string
}

// Effort is an effort. The Name is shown, the ID goes with the messages.
type Effort struct{ ID, Name string }

// Choice is an engine with a model and an effort, by their IDs. "" leaves it to
// the engine.
type Choice struct {
	EngineID, ModelID, Effort string
	// Permission is the ID of a permission mode. It belongs to one conversation or one piece
	// of work, so neither Engines nor Work.Usual tells one. Every order of Work with a Choice
	// brings the one that the window has named, and the work has to run in it; "" leaves it
	// to the settings.
	Permission string
}

// Project is the project's name and folder.
type Project struct{ Name, Folder string }

// Settings is the page of settings. The window shows whatever list it is given.
type Settings struct {
	List func(ctx context.Context) ([]SettingGroup, error)
	// Set chooses an option of a setting.
	Set func(ctx context.Context, id, option string) error
	// ShowItem and MoveItem change a setting of the kind SettingItems: the status line.
	ShowItem func(item string, on bool) error
	MoveItem func(item string, earlier bool) error
	// OnlyHere gives this project a value of its own, or takes it away again.
	OnlyHere func(id string, own bool) error
	// Reset goes back to the default; "" does so for all settings.
	Reset func(id string) error
	// Look tells how the window is to look: first as it is now, then after each change
	// of any setting, until ctx ends. The same look again says that a setting was
	// changed that is not about the look: then the window asks for the engines again, since
	// a new conversation and new work begin with what the settings say now. Without it the
	// terminal's own colours count.
	Look func(ctx context.Context) <-chan Look
}

// Look is what the settings say about the window.
type Look struct {
	Appearance string // "dark", "light" or anything else for the terminal's own colours
	// StatusLine is what the last line shows, in order, of "project", "engine",
	// "turn", "context", "limits", "clock", "workers", "tokens" and "speed"; the
	// text of any other comes from Needs.StatusItem. What is not known is left out.
	StatusLine []string
	Still      bool // nothing is to move
	NoNotices  bool // nobody is to be called who looks elsewhere
}

// SettingGroup is a heading with its settings.
type SettingGroup struct {
	Heading  string
	Settings []Setting
}

// SettingKind says how a setting is changed.
type SettingKind string

const (
	SettingChoice SettingKind = "choice" // one option in each part
	SettingOnOff  SettingKind = "on-off" // one part with two options
	SettingItems  SettingKind = "items"  // each item on or off, and in an order
)

// Setting is one setting as it is now.
type Setting struct {
	ID, Title  string
	Why        string // one line: why one would change it
	Kind       SettingKind
	Parts      []SettingPart
	Items      []SettingItem
	Words      string // the present value
	Default    bool   // it is the default
	Here       bool   // the value is this project's own
	PerProject bool   // a project can have its own
	Note       string // one plain sentence, mostly ""
}

// SettingPart is a row of options, with a title when there are several.
type SettingPart struct {
	Title   string
	Options []SettingOption
	About   map[string]string // what an option does, by its ID, in one or more lines; may be nil
}

// SettingOption is one thing to click.
type SettingOption struct {
	ID, Name string
	Chosen   bool
}

// SettingItem is one thing that can be shown and moved.
type SettingItem struct {
	ID, Name       string
	On             bool
	Earlier, Later bool // it can be moved that way
}

// Work is the functions: planning, building, reviewing and delivering beside the
// conversation. The text of its errors is shown, so it is one plain sentence. The
// contexts are the window's: they end when it is left, not with a page. A stream
// ends like that of Send, its events name their Job, and the end of ctx stops the
// job, except with Watch, where only the watching ends.
type Work struct {
	PrepareWithIdentity func(ctx context.Context, name, email string) error

	Functions func(ctx context.Context) []Function
	PrepareAs func(ctx context.Context, identity string) error // one of Function.GitNames
	Prepare   func(ctx context.Context) error                  // the click on Function.Prepare
	Plan      func(ctx context.Context, text string, files []File, c Choice) <-chan Event
	Tasks     func() ([]Task, error)
	// TasksText reads the text and its revision together. SaveTasks must
	// reject a changed revision under the same lock as the write.
	TasksText func() (text, revision string, err error)
	SaveTasks func(text, revision string) ([]Task, error)
	Build     func(ctx context.Context, t Task, c Choice) <-chan Event
	Review    func(ctx context.Context, run string, c Choice) <-chan Event
	Runs      func() ([]Run, error)
	Watch     func(ctx context.Context, run string) (<-chan Event, bool)
	Diff      func(ctx context.Context, run string) (Diff, error)
	Accept    func(ctx context.Context, run, decision, conversation string) (Delivery, error)
	Decline   func(ctx context.Context, run, decision string) (Delivery, error)
	// FixAgain sends this version and its findings to the same worker once.
	FixAgain func(ctx context.Context, run, decision, words string) error
	// AcceptPast is Accept for a run with InTheWay: these files of the user are first
	// committed or, with aside, put aside. files are those that the user has seen on the page.
	// When another one is in the way by now, nothing is done, the error says so, and InTheWay
	// names them all. said tells the user where they are now, also with an error; "" when
	// nothing was in the way any more. It may be nil: then there is no button.
	AcceptPast    func(ctx context.Context, run, decision, conversation string, files []string, aside bool) (d Delivery, said string, err error)
	StopJob       func(job string)
	AnswerJobWith func(job, question, choice string, with Choice) error
	AnswerJob     func(job, question, choice string) error

	// All that follows may be nil: then its button is not there.

	// Usual is the engine, model and effort that "plan", "build" or "review" begins
	// with. Without an engine in it the conversation's count.
	Usual func(what string) Choice
	// Return gives finished work back to a worker, with what is to be different.
	Return func(ctx context.Context, run, words string, c Choice) <-chan Event
	// GoOn lets a worker go on from what a stopped or failed run has done already.
	GoOn func(ctx context.Context, run string, c Choice) <-chan Event
	// GoOnAt is GoOn with the same engine as before, but not before at, which is a few
	// seconds after the UsedUp.Until of the run.
	GoOnAt func(ctx context.Context, run string, at time.Time) <-chan Event
	// Accounts are the other accounts with room of the engine when a run met a limit or lost its account.
	// GoOnWith is GoOn with one of them, by its ID, and with the engine, model, effort and
	// permission mode of the run. Both or neither.
	Accounts func(run string) []Account
	GoOnWith func(ctx context.Context, run, account string) <-chan Event
	// Mend lets a worker bring together what a merge could not (Run.Conflict).
	Mend func(ctx context.Context, run string, c Choice) <-chan Event
	// Tell writes to a worker that is at work. Words that the user gives with a no to one of
	// its questions go this way too, right after AnswerJob.
	Tell func(ctx context.Context, run, words string) error
	// SendAgain ends the answer of a worker that stands Still, and lets it go on.
	SendAgain func(run string) error
	// Pause holds a worker without ending it, and Resume lets it go on. PauseAll and
	// ResumeAll do so with all of them and say how many there were.
	Pause, Resume       func(run string) error
	PauseAll, ResumeAll func() int
	// Reopen goes on with these words in the own session of a run with Reopens, with the same
	// engine. The session stays open: after each answer the worker waits for the words of
	// Tell, until LetFinish. Both or neither.
	Reopen    func(ctx context.Context, run, words string) <-chan Event
	LetFinish func(run string) error
	// Replan changes the tasks after what the user says about them.
	Replan     func(ctx context.Context, words string, c Choice) <-chan Event
	RemoveTask func(id string) error
	// Arranged tells for which tasks each one waits and to which files it keeps, and
	// Arrange changes that for one task: both lists take the place of the old ones. A
	// path that ends in "/" is a folder. Both or neither.
	Arranged func() ([]Arrangement, error)
	Arrange  func(task string, after, files []string) error
	// Sources are the changes that can be looked at beside those of the workers,
	// such as what has changed in the folder. Changes and ReviewChanges take the ID
	// of one.
	Sources       func(ctx context.Context) ([]Source, error)
	Changes       func(ctx context.Context, source string) (Diff, error)
	ReviewChanges func(ctx context.Context, source string, c Choice) <-chan Event
	// OwnReviews are the reviews that ReviewChanges has made, also before this start, the
	// newest first.
	OwnReviews func() ([]OwnReview, error)

	// Advice is what earlier workers of the project suggest for the next one.
	Advice func() (Advice, error)

	// Jobs is all that is at work now, also what was ordered in the chat or in another
	// window. The window follows each one with Watch by its ID, and shows and answers its
	// questions. It is asked every few seconds, so it must not take long.
	Jobs func() []WorkJob

	// Check runs the project's tests on the work of a run, or on the user's branch when
	// run is "". It ends with Finished also when they fail: Run.Check or LastCheck, which
	// is nil when there was none, says how they ended. CheckCommand is what would be run,
	// "" when nobody knows.
	Check        func(ctx context.Context, run string) <-chan Event
	LastCheck    func() (*TestRun, error)
	CheckCommand func() string

	// Goal is what the tasks are for. SaveNotes keeps the requirements and the design as
	// the user wrote them, both at once. ForgetGoal takes away all but the requirements.
	// Design lets an engine write the design, and ReviewPlan lets one look at the plan
	// before anything is built; what they wrote is in Goal then.
	Goal       func() (Goal, error)
	SaveNotes  func(requirements, design string) error
	ForgetGoal func() error
	Design     func(ctx context.Context, text string, files []File, c Choice) <-chan Event
	ReviewPlan func(ctx context.Context, c Choice) <-chan Event

	// Leftovers is what ended work still has on the disk; it may take seconds.
	// RemoveLeftovers takes that away: the folders, with branches also the branches, and
	// with lose also those whose work is nowhere else.
	Leftovers       func(ctx context.Context) ([]Leftover, error)
	RemoveLeftovers func(ctx context.Context, ids []string, branches, lose bool) (Removed, error)
	// Branches are those that no worker here made. Bring puts one into the list of the
	// runs, as finished work.
	Branches func(ctx context.Context) ([]Branch, error)
	Bring    func(ctx context.Context, branch string) error
	// BranchesHeld says in a sentence or two which work Branches leaves out now, and why, such
	// as that an older Marshal is still open and can go on with it; "" when there is none.
	BranchesHeld func(ctx context.Context) (string, error)
	// BranchChanges is what one of the Branches has changed. Without it a branch shows its
	// changes only when it was taken in.
	BranchChanges func(ctx context.Context, branch string) (Diff, error)
}

// Said is something that Marshal has to say and that belongs to no reply. It stands on a card
// until the user puts it away.
type Said struct {
	// Forgotten marks the explanation after Forget. Show it before older notices.
	Forgotten bool
	// ID names it, so that it can change: the next one with this ID takes its place, and one
	// with Gone takes it away, because it is not true any more. What the user has put away
	// does not come back by a change, but it can after a Gone. "" for one that never changes.
	ID   string
	Text string // one or two sentences
	More string // the rest, such as a list with one thing in a line, or ""
	// Opens is the page that a click on the card opens, "" for none. Which says what is to be
	// shown there. The card stays, since looking settles nothing.
	Opens SaidPage
	Which string
	Gone  bool
}

// SaidPage is a page that a card of Marshal can lead to.
type SaidPage string

const (
	SaidSettings SaidPage = "settings"
	// SaidBranch shows one branch, whose name is in Which, and takes it in by a click there.
	// Without a name it lists all that can be taken in.
	SaidBranch SaidPage = "branch"
)

// WorkJob is something that is at work now.
type WorkJob struct {
	ID      string // for Watch, StopJob and AnswerJob
	What    string // "plan", "build", "review", "design" or "check"
	Run     string // the run it is about, or ""
	Title   string
	Started time.Time
	Asks    string // ID of the first question that waits for the user, "" when none does
	// With is who does it, as it was ordered; empty for "check" and when it is not known.
	With Choice
	Mode Permission // the permission mode its engine has now; empty: not known
	// Waits says why nobody works at it now, such as that it waits for the first yes or for a
	// free place; "" while somebody does. Then it is not counted as at work.
	Waits  string
	Paused bool // the user has paused it
}

// OwnReview is a review of changes that no worker made. ID and Name are those of the Source.
type OwnReview struct {
	ID, Name string
	Review   Review
}

// Goal is what the tasks are for.
type Goal struct {
	Orders               []string // what was planned, the oldest first
	Requirements, Design string
	Review               *Review // what an engine found in the plan, or nil
}

// Leftover is what one ended piece of work still has on the disk.
type Leftover struct {
	ID, Title string
	State     RunState // "" for a folder of no run
	Ended     time.Time
	Folder    bool
	Size      int64 // of the folder, in bytes
	Branch    string
	Merged    bool // the user's branch has all of it
	Commits   bool // without the branch its work is lost
	Older     bool // it belongs to an earlier Marshal: it is shown, and never removed here
}

// Removed is what RemoveLeftovers did.
type Removed struct {
	Folders, Branches int
	Freed             int64    // bytes
	Kept              []string // one sentence for each that stayed
}

// Branch is one that no worker here made. Title is that of its last commit, Ahead how
// many commits it has that the user's branch has not.
type Branch struct {
	Name, Title string
	At          time.Time
	Ahead       int
}

// Arrangement is what one task waits for and keeps to. After and Shares are IDs of
// tasks; Shares are the others that name one of its Files too.
type Arrangement struct {
	Task                 string
	After, Files, Shares []string
	// Claimed says that the Marshal in the chat does the task itself. When a worker is
	// started for it all the same, that one has it.
	Claimed bool
}

// Account is an account of an engine. Name is for the user, such as its email.
type Account struct{ ID, Name string }

// Advice is what earlier workers suggest. It is only told, and chosen with a click.
type Advice struct {
	Minutes    int // how long a worker may work; 0 when there is nothing to suggest
	MinutesWhy string
	Engine     string // its ID; "" when there is nothing to suggest
	EngineWhy  string
}

// Source is a set of changes that can be looked at.
type Source struct{ ID, Name, Note string }

// Function is one entry of the page Functions. ID is "plan", "build", "review"
// or "deliver".
type Function struct {
	ID, Name, Does string
	Ready          bool
	Why            string           // one sentence when it is not ready
	NeedsIdentity  bool             // preparation requires an identity even without preset names
	GitNames       []QuestionChoice // available Git identities when preparation needs a name
	Prepare        *Preparation     // calls Prepare, or PrepareAs with one of GitNames
}

// Preparation is a click that makes a function ready, with what it does to the
// user's folder in one sentence.
type Preparation struct{ Button, Does string }

// Task is one piece of work. Do is what is to be done, Done how one sees it.
type Task struct{ ID, Title, Do, Done string }

// RunState is how far a run is.
type RunState string

const (
	RunRunning  RunState = "running"
	RunFinished RunState = "finished"
	RunStopped  RunState = "stopped"
	RunFailed   RunState = "failed"
	RunAccepted RunState = "accepted"
	RunDeclined RunState = "declined"
)

// Run is one worker with its task. Its ID is the Job of its events.
type Run struct {
	Conversation   string     // conversation that ordered the work, empty for work outside a conversation
	Decision       string     // opaque version of the work shown with a choice
	TreeCheck      *TreeCheck // with RunRunning, Refused and First describe the repair in progress
	Connections    []TreeJoin
	CanUndoJoin    bool
	Joining        bool // the connection is still being written
	ID             string
	Task           Task
	Engine, Model  string
	State          RunState
	Why            string // one sentence for a run that failed or was cut off
	Started, Ended time.Time
	Branch, Into   string  // the worker's branch, and the one it is merged into, "" for the present one
	Button         *Button // the click that helps after a failure, or nil; given back through Press
	Report         string  // what the worker wrote
	Review         *Review // the last one, or nil

	Effort              string // its name
	TokensIn, TokensOut int    // 0 is not known
	Files               int    // how many it has changed, 0 also when that is not known
	Added, Removed      int    // lines
	Conflict            bool   // the last merge met other changes at the same places
	Empty               bool   // it has ended and changed nothing, so there is nothing to merge
	GoneOn              bool   // a later run goes on from this one, so this one waits for nobody
	Next                string // ID of the newest version, "" when it is not known
	From                string // ID of the run it goes on from, or "": while it runs, that one does not wait for the user
	Settled             bool   // it met a limit, but waits for nobody any more, as when its task was built anew
	CutOff              bool   // it is stopped because Marshal itself ended, by accident or not, before the worker did
	takenUp             bool   // such a one runs now
	triedAgain          bool   // another run went on from this one or did its task anew, whatever came of that
	// Dropped is what is in the user's branch and would go with a merge of this work, after
	// a worker had brought the two together.
	Dropped []Dropped
	// InTheWay are the user's own files in no commit that keep this work from being merged.
	InTheWay  []string
	Asks      bool   // with RunRunning: the user has not said yes to its start, so nothing is done yet
	Paused    bool   // with RunRunning: the user has paused it
	Still     bool   // with RunRunning: nothing comes from it and no step of it is under way; see Work.SendAgain
	Open      bool   // with RunRunning: its session stays open for more words, see Work.Reopen
	Reviewing bool   // a review of it runs now
	Reopens   bool   // it has ended, and its own session can be opened again
	Warning   string // one sentence, such as that it has said nothing for long

	Mode        Permission // the permission mode its engine has, or had last; empty: not known
	ReviewWhy   string     // why the last review did not come to its end, or ""
	Check       *TestRun   // the last run of the project's tests on it, or nil
	Limit       *UsedUp    // set when it failed because a limit is used up
	AccountGone bool       // the chosen account is no longer available

	accounts []Account // see Work.Accounts
}

// Dropped are lines of the user in one file; none for a file that has no lines to show.
type Dropped struct {
	Path  string
	Lines []string
}

// TestRun is one run of the project's tests. State is "passed", "failed" or
// anything else for tests that did not run, which is never shown as passed.
type TestRun struct {
	Command, State string
	Why            string // one sentence, "" when they passed
	Output         string // the end of what they printed
	At             time.Time
	Took           time.Duration
}

// Review is what a reviewer found; no findings means that nothing is wrong.
type Review struct {
	Engine, Model string
	At            time.Time
	Findings      []Finding
}

// Finding is one thing that is wrong. Serious is "high", "medium", "low" or "".
type Finding struct{ Place, Wrong, Serious string }

// Diff is what a run changed.
type Diff struct{ Files []Changed }

// Changed is one changed file.
type Changed struct {
	Path, Was      string // Was: the earlier path of a renamed file, or ""
	Change         string // "added", "changed", "deleted" or "renamed"
	Added, Removed int
	Binary         bool
	Lines          []DiffLine
}

// DiffLine is one line of a changed file; a number is 0 on the side where it is not.
type DiffLine struct {
	Kind     string // "same", "added" or "removed"
	Old, New int
	Text     string
}

// Delivery says where the work is now. Into is "" when it was not merged. It can
// be set together with an error: then the work is merged and something else failed.
type Delivery struct {
	Branch, Into string
	Note         string // after a decline: what became of the folder of a new branch, or empty
}

// Memory is what Marshal remembers of this project, and what waits for the user's
// yes or no. Without Search there is no page of the memories.
type Memory struct {
	// Waiting is asked at the start, after every reply and at each WaitingChanged. The
	// list counts also when there is an error.
	Waiting func() ([]Candidate, error)
	// WaitingChanged signals that Waiting has another answer now, until ctx ends: a memory
	// can be proposed or decided in another window. It may be nil.
	WaitingChanged func(ctx context.Context) <-chan struct{}
	// ChooseSeen checks both the proposal and the displayed replacement target.
	// seen, here and below, is the Changed of the
	// memory as the user saw it: when it was changed since, nothing is done and the error
	// says so. The text of its errors is shown, and of those of all others but Search.
	ChooseSeen func(id, choice string, seen time.Time, replaces string, replacedAt time.Time) error

	// Search returns the memories that are kept and fit the text, all for "".
	Search func(text string) ([]Remembered, error)
	// Add keeps a memory that the user has written; it does not wait.
	Add func(title, body, kind string) error

	// All that follows may be nil. why may be "".
	EditSeen func(id, title, body, kind string, seen time.Time) error
	Forget   func(id, why string, seen time.Time) error
	// Stays says in whole sentences what a Forget does with the saved copies, and where the
	// words of the memory can still be after it. It is asked when the user is asked whether to forget one.
	Stays     func() string
	TellAgain func(id string, seen time.Time) error
	// History is what happened to a memory, the oldest first. BringBack gives it the
	// Before of the step with this At again.
	History   func(id string) ([]MemoryStep, error)
	BringBack func(id string, at time.Time) error
	// Gone are the memories that were dropped or forgotten, the last one first.
	Gone func() ([]MemoryGone, error)
	// WriteFile gives all kept memories as a file, for another project. LookInFile says
	// what is in such a file, and TakeFromFile keeps those with these IDs and says how
	// many are new. The window itself writes and reads the file.
	WriteFile    func() (name string, content []byte, err error)
	LookInFile   func(content []byte) ([]MemoryInFile, error)
	TakeFromFile func(content []byte, ids []string) (int, error)
	// NotTold lists whose work which engine is not told of when a conversation begins.
	// Tell changes one of these, or for every reader when reader is "".
	NotTold func() ([]NotTold, error)
	Tell    func(reader, author string, told bool) error
}

// MemoryText is what a memory says, or said once.
type MemoryText struct{ Title, Body, Kind string }

// MemoryStep is one thing that happened to a memory. What is "proposed", "kept",
// "changed", "replaced", "brought back", "taken over" or "from a file".
type MemoryStep struct {
	What   string
	At     time.Time
	By     string      // as in Remembered
	Before *MemoryText // what it said until then; nil when the text stayed
}

// MemoryGone is what stays of a memory that was dropped or forgotten.
type MemoryGone struct {
	Title, Kind string // the title is empty when it was forgotten
	Kept        bool   // false: it was only proposed
	Why         string // the user's reason, or ""
	At          time.Time
}

// MemoryInFile is one memory in a file.
type MemoryInFile struct {
	ID, Title, Body, Kind string
	Known                 bool // the project has it already
}

// NotTold: what the engine Author did is not told to the engine Reader, or to none when
// Reader is "". Both are IDs.
type NotTold struct{ Reader, Author string }

// Copies are the saved copies of what Marshal keeps about this project. Without List
// there is no page of them; each of the others may be nil. The text of the errors is
// shown.
type Copies struct {
	// List are the copies, the newest first, and how many cannot be read.
	List func() (all []SavedCopy, unreadable int, err error)
	Save func() error
	// Check reads a copy through and says what is wrong with it.
	Check  func(id string) error
	Remove func(id string) error
	// Restore puts a copy in the place of what is kept now, which is saved as a copy first.
	// Without an error Marshal starts anew a moment later: this window ends, and the next
	// one tells how it went. It may be nil: then a copy cannot be brought back here.
	Restore func(id string) error
	// Open gives a copy as one file, which the window writes where the user wants it, and
	// Take adds such a file to the list. The window closes what Open gives.
	Open func(id string) (name string, content io.ReadCloser, err error)
	Take func(from io.Reader) error
}

// SavedCopy is one saved copy.
type SavedCopy struct {
	ID     string
	Made   time.Time
	Name   string // of the project's folder then
	Same   bool   // it is of this project
	Safety bool   // made by itself before another one was brought back
	Size   int64  // bytes
}

// Remembered is a memory that is kept. Its kind is "decision", "fact",
// "preference" or "warning".
type Remembered struct {
	Withheld        bool
	ID, Title, Body string
	Kind            string
	By              string // who proposed it, in a word for the user, or ""
	Made, Changed   time.Time
}

// Candidate is one memory that waits. The window shows them one after the other.
type Candidate struct {
	ID, Title, Body string
	Kind            string // a word for the user, such as "decision"; or ""
	Choices         []QuestionChoice
	Replaces        *Remembered // the memory whose place it takes when it is kept, or nil
	Changed         time.Time   // for ChooseSeen
}

// Install is the first use, updates and reports. The text of its errors is shown,
// so it is one plain sentence.
type Install struct {
	Uninstall func() error // after confirmation, including removal of local reports

	Version  func() string
	FirstUse func(ctx context.Context) []Check
	// OpenFolder goes on in another project folder, chosen by the user. Afterwards
	// the window asks for the project, the engines and FirstUse again. Without it
	// a check with a Step has no button.
	OpenFolder    func(ctx context.Context, folder string) error
	LookForUpdate func(ctx context.Context) Update
	// NewVersion is asked once, in the background at the start. A newer one gets a
	// button on the empty first screen, and nothing else is said. It may be nil.
	NewVersion    func(ctx context.Context) Update
	InstallUpdate func(ctx context.Context, version string) <-chan UpdateLine
	PrepareReport func(words, contact string) (Report, error)
	SendReport    func(ctx context.Context, id string) Outcome
	// KeepReport writes a prepared report to a file and sends nothing; it can still be
	// sent afterwards. EarlierReports tells what became of the last ones, the newest
	// first. Inventory lists what Marshal uses on this computer; it is asked when its
	// page is opened and at each "Look again". Each may be nil.
	KeepReport     func(id string) Outcome
	EarlierReports func() []EarlierReport
	Inventory      func(ctx context.Context) []InventoryLine
	// Crashed is asked in the background at the start, and again after an answer.
	Crashed     func(ctx context.Context) (*CrashQuestion, *Outcome)
	AnswerCrash func(ctx context.Context, question, choice string) Outcome
	// SaveGitName tells Git the name and the email that commits of this project get. It
	// may be nil: then a CheckButton with StepGitName is not shown.
	SaveGitName func(ctx context.Context, name, email string) error
}

// Check is one thing Marshal needs on this computer or in this folder.
type Check struct {
	Name     string
	Ready    bool
	Sentence string       // what is missing
	Button   *CheckButton // nil when Ready
	// Ways are checks of which one is enough, each with its own button. They are
	// shown under the check, whose own button is left out then.
	Ways []Check
	// CanWait says that Marshal works without it: it is told on the page of the checks
	// only, and not before the first message.
	CanWait bool
}

// InventoryLine is one thing on this computer that Marshal uses.
type InventoryLine struct {
	Name, Value string
	From        string // where the value was read, or ""
	Problem     string // one sentence when it is not as Marshal needs it, or ""
	Button      *CheckButton
}

// EarlierReport is what became of a report.
type EarlierReport struct {
	At       time.Time
	About    string // its first words
	Sentence string
	Sent     bool
	File     string // where it is, or ""
}

// CheckButton is the one click that helps. Web is a page for the browser. Step is
// StepGitName, or anything else to let the user choose another project folder.
type CheckButton struct{ Label, Web, Step string }

// StepGitName asks for the name and the email for Git, and calls Install.SaveGitName.
const StepGitName = "git-name"

// Update is the answer to the question for a newer Marshal.
type Update struct {
	Newer         bool
	Version, Page string
	Sentence      string
	Failed        bool
}

// UpdateLine is one line of an update; the last one is Done or Failed.
type UpdateLine struct {
	Line         string
	Done, Failed bool
}

// ReportField is one line of a report, as it will be sent.
type ReportField struct{ Name, Value string }

// Report is a prepared report. Button is the text of the button that sends it.
type Report struct {
	ID     string
	Fields []ReportField
	Button string
}

// CrashQuestion asks whether the report of a crash may be sent.
type CrashQuestion struct {
	ID, Sentence string
	Fields       []ReportField
	Choices      []QuestionChoice
}

// Outcome is what became of a report. File is where it was written, or "".
type Outcome struct {
	Sentence string
	Sent     bool
	File     string
}

func (n Needs) check() error {
	if n.Send == nil || n.AnswerIn == nil || n.Conversations == nil || n.OpenConversation == nil ||
		n.Engines == nil || n.Project == nil || n.WebAddress == nil {
		return errors.New("the terminal window is not connected to the rest of Marshal")
	}
	q := n.Queue
	connected := q.List != nil || q.Add != nil || q.Change != nil || q.Move != nil || q.Remove != nil || q.SendNow != nil || q.GoOn != nil
	if connected && (q.List == nil || q.Add == nil || q.Change == nil || q.Move == nil || q.Remove == nil || q.SendNow == nil) {
		return errors.New("the terminal window is connected with a part of the waiting messages only")
	}
	if (n.SendAgain == nil) != (n.Leave == nil) || (n.Work.Arranged == nil) != (n.Work.Arrange == nil) ||
		(n.Work.Reopen == nil) != (n.Work.LetFinish == nil) {
		return errors.New("the terminal window is connected with one half of what belongs together")
	}
	return nil
}
