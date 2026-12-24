package architecture

import (
	"context"
	"time"
)

// Needs is what this branch gets from outside for one project.
type Needs struct {
	Folder string // the user's project
	Keep   string // where the index and the map are kept; outside Folder, one for each project
	// Converse sends a text to an engine that works in Folder. It returns the reply
	// and the way back for the user's answers to the questions in it, with the
	// engine's own ids. Only Create uses it, up to three times for one map, and
	// ReadPart, up to twice; each text is complete in itself. Cancelling ctx stops
	// the reply. What happens before the reply can come in it as KindProgress. It may
	// be nil: then no map can be drawn and no part be read.
	Converse func(ctx context.Context, text string) (events <-chan Event, answer func(question, choice string) error)
	// ConverseWith is Converse with the engine that has to do it; it gets no other one
	// for the whole of one map or one part. It is used instead of Converse when it is
	// there. Without it nobody can be named to CreateWith and ReadPartWith. A Worker
	// without an engine leaves the choice to the root.
	ConverseWith func(ctx context.Context, who Worker, text string) (events <-chan Event, answer func(question, choice string) error)
	// Who tells which engine and model draw a map or read a part when none is named:
	// those that the user chose. It is asked once for each piece of work, and whenever
	// a window wants to say it before the start, so it must not wait long. It may be nil.
	Who func() Worker
	// Ask is the older form, without a way back for answers. It is used only when
	// Converse is nil.
	Ask func(ctx context.Context, text string) <-chan Event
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

// Page says which part of a long answer is wanted: at most 200 places, 20 when
// Limit is 0.
type Page struct{ Offset, Limit int }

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
	Revision int
	Digest   string
	Made     time.Time
	Why      string // the user's sentence, or what it was made for
	Accepted bool
	Title    string
	DrawnBy  DrawnBy
	Parts    []Part
	Lines    []Line
	Areas    []Area
}

// DrawnBy is the engine and the model that drew a map or read a part, as the engine
// itself told it afterwards, for the screen. It is empty for a map made by hand, one
// of an earlier Marshal, and one from before this was kept.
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
}

// Area is a named group of parts.
type Area struct {
	ID, Name string
	Parts    []string
}

// Revision is one entry of the map's history.
type Revision struct {
	Number   int
	Digest   string
	Made     time.Time
	Why      string
	Accepted bool
	DrawnBy  DrawnBy
	Parts    int
	Lines    int
}

// The layers of the map. One that is off is still seen on what is chosen.
const (
	LayerLines    = "lines"
	LayerAreas    = "areas"
	LayerProblems = "problems"
)

// Look says what the user looks at.
type Look struct {
	Inside string   // the part whose inner parts are drawn; "" is the top
	Layers []string // those that are on
	Chosen string   // the id of a part or a line, or ""
}

// Drawing is one level of the map, ready to be placed and drawn by a window.
type Drawing struct {
	Revision int
	Digest   string
	Title    string
	Accepted bool
	DrawnBy  DrawnBy
	Inside   string
	Path     []Step // from the top to Inside
	Layers   []Layer
	Parts    []Box
	Lines    []Edge
	Areas    []Group
	Beyond   []Exit // lines that leave this level
}

// Step is one part on the way down.
type Step struct{ ID, Name string }

// Layer is one switch.
type Layer struct {
	ID, Name string
	On       bool
}

// Box is a part as it is drawn.
type Box struct {
	ID, Name, Does string
	Files          int  // with those of the parts in it
	Inner          int  // how many parts are directly in it
	Lit, Dim       bool // both false when nothing is chosen
	Problems       int
	ShowProblems   bool
}

// Edge is a line as it is drawn, between two boxes of this level.
type Edge struct {
	ID, From, To, Label string
	FromPart, ToPart    string // the real ends, which may lie deeper
	Stated              bool
	Shown, Lit          bool
	Problems            int
	ShowProblems        bool
}

// Group is an area on this level.
type Group struct {
	ID, Name string
	Parts    []string
	Shown    bool
}

// Exit is a line to a part outside this level.
type Exit struct {
	Line   string
	Box    string // the box of this level
	Part   string // the part on the other side
	Name   string
	Out    bool   // it goes from the box to the part
	Inside string // the level on which that part is drawn
}

// The kinds of a selection.
const (
	SelectPart = "part"
	SelectLine = "line"
	SelectArea = "area"
)

// Selection is what the user chose on the drawn map.
type Selection struct {
	Kind     string
	ID       string   // of the part or the line
	Parts    []string // of an area: every part that it touches
	Lines    []string // of an area: every line that it crosses
	Revision int      // of the Drawing on which it was made
	Digest   string
}

// Pointed is what a selection stands for.
type Pointed struct {
	Places []Spot
	Named  []Spot   // things in these files that the user's sentence names
	Gone   []string // files on the map that are no longer in the project
	Text   string   // to put in front of the user's message
}

// Spot is one exact place of a selection.
type Spot struct {
	Part     string // its name
	File     string
	From, To int
	Why      string // "" for a file that simply belongs to the part
}

// Report says whether the code matches the accepted map.
type Report struct {
	Revision int
	Commit   string // "" for the files as they are now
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
	Until   time.Time // the one that no longer had it; zero while it is there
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
	KindText     Kind = "text"
	KindThinking Kind = "thinking"
	KindActivity Kind = "activity"
	KindQuestion Kind = "question"
	KindFinished Kind = "finished"
	KindFailed   Kind = "failed"
	// KindProgress is one plain line, in Text, about what happens before the reply,
	// such as an adapter that is being installed. It takes the place of the line
	// before and is no part of the answer; an empty one of the engine's brings back
	// the line of this branch.
	KindProgress Kind = "progress"
)

// Event is one event of a reply, both of the engine's to this branch and of
// Create's and ReadPart's to the user. The field named after the kind is set.
type Event struct {
	Kind Kind
	// Text is a piece to append for KindText, and one plain sentence for KindFailed and
	// KindProgress. For KindFinished it is mostly empty; it is a sentence for the user
	// when Create ended without a new revision, because the same map was drawn again.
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
// Project.Answer takes the click. With Needs.Ask it must be answered at the engine instead.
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
	Engine, Model       string
	TokensIn, TokensOut int // 0 when not known
	Took                time.Duration
	Revision            int // of the newest map; after Create that is the new one, with its digest for Accept
	Digest              string
}
