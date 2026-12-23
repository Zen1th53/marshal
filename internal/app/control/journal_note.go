package control

// JournalNote is what a record of the journal says beside its text. All of it is
// optional: a record written before these fields existed has none of them.
type JournalNote struct {
	// Note is on a record that tells something about the conversation: model,
	// warning, retry, compacted, added, helper or question. Detail has its words then.
	Note string `json:",omitempty"`
	// Detail is on a tool call: what the call does, in one line.
	Detail Text `json:",omitempty"`
	// Quiet is on a call that only looks at something: read or search.
	Quiet string `json:",omitempty"`
	// Output is the end of what a call printed. A page of the journal only says
	// HasOutput; ReadOutput gives the text. Shortened means here that the
	// beginning is not kept.
	Output    Text `json:",omitempty"`
	HasOutput bool `json:",omitempty"`
	// Engine, Model and FirstWordsMs are on a result: who answered, and how long
	// after the message its first words came.
	Engine       string `json:",omitempty"`
	Model        string `json:",omitempty"`
	FirstWordsMs *int64 `json:",omitempty"`
}

// The values of JournalNote.Note.
const (
	NoteModel     = "model"
	NoteWarning   = "warning"
	NoteRetry     = "retry"
	NoteCompacted = "compacted"
	// NoteAdded has a message that the owner added to the turn while it ran.
	NoteAdded = "added"
	// NoteHelper has the report of a helper that worked in the background.
	NoteHelper = "helper"
	// NoteQuestion follows a question that the agent asked without waiting.
	NoteQuestion = "question"
)

// The values of SessionHelper.Kind.
const (
	HelperAgent      = "agent"
	HelperBackground = "background"
)

// ReadOutput returns the end of what one tool call printed. Record is the Seq of
// the call in the journal. Without one it is the diff of the newest turn, which
// only some providers send.
type ReadOutput struct {
	Record uint64 `json:",omitempty"`
}

func (ReadOutput) Validate() error { return nil }

// CallOutput answers ReadOutput. Shortened means that the beginning of an output,
// or the end of a diff, is not kept.
type CallOutput struct {
	Turn      Ref `json:",omitempty"`
	Text      Text
	Shortened bool `json:",omitempty"`
}
