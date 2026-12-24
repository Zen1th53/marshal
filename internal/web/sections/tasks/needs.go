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
	Functions func(ctx context.Context) []Function
	// Prepare is the button of a function that cannot be pressed yet.
	Prepare func(ctx context.Context) error

	// Plan splits a text into tasks.
	Plan  func(ctx context.Context, text string, files []File, with With) <-chan Event
	Tasks func() ([]Task, error)
	// TasksText and SaveTasks are for changing the tasks as one text.
	TasksText func() (string, error)
	SaveTasks func(text string) ([]Task, error)

	// Build gives a task to a new worker. A task that nobody planned has only a Do.
	Build  func(ctx context.Context, task Task, with With) <-chan Event
	Review func(ctx context.Context, run string, with With) <-chan Event

	Runs func() ([]Run, error)
	// Watch follows a run that is on its way. It is false when it is not.
	Watch func(ctx context.Context, run string) (<-chan Event, bool)
	Diff  func(ctx context.Context, run string) (Diff, error)
	// Accept merges the work of a run, Decline leaves it on its own branch.
	Accept  func(ctx context.Context, run string) (Delivery, error)
	Decline func(ctx context.Context, run string) (Delivery, error)

	// GoOn lets a worker go on from what a run has already, on the run's branch:
	// after a stop or a failure, when the user sends the work back, or when it could
	// not be merged. note is what the worker is told, and may be empty; with may
	// name another engine than the one before.
	GoOn func(ctx context.Context, run, note string, with With) <-chan Event
	// TellJob gives a worker the user's words while it works. It takes the Job of
	// an Event.
	TellJob func(job, text string) error
	// ChangePlan makes the plan anew after the user's comment on it.
	ChangePlan func(ctx context.Context, comment string, with With) <-chan Event
	// RemoveTask takes one task out of the plan.
	RemoveTask func(task string) error
	// Arrange says for which tasks one waits, by their IDs, and to which files it
	// keeps. An empty list takes back what was said.
	Arrange func(task string, after, files []string) error
	// Drift compares the work of a run with the accepted map. False: there is no
	// accepted map to compare with.
	Drift func(ctx context.Context, run string) ([]Departure, bool, error)
	// Own lists what was changed outside a run and can be looked at: the user's
	// folder, the open branch, the last commits. OwnDiff reads one of them, and
	// ReviewOwn lets an engine read it; the text of its events is the review.
	Own       func(ctx context.Context) ([]OwnChanges, error)
	OwnDiff   func(ctx context.Context, id string) (Diff, error)
	ReviewOwn func(ctx context.Context, id string, with With) <-chan Event
	// Default is what works when the user chose nothing here. An empty engine, or
	// nil, leaves it to the engine of the open conversation.
	Default func() With

	// StopJob and AnswerJob take the Job of an Event.
	StopJob   func(job string)
	AnswerJob func(job, question, choice string) error
}

// With is the engine that does the work. The page always names an engine; an
// empty model or effort is the engine's own default.
type With struct{ Engine, Model, Effort string }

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
	Button string `json:"button"`
	Does   string `json:"does"`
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
	Stopped  bool
	Button   Button
	Steps    []Step
}

// Activity is one use of a tool. State is "started", "done" or "failed".
type Activity struct {
	ID, Title, State string
	// Output is what a command has written until now, or the end of it.
	Output string
}

// Question is answered with one press.
type Question struct {
	ID      string
	Text    string
	Choices []Choice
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
	ID      string    `json:"id"`
	Task    Task      `json:"task"`
	Engine  string    `json:"engine"`
	Model   string    `json:"model"`
	State   string    `json:"state"`
	Why     string    `json:"why"` // one sentence for a run that failed or was cut off
	Button  Button    `json:"button"`
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended"`
	Branch  string    `json:"branch"`
	Into    string    `json:"into"`
	Report  string    `json:"report"`
	Review  *Review   `json:"review"` // the last one, or nil

	// What the work took. A zero is a figure that nobody told.
	Effort              string `json:"effort"`
	TokensIn, TokensOut int    `json:"-"`
	Added, Removed      int    `json:"-"` // lines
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
}
