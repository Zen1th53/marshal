package vm

import (
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// Kinds of ThreadBlock that are not events of a provider.
const (
	// BlockNote tells something about the conversation: BlockDetail.Note says
	// what, and Detail has the words.
	BlockNote chattransport.EventKind = "note"
	// BlockToolGroup is several quiet calls in one row, such as reads and
	// searches. Text has the words and Count the number of calls.
	BlockToolGroup chattransport.EventKind = "tool_group"
)

// The values of BlockDetail.Note.
const (
	NoteModel     = "model"
	NoteWarning   = "warning"
	NoteRetry     = "retry"
	NoteCompacted = "compacted"
	NoteAdded     = "added"
	NoteHelper    = "helper"
	NoteQuestion  = "question"
)

// TurnFigures is what one turn took and who answered it. Everything here can be
// unknown, and then it is absent and never zero.
type TurnFigures struct {
	StartedAt    *time.Time `json:"startedAt,omitempty"`
	FinishedAt   *time.Time `json:"finishedAt,omitempty"`
	FirstWordsMs *int64     `json:"firstWordsMs,omitempty"`
	OutputTokens *int64     `json:"outputTokens,omitempty"`
	ModelMs      *int64     `json:"modelMs,omitempty"`
	Engine       string     `json:"engine,omitempty"`
	Model        string     `json:"model,omitempty"`
}

// BlockDetail is what a row of a turn has beside its text.
type BlockDetail struct {
	Note   string `json:"note,omitempty"`   // of a BlockNote
	Detail string `json:"detail,omitempty"` // one line: what a call does, or the words of a note
	// HasOutput says that the end of a call's output can be asked for, and
	// OutputCut that its beginning was not kept.
	HasOutput bool       `json:"hasOutput,omitempty"`
	OutputCut bool       `json:"outputCut,omitempty"`
	At        *time.Time `json:"at,omitempty"`
	TookMs    *int64     `json:"tookMs,omitempty"` // of a call that has ended
	Count     int        `json:"count,omitempty"`  // calls in a BlockToolGroup
}

// RecordDetail is the part of a ThreadRecord that only the host's journal has.
type RecordDetail struct {
	At           time.Time // zero when it is not known
	Note         string
	Detail       string
	Quiet        string // read or search
	HasOutput    bool
	OutputCut    bool
	Engine       string
	Model        string
	FirstWordsMs *int64
	Usage        *chattransport.Usage // of a result
}
