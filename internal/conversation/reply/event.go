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
)

// Event is one event of the engine's stream.
type Event struct {
	Kind     Kind
	Text     string // Text: the piece; Thinking: its text; Failed: the sentence
	On       bool   // Thinking
	Activity Activity
	Question Question
	Facts    Facts // Finished
}

// Activity is one use of a tool by the engine.
type Activity struct {
	ID    string
	Title string
	State State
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
}

// Facts is what the engine says about a finished reply.
type Facts struct {
	Engine    string
	Model     string
	TokensIn  int
	TokensOut int
	Duration  time.Duration
}
