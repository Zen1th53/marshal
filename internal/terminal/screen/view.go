package screen

import "time"

// What a click on a fixed part of the screen means. Everything else that can be
// clicked is a Button, whose ID comes back as it was given.
const (
	Actions = "screen.actions"
	Attach  = "screen.attach"
	Send    = "screen.send"
	Box     = "screen.box"     // the text being written
	Newest  = "screen.newest"  // back to the end of the conversation
	Close   = "screen.close"   // the open page, or beside it
	Back    = "screen.back"    // from a page to the menu
	Earlier = "screen.earlier" // rows of a page
	Later   = "screen.later"

	inside = "screen.inside" // an empty place of a page: nothing happens
)

// Button is one thing to click.
type Button struct{ ID, Label string }

// EntryKind is what an entry of the conversation is.
type EntryKind int

const (
	You EntryKind = iota
	Reply
	Step
	Question
	Facts
	Trouble
)

// StepState is how far a step of the engine's work is.
type StepState int

const (
	Started StepState = iota
	Done
	Failed
)

// Entry is one piece of the conversation. Rev changes when the entry does.
type Entry struct {
	Key, Rev int
	Kind     EntryKind
	At       string // clock time at the beginning of a message or reply, else ""
	Text     string
	Files    []string // names of the files that went with a message
	State    StepState
	Choices  []Button // of an open question; of trouble the one that helps
	Answer   string   // of a closed one
}

// Moving is the line that moves while the engine is at work.
type Moving struct {
	Word    string // "" when nothing moves
	Thought string
	Beat    int
	For     time.Duration
}

// Writing is the message box.
type Writing struct {
	Rows     []string
	Row, Col int
	Files    []Button // a click takes the file out again
	Stop     Button   // stands in the place of Send while it has an ID
	Ready    bool     // there is something to send
}

// Status is the last line.
type Status struct {
	Project, Engine, State string
	Web                    Button // "" ID: there is no Web window
}

// Row is one row of a page.
type Row struct {
	Button
	Note string
	Off  bool // shown, but not possible now
	Head bool // a heading
	Mark bool // the present choice
}

// Page is the list that lies over the conversation.
type Page struct {
	Title     string
	Back      bool
	Find      bool
	FindText  string
	FindCol   int
	Rows      []Row
	Selected  int
	Remark    string // in the place of rows, or under them
	RemarkBad bool
}

// View is everything there is to show.
type View struct {
	Cols, Rows int
	Colour     bool
	Quit       Button
	Entries    []Entry
	Greeting   []string // while there are no entries
	Moving     Moving
	Chips      []Button
	Notice     string
	Writing    Writing
	Status     Status
	Page       *Page
}
