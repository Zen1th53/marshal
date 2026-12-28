package architecture

import (
	"context"
	"time"
)

// Needs is what this branch gets from outside for one project.
type Needs struct {
	Folder string // the user's project
	Keep   string // where the index and the map are kept; outside Folder, one for each project
	// ConverseWith sends a text to the engine that has to do the work, in Folder; it
	// gets no other one for the whole of one map or one part. It returns the reply
	// and the way back for the user's answers to the questions in it, with the
	// engine's own ids. CreateWith and StudyWith use it up to three times for one map,
	// ReadPartWith and PlanTreeWith up to twice; each text is complete in itself. Cancelling ctx stops
	// the reply. What happens before the reply can come in it as KindProgress. It may
	// be nil: then no map can be drawn and no part be read. A Worker without an engine
	// leaves the choice to the root.
	ConverseWith func(ctx context.Context, who Worker, text string) (events <-chan Event, answer func(question, choice string) error)
	// Who tells which engine and model draw a map or read a part when none is named:
	// those that the user chose. It is asked once for each piece of work. It may be nil.
	Who func() Worker
}

// Worker is the engine that draws a map or reads a part.
type Worker struct {
	Engine, Model, Effort string // ids; an empty Model or Effort is the engine's usual one
	EngineName, ModelName string // as the user reads them; empty when not known
}

// Progress is one line while the index is built. The last one has Finished or
// Failed; then the channel is closed.
type Progress struct {
	Text             string
	Done, Total      int // files
	Finished, Failed bool
}

// Page says where the wanted part of a long answer begins. It has 20 places.
type Page struct{ Offset int }

// Place is one exact place in the code.
type Place struct {
	File     string // relative to the project folder
	From, To int    // lines, counted from 1
	Name     string // what is there, or why the file is named
	Kind     string // "function", "method", "type", "const", "var", "test", "use", "line", "file", "folder", "lines"
	Text     string // the lines; for a folder, a sentence about it
	Cut      bool   // the place is longer than 200 lines and Text ends early
}

// Answer is one page of places.
type Answer struct {
	Places []Place
	Total  int
	Next   int    // Offset of the next page, or 0
	Note   string // a plain sentence about the limits of this answer, or ""
}

// Launch is what an engine must be given to start the lookup tools (MCP, stdio).
type Launch struct {
	Name    string
	Command string
	Args    []string
	Env     []string
}

// Map is one revision of the map.
type Map struct {
	AcceptedBreaks []AcceptedBreak
	imports        map[string]string
	Revision       int
	Digest         string
	Made           time.Time
	Accepted       bool
	Title          string
	Parts          []Part
	Lines          []Line
	Areas          []Area
}

// DrawnBy is the engine and the model that drew a map, as the engine itself told it
// afterwards, for the screen. It is empty when that is not known, as for a map of an
// earlier Marshal.
type DrawnBy struct{ Engine, Model string }

// Part is a piece of the project.
type Part struct {
	ID, Name, Does string
	Parent         string   // the part it lies in, or ""
	Files          []string // its own, without those of the parts in it
}

// Line says that one part uses another.
type Line struct {
	ID, From, To, Label string
	Stated              bool // somebody said so; the code read does not show it
	Package             bool // both parts are in one Go package, so it is a use inside it and no import
}

// Area is a named group of parts.
type Area struct {
	ID, Name string
	Parts    []string
}

// Revision is one entry of the map's history.
type Revision struct {
	Number   int
	Made     time.Time
	Why      string // the user's sentence, or what it was made for
	Accepted bool
	DrawnBy  DrawnBy
	Parts    int
	Lines    int
}

// Look selects one level of the map.
type Look struct {
	Inside string // the part whose inner parts are drawn; "" is the top
}

// Drawing is one level of the map, ready to be placed and drawn by a window.
type Drawing struct {
	AcceptedBreaks []AcceptedBreak
	Revision       int
	Digest         string
	Title          string
	Accepted       bool
	Parts          []Box
	Lines          []Edge
	Areas          []Group
}

// Box is a part as it is drawn.
type Box struct {
	ID, Name, Does string
	Files          int // with those of the parts in it
	Inner          int // how many parts are directly in it
}

// Edge is a line as it is drawn, between two boxes of this level.
type Edge struct {
	ID, From, To, Label string
	Stated              bool
	Package             bool // a use inside one Go package, no import
}

// Group is an area on this level, with the boxes that its parts are or lie in.
type Group struct {
	ID, Name string
	Parts    []string
}

// Selection is what the user chose on the drawn map.
type Selection struct {
	Kind     string   // "part", "line" or "area"
	ID       string   // of the part, line or named area
	Parts    []string // of an area: every part that it touches
	Lines    []string // of an area: every line that it crosses
	Revision int      // of the Drawing on which it was made
	Digest   string
}

// Pointed is what a selection stands for.
type Pointed struct {
	Gone []string // files on the map that are no longer in the project
	Text string   // the exact places, to put in front of the user's message
	// Reference goes with the text, in the message, the task and the worker's session:
	// a short key of the place as the user saw it. It is not for the screen. Only
	// ResolvePlace gives it.
	Reference string
	Branches  []string // addresses in the tree that the place touches, both ends of a line too
}

// Report says whether the code matches the accepted map.
type Report struct {
	Revision int
	Matches  bool
	Findings []Finding
	Made     time.Time
	Old      bool // LastReport only: files or the accepted map have changed since
}

// The states of a Problem.
const (
	ProblemOpen    = "open"
	ProblemPlanned = "planned" // the user marked it
	ProblemFixed   = "fixed"   // a later comparison no longer had it
)

// Problem is a difference that is followed from one comparison to the next.
type Problem struct {
	ID      string // for PlanProblem; not for a screen
	Finding Finding
	State   string
	Since   time.Time // the comparison that first had it
}

// Finding is one plain sentence about a place.
type Finding struct {
	Part, Line string // ids on the map; one of them may be set
	File       string
	At         int // a line of File, or 0
	Text       string
	Unknown    bool // this could not be checked; it is no difference
}

// Kind is the kind of an Event.
type Kind string

const (
	KindText      Kind = "text"
	KindThinking  Kind = "thinking"
	KindActivity  Kind = "activity"
	KindQuestion  Kind = "question"
	KindWithdrawn Kind = "withdrawn" // only Question.ID is set
	KindFinished  Kind = "finished"
	KindFailed    Kind = "failed"
	// KindProgress is one plain line, in Text, about what happens before the reply,
	// such as an adapter that is being installed. It takes the place of the line
	// before and is no part of the answer; an empty one of the engine's brings back
	// the line of this branch.
	KindProgress Kind = "progress"
)

// Event is one event of a reply, both of the engine's to this branch and of
// CreateWith's and ReadPartWith's to the user. The field named after the kind is set.
type Event struct {
	Kind Kind
	// Text is a piece to append for KindText, and one plain sentence for KindFailed and
	// KindProgress. For KindFinished it is mostly empty; it is a sentence for the user
	// when CreateWith ended without a new revision, because the same map was drawn again.
	Text     string
	Thinking Thinking
	Activity Activity
	Question Question
	Finished Finished
}

// Thinking tells that the engine thinks, or has stopped.
type Thinking struct {
	On   bool
	Text string
}

// Activity is a tool at work.
type Activity struct {
	ID, Title string
	State     string // "started", "done" or "failed"
}

// Question is asked by the engine while a map is drawn or a part is read.
// Project.Answer takes the click.
type Question struct {
	ID, Text string
	Reason   string // why the engine asks, in its own words, so it is no fact; mostly empty
	// Plan is the plan that the engine wants approved, whole, as Markdown; mostly empty.
	// Text can hold it too, as plain lines under its first one, so a window shows one
	// of the two.
	Plan    string
	Choices []Choice
}

// Choice is one click.
type Choice struct {
	ID, Label string
	No        bool // it refuses or skips
}

// Finished has the facts of a reply.
type Finished struct {
	ContinueChat        bool // PlanTreeWith declined or skipped planning. Answer the message normally.
	Engine, Model       string
	TokensIn, TokensOut int // 0 when not known
	Took                time.Duration
}

// Found is the answer to a search in the tree.
type Found struct {
	Matches []Candidate
	Choices []Choice // when several fit equally well: a button for each; the ID is that of the part
}

// Candidate is a part that may be meant, and what speaks for it.
type Candidate struct {
	ID, Name, Address, Evidence string
}
