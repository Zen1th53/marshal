package memory

import "time"

// Needs is what this branch gets from outside.
type Needs struct {
	Store Store
	// SourceTurns returns all original project-wide turn IDs for a proposal,
	// including copied or translated sources. Return nil if any are unknown.
	// Oldest is the earliest creation time among those sources, or zero if unknown.
	SourceTurns func(conversation string) (sources []string, oldest time.Time)
	// Lock takes the project memory write lock across processes and returns its release.
	// Without it only heads in this process serialize their changes.
	Lock func() (unlock func(), err error)
	// Conversations returns the last conversations, at most so many. It is asked
	// for every LastConversations and may be nil: then there is nothing to tell. A
	// list can be good also with an error.
	Conversations func(most int) ([]Talk, error)
	// CopiedFrom returns the ID of the conversation that this one was copied from, as
	// when the user went back to an earlier message; "" when it is no copy or not known.
	// It is asked again for that one, and so on. It may be nil. The engine of a copy is
	// not told of the conversations behind it.
	CopiedFrom func(conversation string) string
}

// Talk is one conversation, for LastConversations.
type Talk struct {
	ID    string // as in ToolsStart
	Title string
	Last  time.Time
	Turns []TalkTurn // the oldest first
}

// TalkTurn is one message with its answer, as plain text. Answered is empty while
// there is none.
type TalkTurn struct {
	Engine, Asked, Answered string
	// Sources includes this turn and every original that contributed to either
	// message. Leave empty if the lineage is incomplete.
	Sources []string
	// Oldest is the earliest creation time among all sources, or zero if unknown.
	Oldest time.Time
}

// Store keeps this branch's records in the project. What another process put
// must be there at the next List, because an engine's tools run beside the window.
// Delete must also remove unfinished copies of that record left by interrupted
// writes. Only the project store knows where those files are.
type Store struct {
	Put    func(Record) error                           // adds or replaces the one with the same kind and key
	Get    func(kind, key string) (Record, bool, error) // false: there is none
	List   func(kind string) ([]Record, error)          // may return what it could read together with an error
	Delete func(kind, key string) error                 // one that is gone is no error
}

// Record is one record of this branch. The bytes are only for this branch.
type Record struct {
	Kind, Key string
	Bytes     []byte
	Time      time.Time
}

// Kind says what sort of memory it is.
type Kind string

const (
	Decision   Kind = "decision"
	Fact       Kind = "fact"
	Preference Kind = "preference"
	Warning    Kind = "warning"
)

// Proposer says who proposed a memory.
type Proposer string

const (
	User  Proposer = "user"
	Agent Proposer = "agent"
)

// Text is what a user or an agent writes: a title of at most 120 characters and
// a body of at most 2000.
type Text struct {
	Title, Body string
	Kind        Kind
}

// Memory is a kept memory, or that of a Candidate.
type Memory struct {
	ID string // for the functions of this branch, not for the screen
	Text
	By           Proposer
	Conversation string // where it was proposed; may be empty
	Made         time.Time
	Changed      time.Time // the last time it was kept or edited; another one each time
	// Withheld is true for a kept memory that engines are not told, because it may repeat
	// one that the user forgot. TellAgain ends that with one click.
	Withheld bool
}

// Candidate waits for one click of the user.
type Candidate struct {
	Memory
	Choices  []Choice
	Replaces *Memory // the kept memory whose place it takes when it is kept; nil when there is none
}

// Choice is one answer to a candidate.
type Choice struct{ ID, Label string }

// Found is what fits a task.
type Found struct {
	Memories []Memory // the best first
	Text     string   // the same as text for an engine, within the limit
}

// Start is how an engine starts the MCP server of this branch over stdio.
type Start struct {
	Name    string
	Command string // this program, an absolute path
	Args    []string
}
