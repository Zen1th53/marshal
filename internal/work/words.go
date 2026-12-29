package work

import (
	"context"
	"time"
)

// Needs is what this branch needs from outside.
type Needs struct {
	// Tree reads the current project choice and the complete architecture protocol. Without
	// this connection, ordinary projects keep their original workflow.
	Tree func() (held bool, rule string, err error)
	// BranchProtocol describes the worker boundary using the project tree protocol.
	BranchProtocol func(folder, card string, orderedFiles []string) string
	// Resolve finds one pre-created head, preserving any pinned reference.
	// Return ErrBranchDeferred only for an explicit choice to postpone growth.
	// When the user has to be asked, AsksPlace of this ctx does so in the work itself.
	Resolve func(context.Context, Task) (TreeHead, error)
	// OpenWorker rechecks the reference in the actual copy, binds lookup to it
	// and gives the worker the permissions selected for its isolated copy.
	OpenWorker func(context.Context, Opening, TreeHead) (Session, error)
	// CheckTree checks the entire diff against the folder and tree rules.
	// At delivery also verify the reference against the current target.
	// Return a sentence for unclear results, TreeFindings for rule breaks,
	// and other errors only when the check itself could not be completed.
	CheckTree func(context.Context, TreeChange) (unclear string, err error)
	// CanCheckTree reports whether a worker's own tree check can say something: there is an
	// accepted map to compare the code with. Without it no worker is told to run that check.
	CanCheckTree func() bool
	// AcceptedBreaks records the violations present in an accepted merge.
	AcceptedBreaks func(context.Context, TreeChange, TreeFindings) error
	// FollowTree refreshes the map after delivery, including merges ordered in chat.
	FollowTree func(context.Context) error
	// DropBranch takes the folder of a branch that was grown for work out of the project, and its name
	// out of the card above it. It does so only while the folder holds nothing but what was made when it
	// grew; else, and for a branch that was not grown so, all three are empty. The files are named from
	// the project's folder, and Head commits them. Without it a declined branch leaves its folder there.
	DropBranch func(context.Context, TreeHead) (gone, changed []string, err error)
	Engine     Engine
	Store      Store
	// Folder is the absolute path of the project's folder.
	Folder string
	// WorkersFolder is an absolute path outside every project, where the workers'
	// folders are made. Empty means .marshal-worktrees in the user's home.
	WorkersFolder string
	// Start says which engine, model and effort are used where an order leaves
	// them empty. It is asked at each such order and may take a moment. It may be
	// nil; then an order without an engine ends with a plain sentence.
	Start func() EngineChoice

	// Conversation tells how a conversation goes on now: its open session when it has one,
	// else what its next message goes out with. known is false for one that is not there;
	// then the user is asked before a worker starts. It is asked at every order from
	// a conversation of ToolsFor and by StepTitle, so it must return at once and must not
	// ask the engine: its session can be locked by whoever asks for the title.
	Conversation func(id string) (now Conversation, known bool)

	// Everything below may be nil.

	// Worker says which model and effort a worker gets where the order leaves them
	// empty; engine is the ordered one, or empty. What it leaves empty comes from
	// Start.
	Worker func(engine string) EngineChoice
	// Rules are the user's limits for workers. It is asked at every build. Without
	// it UsualRules count.
	Rules func() Rules
	// Known is what an engine should know before it starts, for example the kept
	// memories that fit the task. It is put into the message as it is.
	Known func(task string) string
	// MayTell reports whether an engine may be told words of earlier work now: an order, a
	// report, a review, a failure. said is when the oldest of them was written, zero when
	// that is not known. It is asked each time anew, from any goroutine, must not wait and
	// must not call this head. False leaves these words out and keeps the rest. Return
	// false when the permission cannot be read. Without it everything may be told.
	MayTell func(said time.Time, texts ...string) bool
	// ReplyLanguage returns the current kept preference for replies, or empty.
	// It is independent of which memories match the task.
	ReplyLanguage func() string
	// StartMode is the permission mode that the settings have for an engine, for a worker
	// whose order names none, and for work that is ordered in a conversation with another
	// engine than its own. It is empty when
	// that is not known; then Opening.Mode is empty too.
	StartMode func(engine string) Mode
	// Titles are the names of an engine and one of its models for the screen; "" leaves
	// the ID.
	Titles func(engine, model string) (engineTitle, modelTitle string)
	// Engines names the engines that an order in the chat can name.
	Engines func() []Named
	// Happened is told of every start and end of work here, and of every merge. It
	// is called from any goroutine and must not wait.
	Happened func(Happening)
	// Awake keeps a Mac from falling asleep by itself while an engine or a test works
	// here. It starts a program of the system, so leave it false in a test.
	Awake bool
}

// Rules are limits for workers. In each of them 0 means: no limit.
type Rules struct {
	AtOnce      int            // how many workers run at the same time; the others wait for a place
	PerEngine   map[string]int // the same for one engine, by the name an order has; one that is not in it has no limit of its own
	Minutes     int            // how long a worker may work; the time it waits for the user does not count
	Silent      int            // after how many minutes without a sign of life the user is told
	TestCommand string         // how the project's tests are run; empty: not said
}

// Named is an engine: the name that an order has, and the one for the screen.
type Named struct{ ID, Name string }

// Role says what a session is opened for.
type Role string

const (
	Planner  Role = "plan"
	Worker   Role = "build"
	Reviewer Role = "review"
	Designer Role = "design"
)

// Opening is an engine session to open.
type Opening struct {
	Role   Role
	Folder string // where it works; mostly not the project's own folder
	Engine EngineChoice
	// Account is the ReworkOrder.Account that this work goes on with; empty: that of the settings.
	Account string
	// Mode is the permission mode to open it in. It counts before that of the settings,
	// which is meant when its ID is empty.
	Mode Mode
	// Say takes plain lines while the opening takes long, for example during an
	// installation. They become Progress events. It never waits, is never nil, and can be
	// called from any goroutine.
	Say func(line string)
	// Env are variables (NAME=value) that the commands of the engine get beside the
	// usual ones; they count before those of the same name. They lead a worker's tools
	// to caches that it may write. Empty for the other roles.
	Env []string
	// Resume is a Key of an earlier session in the same Folder, to go on with it, or
	// empty. When the engine does not have it any more, the error is a *Failure with
	// Gone, and nothing else is opened instead.
	Resume string
}

// Happening is one thing that happened here.
type Happening struct {
	Run          string // run ID for routing, empty when no run is involved
	Conversation string // conversation of the order or, for a merge, the tool call
	What         string // "plan", "build", "review", "design", "check", "join", "merge" or "decline"
	Title        string // the name of the task; empty when there is none
	// Text is how it is: "started", "finished", "stopped", "failed: " and a sentence,
	// "has to wait: " and a sentence for a merge that needs another choice of the user first
	// or whose connection is made again, or
	// "ended before it was done, because Marshal was closed." A worker that the user is
	// asked about first begins with "waits for Start or Not now.", and then "started" or
	// "was not started, because you chose Not now." follows.
	Text string
	// Chat says that nobody else can tell of it: it was ordered in the chat, goes on by
	// itself after a restart, or is a build or a review that an earlier Marshal could not
	// end because it was killed.
	Chat bool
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

// Mode is a permission mode, in the engine's own words. This branch only tells it.
type Mode struct {
	ID   string
	Name string // for the screen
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

// Failure is an error of OpenFor that one click can repair. Text is
// one plain sentence.
type Failure struct {
	Text        string
	Button      *Button
	Limit       *Limit // set when a used-up limit is the reason
	AccountGone bool   // the chosen account is no longer available
	Gone        bool   // the engine does not have the session of Opening.Resume any more
}

// Limit says that an allowance of the engine's account is used up. The work can go
// on after it with a ReworkOrder: with another Engine, or with NotBefore a few
// seconds after Until.
type Limit struct {
	Until   time.Time // when it is free again; zero when the engine does not tell
	Engine  string    // whose limit it is, as in an order; left empty it is filled in here
	Account string    // which account of it, in the words of who told it; may be empty
	Model   bool      // only the model is used up, so another one of the same engine can go on
}

func (f *Failure) Error() string { return f.Text }

// Engine reaches an engine. The text of an error from OpenFor and of a Failed event
// is shown to the user, so it is one plain sentence. The error may be a *Failure.
type Engine struct {
	// OpenFor opens a session. The context may end after it has returned; the session
	// lives until Close.
	OpenFor func(ctx context.Context, o Opening) (Session, error)
	// Mode is the permission mode that a session is in now, or the empty one when that
	// is not known. It may be nil. It is asked often, from any goroutine, also while the
	// session is being closed, and must not wait.
	Mode func(s Session) Mode
	// Key names a session so that Opening.Resume can go on with it later, also after a
	// restart, or is empty. It may be nil; then no ended worker can be opened again. It
	// is asked once a session is open and before it is closed, and must not wait.
	Key func(s Session) string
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
	Kind string // starts with "work-"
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
	TextPiece    EventKind = "text"      // Text, to be appended to the reply
	Thinking     EventKind = "thinking"  // On, and Text when the engine tells its thoughts
	ActivityStep EventKind = "activity"  // Activity; the same ID again means a new state
	Withdrawn    EventKind = "withdrawn" // Question.ID is no longer open
	Asked        EventKind = "question"  // Question, answered through Head.Answer
	Finished     EventKind = "finished"  // Facts; Stopped when the user stopped it
	Failed       EventKind = "failed"    // Text is one plain sentence; Button when one click helps

	// Progress is a plain line, in Text, about what happens before the reply can
	// come, such as an installation. A new line replaces the one before it, and
	// any other event ends it. It is not saved.
	Progress EventKind = "progress"

	// ModeIs says in Mode which permission mode the engine of this work is in: once
	// it is open, and after each change. It comes only when Engine.Mode is there, and
	// Engine.Send never gives it. It is not saved; Run.Mode is.
	ModeIs EventKind = "mode"

	// ToDo is the engine's own list of what there is to do, and Helpers are the helpers
	// that it gave work to, each in Steps and each time the whole list. Engine.Send
	// never gives Helpers: this branch makes it from the activities that are one.
	ToDo    EventKind = "todo"
	Helpers EventKind = "helpers"
)

// Event is one event of a reply. The engine leaves Job empty.
type Event struct {
	Kind        EventKind
	Job         string // set on every event of this branch: for Stop and Answer
	Text        string
	On          bool
	Activity    Activity
	Question    Question
	Facts       Facts
	Stopped     bool
	Button      *Button // only with Failed; nil when no click helps
	Mode        Mode    // only with ModeIs
	Limit       *Limit  // only with Failed; nil when no limit is the reason
	AccountGone bool    // the chosen account is no longer available
	Steps       []Step  // only with ToDo and Helpers; an empty list takes the one before away
	Review      *Review // only with Finished of a review: what it found
	Design      string  // only with Finished of a design: the whole of it, as Goal.Design
	Closed      bool    // with Stopped: the user did not stop it, Marshal was closed
	// Found is only with a TextPiece of a review whose Text puts into words what Review
	// tells again at the end: one finding, or an empty list where the Text says that
	// nothing is wrong. A window that shows findings by themselves leaves that Text out.
	// It is nil with every other piece.
	Found []Finding
}

// Step is one line of ToDo or Helpers.
type Step struct {
	Title string
	State ActivityState
}

// ActivityState is how far an activity is.
type ActivityState string

const (
	ActivityStarted ActivityState = "started"
	ActivityDone    ActivityState = "done"
	ActivityFailed  ActivityState = "failed"
	ActivityWaits   ActivityState = "waits" // only of a Step: it has not begun
)

// Activity is one use of a tool, or a step Marshal takes itself.
type Activity struct {
	ID    string
	Title string
	State ActivityState

	Took time.Duration // how long an ended one ran; 0 when not known
	// Output is what an ended command printed. Cut says that its beginning is missing;
	// with an empty Output all of it was left out, because the worker printed very much.
	Output string
	Cut    bool
	Why    string // why it failed, in one sentence; empty when not told
	// Change is what an ended one changed in files, or empty: lines that begin with "- ", "+ "
	// or two spaces, with the path of the file over each change. A line in brackets at its
	// end, or in its place, says that something was left out.
	Change string
	// Helper marks a helper that the engine gave work to. Of is the ID of the helper
	// that does this, or empty when the engine does it itself or does not tell.
	Helper bool
	Of     string
}

// Question waits for one click.
type Question struct {
	ID     string
	Text   string
	Reason string // why the engine asks, in its own words, so not a fact; mostly empty
	// Plan is what the question asks a yes to, as Markdown to be read before the answer,
	// or empty. Text may have the same as plain lines under its first one.
	Plan    string
	Choices []Choice
	At      time.Time // when it was asked; filled in here
}

// Choice is one possible answer.
type Choice struct {
	ID    string
	Label string
	No    bool // it refuses or skips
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
	NeedsIdentity bool // Git needs a name or email before Prepare can commit.
	Button        string
	Does          string
}

// Task is one piece of work for one worker. A task that was not planned needs
// only a Title or a Do.
type Task struct {
	Head      string // one tree address, "." for root, empty to resolve from the order
	Reference string // opaque lookup reference, never displayed
	ID        string
	Title     string
	Do        string // what is to be done
	Done      string // how one sees that it is done
	// Said is when these words were written. It is kept with the task list; leave it empty.
	Said time.Time `json:",omitzero"`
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

	After   []string // the IDs of the tasks whose work has to be merged before this one starts
	Files   []string // the files it should keep to; empty when nobody said
	Claimed bool     // reserved in chat until released or sent to a worker
	Shares  []string // the IDs of other tasks that are not done and name one of its Files
}

// PlanOrder is an order to split into tasks.
type PlanOrder struct {
	Reference string // original selection shared by tasks on different heads
	Text      string
	Files     []File
	Engine    EngineChoice
	// Mode is the permission mode to work in, one of the engine that the order names; empty:
	// that of the settings for the engine.
	Mode  Mode
	Terms Terms // leave it empty
}

// BuildOrder gives one task to one new worker.
type BuildOrder struct {
	Origin string // ordering page or window, such as "tasks", "functions" or "terminal"
	Task   Task
	Engine EngineChoice
	Mode   Mode // as PlanOrder.Mode
	// NotBefore lets it wait until then, for example until a limit is free again.
	NotBefore time.Time
	Then      Then
	// Talk lets the worker wait for the user's words after each answer, from its start;
	// see Head.Talk.
	Talk bool
	// AfterRun lets it wait until the work of that run, or a later version of it, is
	// merged. When that work is put aside, this one does not start.
	AfterRun string
	Terms    Terms // leave it empty

	said    time.Time // when the words of the task were written, for work that goes on
	same    bool      // see ReworkOrder.Same
	account string    // see ReworkOrder.Account
}

// Then is what follows by itself when a worker has finished well.
type Then struct {
	Review   bool
	Reviewer EngineChoice
	Merge    bool  // offer Accept after the work or a clean review
	Terms    Terms // of the review; leave it empty
}

// ReworkOrder lets a new worker go on with the work of a run that has ended. It
// starts from what is there. After a merge it starts from the user's branch.
type ReworkOrder struct {
	decision string
	Run      string
	Note     string // what the user wants changed; may be empty
	Findings bool   // give it what the last review and the last check found
	Solve    bool   // bring in the user's branch and let the worker solve the conflicts
	// Same goes on in the worker's own session, which knows everything that was said
	// and done in it, and in its own folder. With Talk the user takes that conversation
	// over. Where Run.Reopens is false, or the engine does not have the session any
	// more, a new session gets the report instead, as without Same.
	Same bool
	Talk bool // as in BuildOrder
	// Engine may be another one than before. Left empty, it is the one of the run.
	Engine EngineChoice
	// Mode is as PlanOrder.Mode; but empty, with the engine of the run, it is the Mode of the run.
	Mode Mode
	// Account is the account of the engine to go on with, by its ID, for example when that of
	// the run has met its limit. Nothing here changes it by itself: the user chooses it. Left
	// empty, it is that of the run when the engine stays the same, else that of the settings;
	// so name the usual one too when the user chooses it.
	Account   string
	NotBefore time.Time
	Then      Then
	Terms     Terms // leave it empty
}

// ReviewOrder gives the work of a run to a new reviewer.
type ReviewOrder struct {
	Run    string
	Engine EngineChoice
	Mode   Mode  // as PlanOrder.Mode
	Merge  bool  // offer Accept after a clean review
	Terms  Terms // leave it empty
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

// RepairChoice labels the actions for a result with tree violations.
type RepairChoice struct{ Accept, Fix, Decline string }

// Run is one worker with its task. Its ID is the Job of its events.
type Run struct {
	connecting bool // a connection is in progress in a live Marshal
	// When the words were written; see kept.
	said, began, reviewSaid time.Time
	leftOut                 bool   // words are left out of it for an engine
	Origin                  string // ordering page or window, empty for older runs
	Conversation            string // ordering conversation for merge notices, empty for work started outside chat

	Decision    string        `json:"-"` // opaque version returned by Runs and SavedRuns for Decide
	Repair      *RepairChoice `json:"-"`
	Breaks      TreeFindings  // rule violations in the displayed result
	Unclear     string        // what the tree check could not establish
	CanUndoJoin bool          `json:"-"` // the window can offer to choose again
	Connection  *Connection   // pending choice for Join, nil once answered
	Builds      *Built        // whether the user's branch still builds with the work alone, nil when not compiled; Why begins with its sentence when it does not, and Connected says it of a connection
	Connected   *Connected    // what the last try to connect came to, nil before one
	Join        []string      // requests for the joiner, separate from the worker's changes
	ID          string
	Task        Task
	Engine      string       // for the screen once the engine has told its name, before that as in Ordered
	Model       string       // the one that really worked, by its name; before that as in Ordered
	Ordered     EngineChoice // what it was started with, as in an order; what is empty was the engine's usual one
	State       RunState
	Why         string  // for a run that failed or was cut off, and for one that waits when a later try to go on with it failed or was cut off
	Button      *Button // the click that helps after a failure, or nil
	Limit       *Limit  // set when it failed because a limit is used up
	AccountGone bool    // the chosen account is no longer available
	Started     time.Time
	Ended       time.Time // zero while it runs
	Branch      string    // the worker's branch
	Into        string    // the user's branch it is merged into; empty: the one open then
	Report      string    // what the worker wrote, as plain text; files are named relative to the project
	Review      *Review   // the last review, or nil

	Mode                Mode          // the permission mode the worker has, or had last, and before its session is open the one it will begin in; empty: not known, so show none and not that of a conversation
	Account             string        // the one that was chosen for it, as ReworkOrder.Account; empty: that of the settings
	Effort              string        // as it was ordered
	TokensIn, TokensOut int64         // 0 when not known
	Took                time.Duration // the time the engine needed; 0 when not known
	Files               int           // how many files it changed
	Added, Removed      int           // lines
	Closed              bool          // with RunStopped: the user did not stop it, Marshal was closed; false in a run of an earlier version
	Through             bool          // the worker came to its end by itself; stays after a merge; false in a run of an earlier version
	CutAt               int           // it was ended after so many minutes, the longest the user lets one work; else 0
	Empty               bool          // it ended, also by a stop, and changed nothing, so there is nothing to merge
	Commit              string        // the last commit of its branch when it ended; empty when it never got one; for other branches, not for a screen
	// Base is the commit that its work began from: what is between Base and Commit is
	// the work, also after a merge. A run that goes on from an earlier one has the Base
	// of the whole work, as its Diff. It counts only when Commit is there.
	Base string

	From string // the run it goes on from, or empty
	Next string // the last run that goes on from this one, or empty
	Note string // what the user wrote for it when it was sent back
	// Conflict are the files in which the last merge was refused, because the user's branch
	// has other changes at the same places. A ReworkOrder with Solve helps. When it is
	// empty no worker can repair a refused merge, so offer none.
	Conflict []string
	// InTheWay are the user's own files, with changes in no commit, for which a merge would
	// be refused as things are now. It is there before any Accept, so say it without
	// claiming that one was refused, and it goes when the user has settled it. Offer both
	// OwnCommit and OwnAside with Head.Decide then, each as one click, but only where Accept is offered
	// too: a run keeps this after a decline and beside a newer one. When neither would
	// help, it is empty and Why says it.
	InTheWay []string
	// Newer is the run that has this work in a later version, or empty. Then this one is
	// history: it waits for no word of the user and needs no buttons, and when it is
	// accepted, it was merged as a part of that one. For work that was stopped, failed or
	// was declined, Newer can itself have ended so: go on from that one. Next can name one
	// that came to nothing.
	Newer string
	// Wants says for what this run waits for the user, or is empty. Count and list what
	// waits by it alone, in every window. For WantsAccount, WantsLimit or WantsCut, use a
	// ReworkOrder to go on. Head.Decide with accept false puts it aside, and then it waits no longer.
	Wants Wanted
	// Dropped is what is in the user's branch and this work would take out of it, after a
	// worker had brought the two together. Why says it in one sentence as long as the
	// user has not decided.
	Dropped []Dropped
	Reopens bool   // its own session can be opened again; see ReworkOrder.Same
	Follow  string // one sentence about what was to follow by itself: a review or a merge
	Folder  string // after a decline: one sentence about what became of the folder of a new branch, or empty; Why has it too
	Brought bool   // no worker made it: the user brought in the branch

	Reviewing bool   // a review of it runs now
	ReviewWhy string // why the last review did not come to its end, or empty
	Check     *Check // the last run of the tests on it, or nil

	// Only while it runs here:
	Waits    string    // why it has not started yet or does not go on, or empty
	Asks     bool      // the user has not said Yes to its start, so nothing is being built; Question asks it
	Question *Question // what the worker asks the user; the first one when there are several
	Silent   bool      // longer without a sign of life than Rules.Silent
	Still    time.Time // since when nothing at all came from the worker and no step of it is under way; zero while it works or waits. Then offer Head.SendAgain, and do not say that it writes
	Talk     bool      // it waits for the user's words after each answer; see Head.Talk
	Paused   bool      // the user has paused it; Waits says so too. See Head.Pause
}

// Connected is what the last try to connect a branch came to. Show it before an Accept: a
// connection is made by an engine, which can say itself what it left open.
type Connected struct {
	Failed  string     // why nothing was connected; of the rest only Said can be there then
	Said    string     // what the engine that was to connect it wrote at the end, as plain text; after a failure mostly its reason
	Same    bool       // the project had the connection already, so nothing was changed
	Again   bool       // an Accept found that the destination had changed, and Marshal made the connection again by itself
	Also    []string   // files that no request names; they would not build without their change, as the compiler said
	Allowed []string   // files that the user let the engine change when it asked during the connection
	Left    []string   // what a tool had left behind in the project, such as a cache; it is no part of the connection
	Built   CheckState // whether the project with the connection still builds; passed only when all code of the change was compiled
	Why     string     // one sentence about Built; empty when it builds
	Output  string     // what the compiler printed when it does not
}

// CheckState is how the tests ended.
type CheckState string

const (
	CheckPassed CheckState = "passed"
	CheckFailed CheckState = "failed"
	CheckNotRun CheckState = "not run" // nothing was tested; never to be read as passed
)

// Check is one run of the project's tests. It holds back no merge.
type Check struct {
	Command string
	State   CheckState
	Why     string // one sentence; empty when they passed
	Output  string // the end of what they printed
	At      time.Time
	Took    time.Duration
}

// Review is what a reviewer found. No findings means that nothing is wrong.
type Review struct {
	EngineID string // as in an order; empty in a review of an earlier version
	Engine   string // for the screen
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
