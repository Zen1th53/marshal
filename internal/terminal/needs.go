package terminal

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Needs is everything the window needs from outside. All of it is called away
// from the painting, so it may take its time. What may be nil says so. An error
// is never shown as it is: the window says in its own words what failed. Work and
// Install are the exception, and say so.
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

	// Follow gives the running turn of a conversation once more: first what has
	// come of it, then the rest, ended like the stream of Send. false when none
	// runs any more. The end of ctx ends only the following. Without it a turn
	// that runs elsewhere is named, but not shown.
	Follow func(ctx context.Context, conversation string) (<-chan Event, bool)
	// StopReply stops the running turn of a conversation, for a turn that this
	// window only follows. Without it such a turn has no Stop here.
	StopReply func(ctx context.Context, conversation string) error
	// ProgressInReply says that the replies carry their own Progress events. What
	// comes through Head.Progress is then shown only for the list of engines.
	ProgressInReply bool

	// News tells what goes on in the conversations, whichever window began it:
	// first one ReplyBegan (or ReplyAsks) for each reply that is coming now, then
	// each change, until ctx ends. With it a reply of another window is shown
	// without opening its conversation again, and a question that waits in another
	// conversation gets a button. When the stream closes earlier it is asked for
	// again. It may be nil.
	News func(ctx context.Context) <-chan News
	// Notices are sentences of Marshal that belong to no reply. They are asked for
	// once, at the start, and shown on a card until a click. It may be nil.
	Notices func(ctx context.Context) []string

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
	// Limits says in a few words what is left of the engine's limits, "" when it
	// is not known. It is asked at the start and after every reply. It may be nil.
	Limits func(ctx context.Context) string

	// Each of these may be left empty, as a whole or in parts. What is missing is
	// then said on its page.
	Settings Settings
	Work     Work
	Memory   Memory
	Install  Install
}

// NewsKind is what has happened in a conversation.
type NewsKind int

const (
	ReplyBegan  NewsKind = iota + 1 // a message was sent, its reply is coming
	ReplyAsks                       // a question waits for the user
	ReplyGoesOn                     // no question waits there any more
	ReplyEnded                      // the reply is finished, failed or stopped, and saved
)

// News is one thing that has happened in a conversation.
type News struct {
	Conversation string
	Kind         NewsKind
}

// Message is what the user sends and where it goes.
type Message struct {
	Text  string
	Files []File

	Conversation string // "" begins a new one
	// IDs the user has chosen, or that the opened conversation was held with. What
	// nobody chose is "": then the conversation goes on as in its last message, and
	// a new one begins with what is usual.
	Engine, Model, Effort string
	// Permission is the ID of the engine's permission mode: the chosen one, or after
	// a change of the engine the one that engine begins in. Engine is then set too.
	// "" says that neither was done in this conversation: it goes on as it was.
	Permission string
}

// File is a file that goes with a message.
type File struct{ Path, Name string }

// EventKind is the kind of an event of a reply.
type EventKind int

const (
	TextPiece         EventKind = iota + 1 // Text is to be appended to the answer
	Thinking                               // On, and Text when the engine shows its thinking
	Activity                               // Title and State of one use of a tool
	Question                               // QuestionID, Text and Choices
	Finished                               // Facts; the last event
	Failed                                 // Text is one plain sentence, and Button can be set; the last event
	Progress                               // Text says what is done before the reply can begin; "" takes it away
	Context                                // Used and Size: how full the engine's memory of the conversation is
	Answered                               // QuestionID and Answer: somebody answered it; without Answer it is open again
	Note                                   // Text is one plain sentence about the engine that stays with the reply
	PermissionChanged                      // Permission: the engine itself went into another of its permission modes
)

// ActivityState is how far the use of a tool is.
type ActivityState int

const (
	ActivityStarted ActivityState = iota + 1
	ActivityDone
	ActivityFailed
	ActivityRefused // the user said no to it
)

// Event is one event of a reply; its kind says which fields count. An activity
// is started and ended under the same title.
type Event struct {
	Kind         EventKind
	Conversation string // the one it belongs to, on every event; the next message goes there
	Job          string // the job it belongs to, on every event of Work
	Text         string
	On           bool
	Title        string
	State        ActivityState
	QuestionID   string
	Choices      []QuestionChoice
	Answer       string // ID of the choice that was given, also with a Question that is answered already
	Facts        Facts
	Stopped      bool    // with Finished: somebody stopped the turn
	Used, Size   int     // tokens
	Button       *Button // nil when no click helps
	Permission   string  // ID of the permission mode the engine is in now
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

// saysNo also takes a label that begins with the word No, for as long as nobody
// sets No.
func (c QuestionChoice) saysNo() bool {
	word, _, _ := strings.Cut(strings.TrimSpace(c.Label), " ")
	return c.No || strings.TrimRight(word, ",.;:") == "No"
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
	Button     *Button        // of a failed reply, or nil
	Notes      []string       // of a reply: the sentences of its Note events
	Stopped    bool           // the user stopped this reply
	// Pieces are the reply in the order it came. With them Text and Activities
	// are not read.
	Pieces []PastPiece
	// Choice, on the user's message: what it was sent with. The last one is what
	// the next message goes to. When it is empty, that is left to Send. Its
	// Permission is the mode the conversation is in now, if the engine has changed
	// it since.
	Choice Choice
	// Running, on the user's message: its reply is still coming. The window asks
	// Follow for it.
	Running bool
}

// PastPiece is one piece of an earlier reply. Exactly one field is set.
type PastPiece struct {
	Text     string
	Activity *PastActivity
	Question *PastQuestion
}

// PastQuestion is a question that was asked, with the words of the answer, ""
// when none was given.
type PastQuestion struct {
	Text, Answer string
	No           bool // the answer said no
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
	// Permissions are the engine's own permission modes, in its order and with its
	// words. None means that they are not known: then nothing about them is shown.
	Permissions     []Permission
	UsualPermission string // ID of the one a new conversation begins in; "" when not known
}

// Permission is a permission mode of an engine: it decides what the engine asks
// about. About is the engine's one line on it, or "".
type Permission struct{ ID, Name, About string }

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
type Choice struct {
	EngineID, ModelID, Effort string
	// Permission is the ID of a permission mode. Only Past.Choice carries it: it
	// belongs to one conversation, so neither Engines, Choose nor Work use it.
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
	// Look tells how the window is to look: first as it is now, then each change,
	// until ctx ends. Without it the terminal's own colours count.
	Look func(ctx context.Context) <-chan Look
}

// Look is what the settings say about the window.
type Look struct {
	Appearance string // "dark", "light" or anything else for the terminal's own colours
	// StatusLine is what the last line shows, in order, of "project", "engine",
	// "turn", "context", "limits" and "clock". What is not known is left out.
	StatusLine []string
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
	Functions func(ctx context.Context) []Function
	Prepare   func(ctx context.Context) error // the click on Function.Prepare
	Plan      func(ctx context.Context, text string, files []File, c Choice) <-chan Event
	Tasks     func() ([]Task, error)
	TasksText func() (string, error)
	SaveTasks func(text string) ([]Task, error)
	Build     func(ctx context.Context, t Task, c Choice) <-chan Event
	Review    func(ctx context.Context, run string, c Choice) <-chan Event
	Runs      func() ([]Run, error)
	Watch     func(ctx context.Context, run string) (<-chan Event, bool)
	Diff      func(ctx context.Context, run string) (Diff, error)
	Accept    func(ctx context.Context, run string) (Delivery, error)
	Decline   func(ctx context.Context, run string) (Delivery, error)
	StopJob   func(job string)
	AnswerJob func(job, question, choice string) error
}

// Function is one entry of the page Functions. ID is "plan", "build", "review"
// or "deliver".
type Function struct {
	ID, Name, Does string
	Ready          bool
	Why            string       // one sentence when it is not ready
	Prepare        *Preparation // the one click that makes it ready, or nil; it calls Work.Prepare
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
type Diff struct {
	Files          []Changed
	Added, Removed int
}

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
type Delivery struct{ Branch, Into string }

// Memory is the memories that wait for the user's yes or no.
type Memory struct {
	// Waiting is asked at the start and after every reply. The list counts also
	// when there is an error.
	Waiting func() ([]Candidate, error)
	Choose  func(id, choice string) error
}

// Candidate is one memory that waits. The window shows them one after the other.
type Candidate struct {
	ID, Title, Body string
	Kind            string // a word for the user, such as "decision"; or ""
	Choices         []QuestionChoice
}

// Install is the first use, updates and reports. The text of its errors is shown,
// so it is one plain sentence.
type Install struct {
	Version  func() string
	FirstUse func(ctx context.Context) []Check
	// OpenFolder goes on in another project folder, chosen by the user. Afterwards
	// the window asks for the project, the engines and FirstUse again. Without it
	// a check with a Step has no button.
	OpenFolder    func(ctx context.Context, folder string) error
	LookForUpdate func(ctx context.Context) Update
	InstallUpdate func(ctx context.Context, version string) <-chan UpdateLine
	PrepareReport func(words string) (Report, error)
	SendReport    func(ctx context.Context, id string) Outcome
	// Crashed is asked in the background at the start, and again after an answer.
	Crashed     func(ctx context.Context) (*CrashQuestion, *Outcome)
	AnswerCrash func(ctx context.Context, question, choice string) Outcome
}

// Check is one thing Marshal needs on this computer or in this folder.
type Check struct {
	Name     string
	Ready    bool
	Sentence string       // what is missing
	Button   *CheckButton // nil when Ready
}

// CheckButton is the one click that helps. Web is a page for the browser; Step,
// whatever it says, lets the user choose another project folder.
type CheckButton struct{ Label, Web, Step string }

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
	if n.Send == nil || n.Answer == nil && n.AnswerIn == nil || n.Conversations == nil || n.OpenConversation == nil ||
		n.Engines == nil || n.Project == nil || n.WebAddress == nil {
		return errors.New("the terminal window is not connected to the rest of Marshal")
	}
	return nil
}
