package reply

import "time"

// Kind says what an Event is.
type Kind int

const (
	Text Kind = iota
	Thinking
	ActivityStep
	Asked
	Finished
	Failed
	Progress
	ContextFilled
	Note
	ModeChanged
	Added
)

// Event is one event of the engine's stream.
type Event struct {
	Kind     Kind
	Text     string // Text: the piece; Thinking: its text; Failed: the sentence; Progress: the line; Note: the sentence
	On       bool   // Thinking
	Activity Activity
	Question Question
	Facts    Facts   // Finished; Failed when the engine names itself
	Context  Context // ContextFilled
	Button   *Button // Failed; nil when no click helps
	Mode     string  // ModeChanged: the id of the permission mode
	Limit    *Limit  // Failed; set when a usage limit is reached
	Addition Addition
}

// Limit is a usage limit that is reached. Until is zero when the reset is not known.
type Limit struct{ Until time.Time }

// Addition is what the user added to the running turn.
type Addition struct {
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
}

// State is how far an activity is.
type State int

const (
	Started State = iota
	Done
	Broken
)

// Question is asked by the engine inside the turn.
type Question struct {
	ID      string
	Text    string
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
	Duration  time.Duration
}
