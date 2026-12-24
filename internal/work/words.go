package work

import (
	"context"
	"time"
)

// Needs is what this branch needs from outside.
type Needs struct {
	Engine Engine
	Store  Store
	// Folder is the absolute path of the project's folder.
	Folder string
	// WorkersFolder is an absolute path outside every project, where the workers'
	// folders are made. Empty means .marshal-worktrees in the user's home.
	WorkersFolder string
	// Start says which engine, model and effort are used where an order leaves
	// them empty. It is asked at each such order and may take a moment. It may be
	// nil; then an order without an engine ends with a plain sentence.
	Start func() EngineChoice
}

// Session is an open engine session. This branch only hands it back.
type Session any

// EngineChoice is the engine the user chose. What is empty is taken from
// Needs.Start; a Model or Effort that is empty there too is the engine's own default.
type EngineChoice struct {
	Engine string
	Model  string
	Effort string
}

// Message is what an engine receives.
type Message struct {
	Text  string
	Files []File
}

// File is one attached file.
type File struct {
	Path string
	Name string
}

// Button is the one click that helps after a failure: it opens a web address.
type Button struct {
	Title   string
	Address string
}

// Failure is an error of Open or OpenTelling that one click can repair. Text is
// one plain sentence.
type Failure struct {
	Text   string
	Button *Button
}

func (f *Failure) Error() string { return f.Text }

// Engine reaches an engine. The text of an error from Open and of a Failed event
// is shown to the user, so it is one plain sentence. The error may be a *Failure.
type Engine struct {
	// Open opens a session that works in the given folder. The context may end
	// after Open has returned; the session lives until Close.
	Open func(ctx context.Context, folder string, c EngineChoice) (Session, error)
	// OpenTelling is Open, and says plain lines while it takes long, for example
	// during an installation. They become Progress events. say never waits, and it
	// can be called from any goroutine. When OpenTelling is set, Open is not used.
	OpenTelling func(ctx context.Context, folder string, c EngineChoice, say func(line string)) (Session, error)
	// Send starts one reply. The stream ends with one Finished or Failed and is
	// then closed, also after Cancel and when the context ends.
	Send func(ctx context.Context, s Session, m Message) <-chan Event
	// Answer passes the chosen choice of a question on.
	Answer func(s Session, question, choice string) error
	// Cancel asks the engine to end the running reply.
	Cancel func(s Session) error
	// Close returns when the session and every program it started have ended.
	Close func(s Session)
}

// Record is what the store keeps for this branch. Only this branch reads Data.
type Record struct {
	Kind string // "work-plan", "work-run" or "work-earlier"
	Key  string // a-z, 0-9 and "-"
	Time time.Time
	Data []byte
}

// Store keeps the records of the open project. Nothing is ever deleted here.
type Store struct {
	Save func(Record) error // replaces the record with the same kind and key
	Load func(kind, key string) (r Record, found bool, err error)
	List func(kind string) ([]Record, error) // in any order
}

// EventKind says what an Event is.
type EventKind string

const (
	TextPiece    EventKind = "text"     // Text, to be appended to the reply
	Thinking     EventKind = "thinking" // On, and Text when the engine tells its thoughts
	ActivityStep EventKind = "activity" // Activity; the same ID again means a new state
	Asked        EventKind = "question" // Question, answered through Head.Answer
	Finished     EventKind = "finished" // Facts; Stopped when the user stopped it
	Failed       EventKind = "failed"   // Text is one plain sentence; Button when one click helps

	// Progress is a plain line, in Text, about what happens before the reply can
	// come, such as an installation. A new line replaces the one before it, and
	// any other event ends it. It is not saved.
	Progress EventKind = "progress"
)

// Event is one event of a reply. The engine leaves Job empty.
type Event struct {
	Kind     EventKind
	Job      string // set on every event of this branch: for Stop and Answer
	Text     string
	On       bool
	Activity Activity
	Question Question
	Facts    Facts
	Stopped  bool
	Button   *Button // only with Failed; nil when no click helps
}

// ActivityState is how far an activity is.
type ActivityState string

const (
	ActivityStarted ActivityState = "started"
	ActivityDone    ActivityState = "done"
	ActivityFailed  ActivityState = "failed"
)

// Activity is one use of a tool, or a step Marshal takes itself.
type Activity struct {
	ID    string
	Title string
	State ActivityState
}

// Question waits for one click.
type Question struct {
	ID      string
	Text    string
	Choices []Choice
}

// Choice is one possible answer.
type Choice struct {
	ID    string
	Label string
}

// Facts is what is known about a finished reply. Tokens are 0 when not known.
type Facts struct {
	Engine    string // for the screen
	Model     string
	TokensIn  int64
	TokensOut int64
	Duration  time.Duration
}

// Function is one entry of the Functions list.
type Function struct {
	ID    string // "plan", "build", "review" or "deliver"
	Name  string
	Does  string
	Ready bool   // it can be pressed now
	Why   string // one sentence when it cannot
	// Prepare is the button that makes it ready, or nil. It is pressed with
	// Head.Prepare.
	Prepare *Preparation
}

// Preparation is what one click does to the user's folder so that a worker can
// start. Show Does beside the button.
type Preparation struct {
	Button string
	Does   string
}

// Task is one piece of work for one worker. A task that was not planned needs
// only a Title or a Do.
type Task struct {
	ID    string
	Title string
	Do    string // what is to be done
	Done  string // how one sees that it is done
}

// TaskState is how far a task of the list is.
type TaskState string

const (
	TaskOpen    TaskState = "open"    // a worker can be started for it
	TaskRunning TaskState = "running" // a worker is at it
	TaskWaits   TaskState = "waits"   // a worker has finished; its work waits for the user's word
	TaskDone    TaskState = "done"    // its work is merged; there is nothing more to build
)

// Planned is a task of the list with how far it is. Only a task that is
// TaskOpen offers Build.
type Planned struct {
	Task  Task
	State TaskState
	Run   string // the run that State speaks of, or the last one that brought nothing; empty when there was none
	Into  string // the branch that has the work; only with TaskDone
}

// PlanOrder is an order to split into tasks.
type PlanOrder struct {
	Text   string
	Files  []File
	Engine EngineChoice
}

// BuildOrder gives one task to one new worker.
type BuildOrder struct {
	Task   Task
	Engine EngineChoice
}

// ReviewOrder gives the work of a run to a new reviewer.
type ReviewOrder struct {
	Run    string
	Engine EngineChoice
}

// RunState is how far a run is.
type RunState string

const (
	Running     RunState = "running"
	RunFinished RunState = "finished"
	RunStopped  RunState = "stopped"
	RunFailed   RunState = "failed"
	RunAccepted RunState = "accepted" // merged into the user's branch
	RunDeclined RunState = "declined" // its branch is kept
)

// Run is one worker with its task. Its ID is the Job of its events.
type Run struct {
	ID      string
	Task    Task
	Engine  string
	Model   string
	State   RunState
	Why     string  // one sentence for a run that failed or was cut off
	Button  *Button // the click that helps after a failure, or nil
	Started time.Time
	Ended   time.Time // zero while it runs
	Branch  string    // the worker's branch
	Into    string    // the user's branch it is merged into; empty: the one open then
	Report  string    // what the worker wrote, as plain text; files are named relative to the project
	Review  *Review   // the last review, or nil
}

// Review is what a reviewer found. No findings means that nothing is wrong.
type Review struct {
	Engine   string
	Model    string
	At       time.Time
	Findings []Finding
}

// Finding is one thing that is wrong.
type Finding struct {
	Place   string // mostly a file with a line; empty when it is about the whole
	Wrong   string
	Serious string // "high", "medium", "low", or empty when not said
}

// Diff is what a run changed.
type Diff struct {
	Files          []Changed
	Added, Removed int
}

// Changed is one changed file.
type Changed struct {
	Path           string
	Was            string // the earlier path of a renamed file, or empty
	Change         string // "added", "changed", "deleted" or "renamed"
	Added, Removed int
	Binary         bool // it has no lines to show
	Lines          []Line
}

// Line is one line of a changed file.
type Line struct {
	Kind     string // "same", "added" or "removed"
	Old, New int    // its number before and after; 0 when it is not there
	Text     string
}

// Delivery says where the work is now.
type Delivery struct {
	Branch string // the worker's branch, which is always kept
	Into   string // the user's branch that has the work now; empty after a decline
}
