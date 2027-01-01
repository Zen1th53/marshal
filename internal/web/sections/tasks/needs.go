package tasks

import (
	"context"
	"strings"
	"time"
)

// Needs is what Functions, Tasks, Runs and Reviews need from outside. Each may be
// nil: then the section, or the button, is not offered. The contexts are those of
// the window and not of a page; the end of one stops the job, except in Watch.
type Needs struct {
	// JoinBranch checks that the same connection still waits on this run.
	JoinBranch func(ctx context.Context, run, join, decision string, connect bool) error
	UndoJoin   func(ctx context.Context, run, decision string) error
	Functions  func(ctx context.Context) []Function
	// Prepare is the button of a function that cannot be pressed yet.
	Prepare func(ctx context.Context) error
	// PrepareAs saves an identity in this repository and makes its first commit.
	PrepareAs func(ctx context.Context, name, email string) error

	// Plan splits a text into tasks.
	Plan  func(ctx context.Context, text string, files []File, with With) <-chan Event
	Tasks func() ([]Task, error)
	// TasksText and SaveTasks are for changing the tasks as one text.
	TasksText func() (text, revision string, err error)
	// SaveTasks compares the revision under the same lock as the write.
	SaveTasks func(text, revision string) ([]Task, error)

	// Build gives a task to a new worker. A free order has its Do and, on retry,
	// the saved order key ("place:" followed by the previous job ID).
	Build  func(ctx context.Context, task Task, with With) <-chan Event
	Review func(ctx context.Context, run string, with With) <-chan Event

	Runs func() ([]Run, error)
	// Watch follows a run that is on its way. It is false when it is not.
	Watch func(ctx context.Context, run string) (<-chan Event, bool)
	Diff  func(ctx context.Context, run string) (Diff, error)
	// Accept merges the work of a run, Decline leaves it on its own branch.
	Accept  func(ctx context.Context, run, conversation, decision string) (Delivery, error)
	Decline func(ctx context.Context, run, decision string) (Delivery, error)

	// Settle takes files of the user that are in no commit, and only these, out of the way
	// of a run that has them InTheWay: with a commit of their own on the
	// user's branch, or aside, so that they can be had back. It answers with one sentence
	// that says where they are now. The page then calls Accept again. Files can be new to Git,
	// or settled by the user meanwhile: nothing left to do is no error.
	Settle func(ctx context.Context, run, decision string, files []string, aside bool) (string, error)

	// FixTree checks the displayed decision and returns the findings and optional note to the same worker once.
	FixTree func(ctx context.Context, run, decision, note string) <-chan Event
	// GoOn lets a worker go on from what a run has already, on the run's branch:
	// after a stop or a failure, when the user sends the work back, or when it could
	// not be merged. note is what the worker is told, and may be empty; with may
	// name another engine than the one before. Empty is the one the run was ordered with.
	GoOn func(ctx context.Context, run, note string, with With) <-chan Event
	// GoOnAfter is GoOn for a run with a Limit: the worker begins at a moment shortly
	// after its end. Until then the new run has a Waits. Nil: only another engine is
	// offered while the limit holds.
	GoOnAfter func(ctx context.Context, run, note string, with With, at time.Time) <-chan Event
	// TellJob gives a worker the user's words while it works. It takes the Job of
	// an Event.
	TellJob func(job, text string) error
	// ChangePlan makes the plan anew after the user's comment on it.
	ChangePlan func(ctx context.Context, comment string, with With) <-chan Event
	// RemoveTask takes one task out of the plan or removes a restored order.
	RemoveTask func(task string) error
	// Arrange says for which tasks one waits, by their IDs, and to which files it
	// keeps. An empty list takes back what was said.
	Arrange func(task string, after, files []string) error
	// Drift compares the work of a run with the accepted map. False: there is no
	// accepted map to compare with.
	Drift func(ctx context.Context, run string) ([]Departure, bool, error)
	// OwnIn lists what was changed outside a run and can be looked at: the user's
	// folder, the open branch, the last commits. It is told the open conversation, or ""
	// before its first message, for what was changed since a moment of it. OwnDiff reads
	// one of them, and ReviewOwn lets an engine read it; the text of its events is the review.
	OwnIn     func(ctx context.Context, conversation string) ([]OwnChanges, error)
	OwnDiff   func(ctx context.Context, id string) (Diff, error)
	ReviewOwn func(ctx context.Context, id string, with With) <-chan Event
	// OwnReviews are the reviews of ReviewOwn that are kept, the newest first. Nil:
	// they are gone when Marshal closes.
	OwnReviews func() ([]OwnReview, error)
	// DefaultFor is what does one kind of work, "plan", "build", "review" or "design",
	// when the user chose nothing here. An empty engine, or nil, leaves it to the engine of
	// the open conversation.
	DefaultFor func(what string) With

	// Jobs is all that runs now, also what was ordered in the chat, which no window
	// follows yet. The page follows that with Watch, by its ID. It is asked every
	// few seconds, so it must not take long.
	Jobs func() []Job

	// Check runs the tests of the project: on the work of a run, or on the user's
	// branch when run is "". It ends with Finished also when the tests fail; then
	// Run.Check or LastCheck says how they ended. CheckCommand is what would be run.
	Check        func(ctx context.Context, run string) <-chan Event
	LastCheck    func() (*Check, error)
	CheckCommand func() string
	// Steps is what a worker did, also long after its end.
	Steps func(run string) ([]Event, error)
	// StopAll stops everything that runs, also what this page does not follow.
	StopAll func() int
	// AddTask puts one task at the end of the plan, ChangeTask changes the words of
	// the one with this ID.
	AddTask    func(task Task) error
	ChangeTask func(task Task) error
	// Talk lets a worker wait for the user's words after each answer, or not.
	Talk func(run string, on bool) error
	// Pause holds a running worker without ending it, or lets it go on. PauseAll does it
	// with all of them, and says with how many.
	Pause    func(run string, on bool) error
	PauseAll func(on bool) int
	// SendAgain ends the present answer of a worker that stands Still, and lets it go on in the
	// same session. Its error is a sentence for the user.
	SendAgain func(run string) error
	// Reopen goes on with an ended run that Reopens, in the worker's own session. The
	// worker then waits for the user's words after each answer, as with Talk.
	Reopen func(ctx context.Context, run, note string) <-chan Event
	// Advice is what earlier workers of the project suggest.
	Advice func() (Advice, error)

	// Goal is what the tasks are for. SaveNotes keeps what the user wrote there,
	// ForgetGoal takes away all but the requirements. Design lets an engine write
	// the design, and ReviewPlan lets one read the plan before anything is built;
	// what they wrote is then in Goal.
	Goal       func() (Goal, error)
	SaveNotes  func(requirements, design string) error
	ForgetGoal func() error
	Design     func(ctx context.Context, text string, files []File, with With) <-chan Event
	ReviewPlan func(ctx context.Context, with With) <-chan Event

	// Leftovers is what ended work still has on the disk; it may take seconds.
	// RemoveLeftovers takes that away: the folders, with branches also the
	// branches, and with lose also those whose work is nowhere else.
	Leftovers       func(ctx context.Context) ([]Leftover, error)
	RemoveLeftovers func(ctx context.Context, ids []string, branches, lose bool) (Removed, error)
	// Branches are those that no worker here made. Bring puts one into the list of
	// runs, as finished work.
	Branches func(ctx context.Context) ([]Branch, error)
	Bring    func(ctx context.Context, branch string) error
	// BranchesHeld says in a sentence or two which work Branches leaves out now, and why: an
	// older Marshal is open in this folder and can go on with it. Nil or empty: there is none.
	BranchesHeld func(ctx context.Context) (string, error)

	// StopJob and AnswerJob take the Job of an Event.
	StopJob   func(job string)
	AnswerJob func(job, question, choice string) error
	// AnswerJobWith answers the same question and applies a different worker
	// in one operation. An empty With leaves the proposed worker unchanged.
	AnswerJobWith func(job, question, choice string, with With) error
}

// InTheWay is the error of an Accept that would write over files of the user that are in
// no commit. Text is the whole sentence. It is told until Run.InTheWay names other files, or
// none.
type InTheWay struct {
	Files []string
	Text  string
}

func (e *InTheWay) Error() string { return e.Text }

// Advice is what earlier workers suggest. It is only told, and chosen with a press.
type Advice struct {
	Engine     string `json:"engine"` // empty when there is nothing to suggest
	EngineWhy  string `json:"engineWhy"`
	Minutes    int    `json:"minutes"` // how long a worker may work; 0 when there is nothing to suggest
	MinutesWhy string `json:"minutesWhy"`
}

// Job is something that runs now.
type Job struct {
	ID       string // for Watch, StopJob and AnswerJob
	What     string // "plan", "build", "review", "design" or "check"
	Run      string // the run it is about, or empty
	Title    string
	Chat     bool // it was ordered in the chat
	Started  time.Time
	Question *Question // what it asks the user now, or nil
	With     With      // who does it; empty when that is not known
}

// Mode is a permission mode by the name the engine gives it.
type Mode struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// The states of a Check.
const (
	CheckPassed = "passed"
	CheckFailed = "failed"
	CheckNotRun = "not run"
)

// Check is one run of the project's tests.
type Check struct {
	Command string        `json:"command"`
	State   string        `json:"state"`
	Why     string        `json:"why"`    // one sentence; empty when they passed
	Output  string        `json:"output"` // the end of what they printed
	At      time.Time     `json:"at"`
	Took    time.Duration `json:"-"`
}

// Goal is what the tasks are for.
type Goal struct {
	Orders       []string `json:"orders"` // what was planned, the oldest first
	Requirements string   `json:"requirements"`
	Design       string   `json:"design"`
	Review       *Review  `json:"review"` // what an engine found in the plan, or nil
	// DesignFor is the order that the design was written for; it may be empty.
	DesignFor string `json:"designFor"`
}

// Leftover is what one ended run still has on the disk.
type Leftover struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	State   string    `json:"state"` // of the run; empty for a folder of no run
	Ended   time.Time `json:"ended"`
	Folder  bool      `json:"folder"`
	Size    int64     `json:"size"` // of the folder, in bytes
	Branch  string    `json:"branch"`
	Merged  bool      `json:"merged"`  // the user's branch has all of it
	Commits bool      `json:"commits"` // without the branch its work is lost
	Older   bool      `json:"older"`   // an older Marshal needs it: it is shown and cannot go
}

// Removed is what RemoveLeftovers did.
type Removed struct {
	Folders  int      `json:"folders"`
	Branches int      `json:"branches"`
	Freed    int64    `json:"freed"`
	Kept     []string `json:"kept"` // one sentence for each that stayed
}

// Branch is one that no worker here made.
type Branch struct {
	Name  string    `json:"name"`
	Title string    `json:"title"` // of its last commit
	At    time.Time `json:"at"`
	Ahead int       `json:"ahead"` // commits that the user's branch does not have
}

// With is the engine that does the work. The page always names an engine; an
// empty model or effort is the engine's own default. Mode is the ID of the permission
// mode that the work has to run in, whatever the open conversation has. When it is empty,
// work that goes on with the same engine keeps the mode it had, and any other begins in
// the mode of Settings for its engine.
//
// Account is the ID of one of Run.Accounts, when the user chose it for work that goes on;
// the engine is then empty and stays that of the run. Otherwise it is empty.
type With struct{ Engine, Model, Effort, Mode, Account string }

// Modes are the permission modes of one engine.
type Modes struct {
	Set     string `json:"-"`   // the ID of the one that Settings give; empty when nothing was chosen there
	Now     string `json:"now"` // the ID of the one that work begins in when nothing is chosen here; empty is not known
	Options []Mode `json:"options"`
}

// name is what the engine calls a mode, or empty while that is not known.
func (m Modes) name(id string) string {
	for _, o := range m.Options {
		if o.ID == id {
			return o.Name
		}
	}
	return ""
}

// File is one attached file.
type File struct{ Path, Name string }

// Function is one entry of the list of functions.
type Function struct {
	ID      string      `json:"id"` // "plan", "build", "review" or "deliver"
	Name    string      `json:"name"`
	Does    string      `json:"does"`
	Ready   bool        `json:"ready"`
	Why     string      `json:"why"`     // one sentence when it cannot be pressed
	Prepare *Preparable `json:"prepare"` // makes it ready with one press; or nil
}

// Preparable is a button, and what it does to the user's folder.
type Preparable struct {
	NeedsIdentity bool   `json:"needsIdentity,omitempty"` // requires PrepareAs instead of Prepare
	Button        string `json:"button"`
	Does          string `json:"does"`
}

// Task is one piece of work.
type Task struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Do    string `json:"do"`
	Done  string `json:"done"` // how one sees that it is done
	// After are the IDs of the tasks that have to be taken in before, Files the
	// files it should keep to, and Shares the IDs of other open tasks that name one
	// of these files.
	After  []string `json:"after"`
	Files  []string `json:"files"`
	Shares []string `json:"shares"`
	// Claimed says that the Marshal in the chat does it itself. A worker can still be
	// started, and then has it.
	Claimed bool `json:"claimed"`
}

// Departure is one place where finished work is not as the accepted map says.
type Departure struct {
	Place   string `json:"place"` // a part or a file, by its name; may be empty
	Text    string `json:"text"`
	Unknown bool   `json:"unknown"` // it could not be checked
}

// OwnChanges is one entry of the list of changes outside a run.
type OwnChanges struct {
	ID    string `json:"id"`
	Name  string `json:"name"`  // such as "Your folder" or the subject of a commit
	About string `json:"about"` // a few words, such as "3 files, not committed"
}

// OwnReview is a kept review of changes outside a run.
type OwnReview struct {
	ID     string `json:"id"`   // of the OwnChanges
	Name   string `json:"name"` // as in OwnChanges
	Review Review `json:"review"`
}

// Step is one line of the engine's own list of what it does, or one of its
// helpers. State is "waits", "started", "done" or "failed".
type Step struct {
	Title string `json:"title"`
	State string `json:"state"`
}

// The kinds of an Event. A job ends with Finished or Failed.
const (
	TextPiece    = "text"     // Text is added to what the engine wrote
	Thinking     = "thinking" // On
	ActivityStep = "activity" // Activity; the same ID again is a new state of it
	Asked        = "question" // Question
	Progress     = "progress" // Text takes the place of the line before
	Finished     = "finished" // Stopped when the user stopped it
	Failed       = "failed"   // Text, and Button when a press helps
	ToDo         = "todo"     // Steps: the whole list anew
	Helpers      = "helpers"  // Steps: the whole list anew
	ModeIs       = "mode"     // Mode: the permission mode that the engine works in
	Answered     = "answered" // Question.ID was answered in another window with Answer
)

// Event is one event of a job. Job is set on every one; for a build it is the
// ID of the run.
type Event struct {
	Kind     string
	Job      string
	Text     string
	On       bool
	Activity Activity
	Question Question
	// Answer is with Answered: the ID of the choice. Empty: the answer before did not arrive, and
	// the question is open again.
	Answer string
	// Stopped with Failed means the user stopped the order before work began.
	Stopped bool
	// EndedByMarshal is with Stopped: Marshal was closed, the user did not stop it. Text
	// may say so in one sentence.
	EndedByMarshal bool
	// Left is with Failed: the user said not now, in whatever window, and nothing was started.
	// Text says so. That is no failure.
	Left   bool
	Button Button
	Steps  []Step
	Mode   Mode
	Review *Review // with Finished: what a review has found
	Design string  // with Finished of a design: the whole of it; it may be empty
}

// Activity is one use of a tool. State is "started", "done" or "failed".
type Activity struct {
	ID, Title, State string
	// Output is what a command has written until now, or the end of it. Cut says that
	// its beginning is missing; with an empty Output all of it was left out.
	Output string
	Cut    bool
	Took   time.Duration // how long an ended one ran; 0 is not known
	// Change is what an ended one changed in files, or empty: lines that begin with "- ",
	// "+ " or two spaces, with the path of the file over each change.
	Change string
}

// Question is answered with one press.
type Question struct {
	Withdrawn bool // An Asked event with just the ID takes this question back.
	ID        string
	Text      string
	Reason    string    // why the engine asks, in its own words; mostly empty
	Plan      string    // the plan it wants approved, whole, as Markdown; or empty
	At        time.Time // when it was asked. Zero: when the page heard of it
	Choices   []Choice
}

// Choice is one answer.
type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	No    bool   `json:"-"` // it refuses what was asked; a label that begins with "No" means it as well
}

func (c Choice) refuses() bool {
	word, _, _ := strings.Cut(strings.TrimSpace(c.Label), " ")
	return c.No || strings.TrimRight(word, ",.;:") == "No"
}

// Button opens a web address. Without a Title it is not shown.
type Button struct {
	Title   string `json:"title"`
	Address string `json:"address"`
}

// The states of a Run.
const (
	RunRunning  = "running"
	RunFinished = "finished"
	RunStopped  = "stopped"
	RunFailed   = "failed"
	RunAccepted = "accepted"
	RunDeclined = "declined"
)

// Run is one worker with its task.
type Run struct {
	Decision    string     `json:"-"` // version shown for a choice about this work
	Tree        *TreeCheck `json:"tree,omitempty"`
	Joining     bool       `json:"-"` // an engine is still writing the connection
	CanUndoJoin bool       `json:"-"`
	JoinID      string     `json:"-"`
	Join        string     `json:"join,omitempty"` // the proposed connection to an old file
	// Connected is what the engine that connected the branch wrote at its end. It can say what
	// that left open, so it is shown before an Accept. Empty after the connection was taken back.
	Connected string `json:"connected,omitempty"`

	ID     string `json:"id"`
	Task   Task   `json:"task"`
	Engine string `json:"engine"`
	Model  string `json:"model"`
	State  string `json:"state"`
	Why    string `json:"why"` // one sentence for a run that failed or was cut off
	// Unbuilt says that the user's branch builds now and would not after an Accept of this work, as
	// it stands with its connection. Why says what does not build. False is also: not known.
	Unbuilt bool      `json:"unbuilt"`
	Button  Button    `json:"button"`
	Started time.Time `json:"started"` // when work began, or the request time while waiting
	Ended   time.Time `json:"ended"`
	Branch  string    `json:"branch"`
	Into    string    `json:"into"`
	Report  string    `json:"report"`
	Review  *Review   `json:"review"` // the last one, or nil

	// What the work took. A zero is a figure that nobody told.
	Effort              string `json:"effort"`
	TokensIn, TokensOut int    `json:"-"`
	Added, Removed      int    `json:"-"` // lines

	Files     int      `json:"files"`     // how many it changed
	Mode      Mode     `json:"mode"`      // the permission mode of the worker; empty is not known
	Empty     bool     `json:"empty"`     // it ended and changed nothing
	Next      string   `json:"next"`      // the run that goes on from this one, or empty
	Conflict  []string `json:"conflict"`  // the files at which it could not be merged
	Follow    string   `json:"follow"`    // a sentence about what follows by itself
	Brought   bool     `json:"brought"`   // the user brought in the branch
	ReviewWhy string   `json:"reviewWhy"` // why the last review did not come to its end
	Check     *Check   `json:"check"`     // the last run of the tests on it, or nil
	Waits     string   `json:"waits"`     // why it has not started yet, or empty
	Talk      bool     `json:"talk"`      // it waits for the user's words after each answer
	Limit     *Limit   `json:"limit"`     // it failed because a limit was used up; or nil
	// AccountGone means the chosen account is no longer available.
	AccountGone bool `json:"accountGone"`
	// Accounts are the other accounts of the same engine that can go on with it now: they are
	// signed in and have something left. Set for a Limit or AccountGone.
	Accounts []Account `json:"accounts"`
	// Unchanged says that it went on from another run and left that work as it was.
	Unchanged bool `json:"-"`
	// AtLimit says that it met a limit and waits for the user to say how it goes on. It
	// can stay unset: then the page works it out from the runs.
	AtLimit bool `json:"-"`
	// CutOff says that the end of Marshal cut it off, and that nobody has gone on with it
	// or put it aside yet. It can stay unset: then the page works it out from the runs and
	// from a Why that begins with "Marshal was closed".
	CutOff bool `json:"-"`
	// InTheWay are the files of the user, in no commit, for which an Accept would be refused
	// now, or was refused last, until that is settled. The page says it before the press, in
	// every window and after a start. Settle has to take exactly these.
	InTheWay []string `json:"inTheWay"`

	Paused  bool `json:"paused"`  // the user holds it; Waits can say so too
	Reopens bool `json:"reopens"` // its own session can be opened again, see Needs.Reopen
	// Still is since when nothing has come from a running worker, while no step of it is under
	// way. Zero: it works, or it waits for the user.
	Still     time.Time `json:"-"`
	Reviewing bool      `json:"reviewing"` // a review of it runs now, in whatever window

	Dropped []Dropped `json:"dropped"` // what of the user's a merge would take away
}

// Dropped are the lines of the user's branch that a merge of a run would take out or
// rewrite.
type Dropped struct {
	Path  string   `json:"path"`
	Lines []string `json:"lines"` // the first ones; empty for a file without lines to show
}

// Limit is a used-up limit of an engine's account.
type Limit struct {
	Until   time.Time `json:"until"`  // when it is over; zero is not known
	Engine  string    `json:"engine"` // whose limit it is; empty is the engine of the run
	Account string    `json:"account"`
	Model   bool      `json:"model"` // another model of the same engine can go on
}

// Account is one account of an engine.
type Account struct {
	ID   string `json:"id"`   // for With; never empty, also not for the usual one
	Name string `json:"name"` // for a button
}

// Review is what a reviewer found. No findings: nothing is wrong.
type Review struct {
	Engine   string    `json:"engine"`
	Model    string    `json:"model"`
	At       time.Time `json:"at"`
	Findings []Finding `json:"findings"`
}

// Finding is one thing that is wrong.
type Finding struct {
	Place   string `json:"place"`
	Wrong   string `json:"wrong"`
	Serious string `json:"serious"` // "high", "medium", "low" or empty
}

// Diff is what a run changed.
type Diff struct {
	Files   []Changed `json:"files"`
	Added   int       `json:"added"`
	Removed int       `json:"removed"`
}

// Changed is one changed file.
type Changed struct {
	Path    string `json:"path"`
	Was     string `json:"was"`    // the earlier path of a renamed file
	Change  string `json:"change"` // "added", "changed", "deleted" or "renamed"
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Binary  bool   `json:"binary"`
	Lines   []Line `json:"lines"`
}

// Line is one line of a changed file. Kind is "same", "added" or "removed".
type Line struct {
	Kind string `json:"kind"`
	Old  int    `json:"old"`
	New  int    `json:"new"`
	Text string `json:"text"`
}

// Delivery says where the work is now.
type Delivery struct {
	Branch string `json:"branch"`
	Into   string `json:"into"` // empty after a decline
	Note   string `json:"note"` // after a decline: what became of the folder of a new branch, or empty
}

// TreeCheck keeps the first new finding beside the decision on a run.
type TreeCheck struct {
	Fixing           bool // one repair is underway on this running build
	Refused, Unclear bool
	First            string
	Findings         []TreeFinding
	Limits           []string
}

// Text includes the file and line where known.
type TreeFinding struct {
	Text              string
	Existing, Unknown bool
}
