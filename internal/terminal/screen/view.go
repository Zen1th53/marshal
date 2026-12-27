package screen

import "time"

// What a click on a fixed part of the screen means. Everything else that can be
// clicked is a Button, whose ID comes back as it was given.
const (
	ConfirmQuit = "screen.confirmQuit"
	Actions     = "screen.actions"
	Attach      = "screen.attach"
	Send        = "screen.send"
	Box         = "screen.box"     // the text being written
	Newest      = "screen.newest"  // back to the end of the conversation
	Close       = "screen.close"   // the open page, or beside it
	Back        = "screen.back"    // from a page to the menu
	Earlier     = "screen.earlier" // rows of a page
	Later       = "screen.later"
	Field       = "screen.field" // the text being written on a page
	Open        = "screen.open." // and an address in the Web behind it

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
	Facts // with Choices: what can be done with the reply above
	Trouble
	Waits   // a message that waits for the end of the reply, with what can be done with it
	Thought // what the engine thought: folded until Whole
	Named   // who writes what follows, while two models answer
	List    // what the engine wanted to do, after its reply: Text says how far it came
)

// StepState is how far a step of the engine's work is.
type StepState int

const (
	Started StepState = iota
	Done
	Failed
	Refused // the user said no to it, which is no failure
	Ahead   // not begun yet
)

// Entry is one piece of the conversation. Rev changes when the entry does.
type Entry struct {
	Key, Rev int
	Kind     EntryKind
	Column   int    // finished pair: 1 for the lead, 2 for the second, otherwise 0
	Second   bool   // on Named, marks the second model
	At       string // clock time at the beginning of a message or reply, else ""
	Title    string // of a card; "" is "Question"
	Text     string
	More     string   // plain words under the text of a card
	Plan     string   // of a card: a plan in Markdown, between Text and More
	Changes  bool     // of a card: under its first line Text shows changed lines, as Change does
	Files    []string // names of the files that went with a message
	State    StepState
	Choices  []Button // of an open question; of trouble the one that helps
	Answer   string   // of a closed one
	No       bool     // the answer said no, or there was none
	Whole    bool     // all rows of an open question, however many
	All      Button   // the click that sets Whole
	Note     string   // of a step: a word or two behind it
	Output   string   // of a step: what it printed; its last rows are shown until Whole
	Change   string   // of a step: what it changed, in lines that begin with "- ", "+ " or two spaces; shown when Whole
	Steps    []Entry  // of a list: its lines, shown when Whole

	ChoiceLabels []string // names beside the first buttons of a card
	QuietLines   []string // limitations below a card

	fold int // of a question: the rows that are shown of it; of what waits: 1 for a single row
}

// Moving is the line that moves while the engine is at work.
type Moving struct {
	Word    string // "" when nothing moves
	Thought string
	Beat    int
	For     time.Duration
	Still   bool   // a sign that does not move stands in its place
	Reply   bool   // a reply is coming, so the steps after the last message move too
	Stop    Button // stops this one alone; "" ID for none
}

// Writing is the message box.
type Writing struct {
	Rows     []string
	Row, Col int
	Files    []Button // a click takes the file out again
	Folded   []Button // long texts that go along; a click opens one
	Later    bool     // what is sent now waits for the end of the reply
	Stop     Button   // stands in the place of Send while it has an ID
	Ready    bool     // there is something to send
	Label    string   // over the box
	Hint     string   // in the box while it is empty
	// Who are the buttons that choose who answers, in several ways, the longest first; none
	// while there is nothing to choose. WhoNow is the place of the chosen one.
	Who       [][]Button
	WhoNow    int
	Opener    Button
	Choosing  bool
	Highlight int
}

// Status is the last line.
type Status struct {
	Parts []Part // in their order
	Web   Button // "" ID: there is no Web window
}

// Part is one thing the last line tells.
type Part struct {
	Text string
	Main bool // it stands out, and it is cut last when there is no room
	Keep bool // it is cut only when the others have given way
	Calm bool // with Main: nothing is going on
	// Shorter are other ways to say it, the longest first. Unless it is nil, the part
	// is never cut: the first way that fits is shown, or none. With Keep the last one has
	// its room in any case.
	Shorter []string
	// Less are other ways to say a part with Main or Keep, the longest first. They are used
	// only when what is kept has no room, first those of Main and then those of Keep.
	Less []string
	// Whole says that it is shown whole, before the others get their room, or not at all.
	Whole bool
}

// Tone is how a row of plain words looks.
type Tone int

const (
	Normal Tone = iota
	Quiet
	Fine
	Wrong
)

// Row is one row of a page. A row without an ID cannot be clicked.
type Row struct {
	Button
	Note   string
	Off    bool // shown, but not possible now
	Locked bool // not there yet: dimmed, and a click still arrives
	Head   bool // a heading
	Mark   bool // the present choice
	Push   bool // drawn as a button
	Words  bool // plain words in the given tone, from the left edge of the page; the keys pass them by
	Tone   Tone
	Indent int
	Side   Button // a second button, at the right end; "" ID for none

	continued, continues bool // parts of a wrapped button
}

// Writable is a text that is written on a page.
type Writable struct {
	Label    string
	Rows     []string // broken for PageText
	Row, Col int
}

// Place is where a page stands.
type Place int

const (
	Over   Place = iota // over the conversation
	Beside              // at its right, where the window is wide enough
	Below               // under it, where the window is high enough
)

// Page is the list that lies over the conversation, or stands beside or below it.
type Page struct {
	Place     Place
	Asleep    bool   // the keys go to the message box, so the cursor stays there
	Turn      Button // puts the page somewhere else; "" ID for none
	Title     string
	Back      bool
	Wide      bool
	Find      bool
	FindText  string
	FindCol   int
	Field     *Writable
	Rows      []Row
	First     int    // the row at the top; Frame.PageFirst tells where it ended up
	Show      int    // a row to bring into view, or -1
	Pointer   int    // the row the keys stand on, or -1
	Remark    string // in the place of rows, or under them
	RemarkBad bool
}

// View is everything there is to show.
type View struct {
	Cols, Rows    int
	Colour        bool
	Appearance    string // "dark" or "light"; anything else leaves it to the terminal
	OnLight       bool   // the terminal has a light ground of its own
	Few           bool   // the terminal has only its own few colours
	Plain         bool   // the terminal shows only the signs of ASCII
	Place         string // what is shown when it is not the conversation
	Calls         Button // something elsewhere that wants a look; "" ID for nothing
	Quit          Button
	QuitWarning   string
	Entries       []Entry
	Beside        []Entry // of the second model, whose reply comes beside the last one of Entries
	Together      bool    // both were asked on the current turn
	SecondToDo    []Entry
	Second        Moving   // the moving line of that one
	Greeting      []string // while there are no entries
	ToDo          []Entry  // what the engine still wants to do, over the moving line
	Moving        Moving
	Now           time.Time // for what is written out
	Arrives       bool      // the last one of Entries is still coming: its text is written out
	SecondArrives bool      // the same for Beside
	Waiting       []Entry   // messages that wait, in their order
	Cards         []Entry
	Card          *Entry // a question of Marshal itself, under the conversation
	Chips         []Button
	Notice        string
	Writing       Writing
	Status        Status
	Page          *Page
}
