package conversation

import "time"

// File is one file attached to a message.
type File struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// Message is what the user says to the Marshal.
type Message struct {
	Conversation string // empty starts a new conversation
	Text         string
	Files        []File
	Engine       string
	Model        string // empty is the engine's own default
	Effort       string // empty is the engine's own default
}

// EventKind says what an Event is.
type EventKind string

const (
	TextPiece    EventKind = "text"     // Text is to be appended to the reply
	Thinking     EventKind = "thinking" // On, and Text when the engine tells its thoughts
	ActivityStep EventKind = "activity" // Activity; the same ID again (or the same title, without IDs) means a new state
	Asked        EventKind = "question" // Question, answered through Head.Answer
	Finished     EventKind = "finished" // Facts; Stopped when the user stopped the turn
	Failed       EventKind = "failed"   // Text is one plain sentence; Button when one click helps

	// Progress is a plain line, in Text, about what happens before the reply can
	// come, such as an installation. A new line replaces the one before it.
	// Thinking stays on meanwhile, and the line is not saved.
	Progress EventKind = "progress"
)

// Event is one event of a reply. The engine's stream and the stream Take
// returns both use it; an engine leaves Conversation, Stopped and Facts.Sent empty.
type Event struct {
	Kind         EventKind
	Conversation string // set on every event of Take
	Text         string
	On           bool
	Activity     Activity
	Question     Question
	Facts        Facts
	Stopped      bool
	Button       *Button // only with Failed; nil when no click helps
}

// Button is the one click that helps after a failure: it opens a web address.
type Button struct {
	Title   string
	Address string
}

// ActivityState is how far an activity is.
type ActivityState string

const (
	ActivityStarted ActivityState = "started"
	ActivityDone    ActivityState = "done"
	ActivityFailed  ActivityState = "failed"
)

// Activity is one use of a tool by the engine.
type Activity struct {
	ID    string        `json:"id"`
	Title string        `json:"title"`
	State ActivityState `json:"state"`
}

// Question is a question or a permission request inside a turn.
type Question struct {
	ID      string   `json:"id"`
	Text    string   `json:"text"`
	Choices []Choice `json:"choices"`
	Answer  string   `json:"answer,omitempty"` // the ID of the chosen choice: in a saved turn, and when it was answered before this window was told
}

// Choice is one possible answer, given with one click.
type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Facts is the line under a reply. Tokens are 0 when the engine does not tell them.
type Facts struct {
	Engine    string        `json:"engine"`
	Model     string        `json:"model"`
	TokensIn  int           `json:"tokensIn"`
	TokensOut int           `json:"tokensOut"`
	Duration  time.Duration `json:"duration"` // nanoseconds
	Sent      time.Time     `json:"sent"`     // when the user's message was sent
}

// TurnState is how a turn ended.
type TurnState string

const (
	TurnRunning  TurnState = "running" // never saved; only while the turn runs in this process
	TurnFinished TurnState = "finished"
	TurnStopped  TurnState = "stopped"
	TurnFailed   TurnState = "failed"
)

// Part is a piece of a saved reply. Exactly one field is set.
type Part struct {
	Text     string    `json:"text,omitempty"`
	Activity *Activity `json:"activity,omitempty"`
	Question *Question `json:"question,omitempty"`
}

// Turn is one message of the user and the reply to it.
type Turn struct {
	ID      string    `json:"id"`
	Text    string    `json:"text"` // the user's message
	Files   []File    `json:"files,omitempty"`
	Engine  string    `json:"engine"` // as chosen for this message
	Model   string    `json:"model"`
	Effort  string    `json:"effort"`
	Reply   []Part    `json:"reply,omitempty"` // in the order it arrived
	State   TurnState `json:"state"`
	Failure string    `json:"failure,omitempty"` // one plain sentence
	Facts   Facts     `json:"facts"`
}

// Summary is one line in the list of conversations.
type Summary struct {
	ID    string
	Title string
	Last  time.Time // when the last message was sent
}

// Conversation is one conversation with all its turns, in order.
type Conversation struct {
	Summary
	Turns []Turn
}

// Found is one place where a searched text stands. Turn is empty when it
// stands in the title.
type Found struct {
	Conversation string
	Title        string
	Turn         string
	Excerpt      string
}
