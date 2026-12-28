package reply

import "time"

// Kind says what an Event is.
type Kind int

const (
	Text Kind = iota
	Thinking
	ActivityStep
	Asked
	Withdrawn
	Finished
	Failed
	Progress
	ContextFilled
	Note
	ModeChanged
	Added
	StepsTold
	TriesAgain
	CommandQuiet
	Anew
)

// Event is one event of the engine's stream.
type Event struct {
	Kind        Kind
	Text        string // Text: the piece; Thinking: its text; Failed: the sentence; Progress: the line; Note: the sentence; TriesAgain: why; Anew: the end of the reply that is taken back
	On          bool   // Thinking
	Activity    Activity
	Question    Question
	Facts       Facts   // Finished; Failed when the engine names itself
	Context     Context // ContextFilled
	Button      *Button // Failed; nil when no click helps
	Mode        string  // ModeChanged: the id of the permission mode
	Limit       *Limit  // Failed; set when a usage limit is reached
	Addition    Addition
	SignIn      *SignIn // Failed; nil when a sign-in is not what helps
	Missing     bool    // Failed; the engine is not on this computer
	AccountGone bool    // the chosen account is gone, but the engine may have others
	Steps       []Step  // StepsTold: the whole list
	Quiet       Quiet   // CommandQuiet
}

// SignIn says where a sign-in helps after a failure.
type SignIn struct {
	Engine  string
	Account string
}

// Step is one line of the engine's own list of what there is to do.
type Step struct {
	Text  string
	State State
}

// Quiet is a command that runs and has written nothing for some time.
type Quiet struct {
	Activity string
	Title    string
	For      time.Duration
}

// Limit is a usage limit that is reached. Until is zero when the reset is not known.
type Limit struct{ Until time.Time }

// Addition is what the user added to the running turn.
type Addition struct {
	ID    string
	Text  string
	Files []File
}

// File is one attached file.
type File struct {
	Path string
	Name string
}

// Button is the one click that helps after a failure.
type Button struct {
	Title   string
	Address string
}

// Context is how much of the engine's context is used, in tokens.
type Context struct {
	Used int
	Size int
}

// Activity is one use of a tool by the engine.
type Activity struct {
	ID    string
	Title string
	State State
	// Output is the end of what it wrote, such as the last lines of a command.
	Output string
	Cut    bool          // the beginning of Output is missing
	Change string        // what it changed in files, line by line
	Took   time.Duration // 0 is not known

	Declined bool // with Broken: it was refused
}

// State is how far an activity is.
type State int

const (
	Started State = iota
	Done
	Broken
	Waiting // only of a Step
)

// Question is asked by the engine inside the turn.
type Question struct {
	ID      string
	Text    string
	Reason  string
	Plan    string    // the plan to approve, as Markdown; mostly empty
	At      time.Time // when it came
	Choices []Choice
}

// Choice is one possible answer.
type Choice struct {
	ID    string
	Label string
	No    bool
}

// Facts is what the engine says about a finished reply.
type Facts struct {
	Engine    string
	Model     string
	TokensIn  int
	TokensOut int
}
