package architecture

import (
	"context"
	"errors"
	"time"
)

// ErrNoMap says that nobody has drawn a map yet, ErrMapChanged that a choice was
// made on an earlier revision. The Needs return them, also wrapped, so that the
// page can tell them from a failure.
var (
	ErrNoMap      = errors.New("There is no map yet.")
	ErrMapChanged = errors.New("The map has changed since then. Choose again.")
)

// Needs is what the map needs from outside. Each may be nil: then the section,
// or the button, is not offered. The contexts are those of the window.
type Needs struct {
	// Indexed reports whether the code was read. Index reads it, only for a press.
	Indexed func() bool
	Index   func(ctx context.Context) <-chan IndexLine

	// Show draws one level. ErrNoMap is the empty state.
	Show    func(l Look) (Drawing, error)
	History func() ([]Revision, error)
	// ShowAt is Show for an earlier revision. Without it history is only a list.
	ShowAt func(revision int, l Look) (Drawing, error)
	// Restore makes an earlier revision the newest one again, as a new revision
	// that waits for the user's Accept.
	Restore func(revision int) error
	// Functions tells for each part, by its ID, how far its functions are. "" is
	// what belongs to no part. It is asked whenever the map is read.
	Functions func() (map[string][]PartFunction, error)
	// Logic are the drawings of what happens step by step. It is asked whenever the
	// map is read.
	Logic func() ([]Course, error)
	// CreateWith draws a new map after the user's wish, which may be empty, by the engine
	// and the model that the page names: those of the open conversation. An empty Engine
	// leaves it to the Marshal. Answer answers a question in it.
	CreateWith func(ctx context.Context, wish string, who Builder) <-chan Event
	Answer     func(question, choice string) error
	Accept     func(revision int, digest string) error

	// Point turns a choice on the map into exact places. Its text goes with the
	// next message.
	Point   func(ctx context.Context, s Selection, sentence string) (Pointed, error)
	Conform func(ctx context.Context, commit string) (Report, error)

	// Find, Uses and Search look a text up in the code, Related a file.
	Find     func(ctx context.Context, text string, offset int) (Answer, error)
	Uses     func(ctx context.Context, text string, offset int) (Answer, error)
	Search   func(ctx context.Context, text string, offset int) (Answer, error)
	Related  func(ctx context.Context, file string, offset int) (Answer, error)
	Overview func(ctx context.Context, offset int) (Answer, error)
	Lines    func(file string, from, to int) (Place, error)

	// ReadPartWith asks an engine what happens in a part, by its ID; Functions and Logic
	// tell it after the end. Its questions go to Answer. It is not asked while a map
	// is drawn. Inside says when that was done last; false when it never was.
	ReadPartWith func(ctx context.Context, part string, who Builder) <-chan Event
	Inside       func(part string) (PartRead, bool, error)
	// Files names the files of a part, by its ID, on the newest map: with those of the
	// parts in it, or its own alone.
	Files func(part string, own bool) ([]string, error)
	// LastReport is the last answer of Conform, also after a restart; false when
	// there is none. It is asked whenever the map is read.
	LastReport func(ctx context.Context) (Report, bool, error)
	// Problems are the differences that Conform has found since the first time, with
	// how each stands. PlanProblem marks one as to be mended, or no longer.
	Problems    func() ([]Problem, error)
	PlanProblem func(id string, planned bool) error
	// Builders tells who was chosen to build a part, by its ID; ChooseBuilder keeps
	// a choice, and an empty one takes it away.
	Builders      func() (map[string]Builder, error)
	ChooseBuilder func(part string, who Builder) error
}

// PartRead says when an engine read what happens in a part.
type PartRead struct {
	Made time.Time
	Old  bool // files of the part have changed since
}

// The states of a Problem.
const (
	ProblemOpen    = "open"
	ProblemPlanned = "planned"
	ProblemFixed   = "fixed"
)

// Problem is a difference that is followed from one comparison to the next.
type Problem struct {
	ID      string
	Finding Finding
	State   string
	Since   time.Time
}

// Builder is who builds a part. An empty field is left to the Marshal.
type Builder struct {
	Engine string `json:"engine"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// IndexLine is one line while the code is read. The last one is Finished or Failed.
type IndexLine struct {
	Text             string
	Done, Total      int // files
	Finished, Failed bool
}

// Look says which level is wanted.
type Look struct {
	Inside string // the part whose inner parts are drawn; "" is the top
}

// Drawing is one level of the map.
type Drawing struct {
	Revision int
	Digest   string
	Title    string
	Accepted bool
	Parts    []Box
	Lines    []Line
	Areas    []Area
}

// Box is a part as it is drawn.
type Box struct {
	ID, Name, Does string
	Files          int // with those of the parts in it
	Inner          int // how many parts are directly in it
}

// Line is a line between two boxes of a level.
type Line struct {
	ID, From, To, Label string
	Stated              bool // somebody said so; the code does not show it
}

// Area is a named group of parts on a level.
type Area struct {
	ID, Name string
	Parts    []string
}

// Revision is one entry of the history.
type Revision struct {
	Number   int    `json:"number"`
	Made     string `json:"made"` // RFC 3339
	Why      string `json:"why"`
	Engine   string `json:"engine"` // who drew it, for the screen; both may be empty
	Model    string `json:"model"`
	Accepted bool   `json:"accepted"`
	Parts    int    `json:"parts"`
	Lines    int    `json:"lines"`
}

// PartFunction is one thing that a part does.
type PartFunction struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"` // "works", "partial", "stub", "dead" or "unknown"
}

// Course is one drawing of what happens step by step, under a name of its own.
type Course struct {
	Name  string
	Parts []string // the IDs of the parts it goes through
	Steps []CourseStep
	Ways  []CourseWay
}

// CourseStep is one step. Its ID is its own within the course.
type CourseStep struct {
	ID, Name string
	Kind     string // such as "decision", in plain words; may be empty
	Who      string // who does it; may be empty
}

// CourseWay leads from one step to another.
type CourseWay struct {
	From, To string
	When     string // may be empty
}

// The kinds of an Event. A drawing ends with Finished or Failed.
const (
	TextPiece    = "text"
	Thinking     = "thinking" // On
	ActivityStep = "activity" // Activity; the same ID again is a new state of it
	Asked        = "question" // Question
	Progress     = "progress" // Text takes the place of the line before
	Finished     = "finished"
	Failed       = "failed" // Text, and Button when a press helps
)

// Event is one event while a map is drawn.
type Event struct {
	Kind     string
	Text     string
	On       bool
	Activity Activity
	Question Question
	Button   Button
}

// Activity is one use of a tool. State is "started", "done" or "failed".
type Activity struct{ ID, Title, State string }

// Question is answered with one press.
type Question struct {
	Withdrawn bool // An Asked event with just the ID takes this question back.
	ID, Text  string
	Reason    string // why the engine asks, in its own words; mostly empty
	// Plan is the plan that it wants approved, whole, as Markdown; Text is then only its
	// first line. Empty: it is no plan, or it stands in Text.
	Plan    string
	Choices []Choice
}

// Choice is one answer.
type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	No    bool   `json:"no"` // it refuses what was asked
}

// Button opens a web address. Without a Title it is not shown.
type Button struct {
	Title   string `json:"title"`
	Address string `json:"address"`
}

// The kinds of a Selection.
const (
	SelectPart = "part"
	SelectLine = "line"
	SelectArea = "area"
)

// Selection is what the user chose on the drawn map.
type Selection struct {
	// Run and Decision identify the work shown when choosing its place again.
	Run      string   `json:"run,omitempty"`
	Decision string   `json:"decision,omitempty"`
	Kind     string   `json:"kind"`
	ID       string   `json:"id"`    // of the part or the line
	Parts    []string `json:"parts"` // of an area: every part that it touches
	Lines    []string `json:"lines"` // of an area: every line in it
	Revision int      `json:"revision"`
	Digest   string   `json:"digest"`
}

// Pointed is what a selection stands for.
type Pointed struct {
	Text string   // goes in front of the user's next message
	Gone []string // files on the map that are no longer there
}

// Report says whether the code is as the accepted map says.
type Report struct {
	Matches  bool
	Findings []Finding
	Made     time.Time // zero is not known
	Old      bool      // the files or the accepted map have changed since
}

// Finding is one sentence about a place.
type Finding struct {
	Part, Line string // ids on the map; one of them may be set
	File       string
	At         int // a line of File, or 0
	Text       string
	Unknown    bool // it could not be checked
}

// Answer is one page of places.
type Answer struct {
	Places []Place `json:"places"`
	Total  int     `json:"total"`
	Next   int     `json:"next"` // the offset of the next page, or 0
	Note   string  `json:"note"`
}

// Place is one exact place in the code.
type Place struct {
	File string `json:"file"`
	From int    `json:"from"`
	To   int    `json:"to"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Text string `json:"text"`
	Cut  bool   `json:"cut"`
}
