package control

// JournalNote is what a record of the journal says beside its text. All of it is
// optional: a record written before these fields existed has none of them.
type JournalNote struct {
	// Note is on a record that tells something about the conversation: model,
	// warning, retry or compacted. Detail has its words then.
	Note string `json:",omitempty"`
	// Detail is on a tool call: what the call does, in one line.
	Detail Text `json:",omitempty"`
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
)

// The values of SessionHelper.Kind.
const (
	HelperAgent      = "agent"
	HelperBackground = "background"
)
