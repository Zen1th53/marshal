package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/memory/security"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// TranscriptTurnState is what is known about an owner turn from Marshal's side.
// How a turn ended at the provider is an event: a result or an exit.
type TranscriptTurnState string

const (
	TranscriptQueued      TranscriptTurnState = "queued"
	TranscriptRunning     TranscriptTurnState = "running"
	TranscriptRefused     TranscriptTurnState = "refused"
	TranscriptInterrupted TranscriptTurnState = "interrupted"

	// Internal: a result ended the turn.
	transcriptEnded TranscriptTurnState = "ended"
)

const (
	transcriptTurnKind  = "transcript.turn"
	transcriptEventKind = "transcript.event"

	// transcriptTextBytes bounds one stored text. JSON can make it six times
	// longer, which still fits a journal payload.
	transcriptTextBytes = 128 << 10
	// transcriptDraftBytes is how much new text a streamed message gathers
	// before a part of it is stored, and transcriptDraftPause how long a smaller
	// part waits: the first words show at once, and the next ones soon after. The
	// pause grows with the message, because each part is checked together with
	// all that is before it and is a write to the disk.
	transcriptDraftBytes = 1024
	transcriptDraftPause = 250 * time.Millisecond
	// A display follows a bounded number of open turns and of tool calls in a
	// turn. A record past that would hide the rest of the conversation.
	transcriptOpenTurns = 40
	transcriptTurnTools = 64
	// transcriptOpenDrafts keeps the last append of a turn within one batch.
	// The final text of a message past it is still displayed.
	transcriptOpenDrafts = 8
	transcriptIDBytes    = 128

	// What a tool call does, the words of a note, and the end of an output.
	transcriptDetailBytes = 200
	transcriptNoteBytes   = 400
	transcriptOutputBytes = 4096
)

// transcriptToolsLeft stands where a turn has made more tool calls than are listed.
var transcriptToolsLeft = fmt.Sprintf("Only the first %d tool calls of this answer are listed here. The agent goes on.", transcriptTurnTools)

var (
	// ErrTranscriptTurn refuses a turn, or a change of its state, that the
	// transcript cannot show.
	ErrTranscriptTurn = errors.New("the transcript does not accept this turn")
	// ErrTranscriptCut refuses to copy a conversation whose old text was removed, or
	// to go back in it.
	ErrTranscriptCut = errors.New("older saved text of this conversation was removed to make room, so it cannot be copied and you cannot go back in it; it can still go on")
)

// SessionTranscriptRecord is one displayed step of a conversation. It has
// either a Turn with a State or an Event. Seq starts at 1 in each session and
// has no holes. Text is masked. Of a tool call there is one line of what it does
// and the end of what it printed, both masked first. Other provider
// diagnostics, the provider's session identity and costs are never in it.
type SessionTranscriptRecord struct {
	Session    string
	Seq        uint64
	Generation uint64
	At         time.Time
	Turn       chattransport.Turn
	State      TranscriptTurnState
	Event      chattransport.Event
	// CutBy is of an interrupted turn: the work mode whose choice ended it, "owner"
	// when the owner stopped it, or empty. The agent did not finish that answer.
	CutBy string
	// Carried is a record of an earlier conversation, repeated here so that the
	// owner sees it. The provider of this one was not there; see goOnFrom.
	Carried bool
	// Own is of a turn that Marshal answered itself: an order of the owner that
	// it carried out. No provider knows of it.
	Own        bool
	OtherModel bool                 // of a session: another model answers from here on
	Usage      *chattransport.Usage // of a result; nil when it is not known
	Shortened  bool                 // the end of the text was left out; of a tool result, the beginning of the output
	control.JournalNote
}

// SessionTranscriptPage is what a reader needs to catch up; see
// hostlog.TranscriptReplay. On a Reset it drops what it has first.
type SessionTranscriptPage struct {
	Reset      hostlog.Reset
	CutThrough uint64
	Records    []SessionTranscriptRecord
	Head       uint64
	Next       hostlog.TranscriptCursor
}

// transcriptPayload is the stored form. Nothing else of an event is kept.
type transcriptPayload struct {
	Turn      string              `json:"turn,omitempty"`
	State     TranscriptTurnState `json:"state,omitempty"`
	CutBy     string              `json:"cut_by,omitempty"`
	Carried   bool                `json:"carried,omitempty"`
	Own       bool                `json:"own,omitempty"`      // Marshal's own turn; see RecordOrder
	Notice    bool                `json:"notice,omitempty"`   // a notice of Marshal started the turn; its text is not here
	At        *time.Time          `json:"at,omitempty"`       // of a carried or copied record or an own turn: when it was said
	Pictures  int                 `json:"pictures,omitempty"` // of a carried turn
	Left      int                 `json:"left,omitempty"`     // of a hand-over: turns the provider was not told
	Gone      bool                `json:"gone,omitempty"`     // of a hand-over: older turns could not be repeated here at all
	Afresh    bool                `json:"afresh,omitempty"`   // of a hand-over: the provider's session began anew and knows no turn before it
	Event     string              `json:"event,omitempty"`
	Message   string              `json:"message,omitempty"`
	Tool      string              `json:"tool,omitempty"`
	ToolName  string              `json:"tool_name,omitempty"`
	Text      string              `json:"text,omitempty"`
	Failed    bool                `json:"failed,omitempty"`
	Shortened bool                `json:"shortened,omitempty"`
	NewModel  bool                `json:"other_model,omitempty"`
	Output    *int64              `json:"output_tokens,omitempty"`
	ModelMs   *int64              `json:"model_ms,omitempty"`

	// Records from before these existed have none of them.
	Input        *int64 `json:"input_tokens,omitempty"`
	CacheRead    *int64 `json:"cache_read_tokens,omitempty"`
	CacheWrite   *int64 `json:"cache_write_tokens,omitempty"`
	FirstWordsMs *int64 `json:"first_words_ms,omitempty"`
	Engine       string `json:"engine,omitempty"`
	Model        string `json:"model,omitempty"` // of a session or a result
	Note         string `json:"note,omitempty"`
	Detail       string `json:"detail,omitempty"`
	Quiet        string `json:"quiet,omitempty"`
	ToolOutput   string `json:"tool_output,omitempty"`
}

// SessionTranscript records the displayed conversation of one session. It
// admits only steps that a display can follow from the first record on: a
// durable transcript cannot be started again after a step that makes no sense.
// Everything else a provider says is kept in the journal without a number, or,
// for stray fragments of streamed text, not at all.
//
// A streamed message is stored in parts of whole words, and only while nothing
// in it looks like a secret. Otherwise it is stored once it is complete. A host
// that dies loses the part not stored yet. Clients that want every fragment at
// once follow the driver's live output.
//
// Only one SessionTranscript may write a session. It is safe for concurrent use.
type SessionTranscript struct {
	journal *hostlog.Store
	session string
	secrets func() []string
	engine  string // the provider that answers here; set before the first record

	answeredStart uint64 // journal position of the latest answered ordinary message on reopen

	mu         sync.Mutex
	generation uint64 // the newest one seen
	afresh     bool   // the provider's session began anew and has answered nothing yet
	model      string // the last one a provider process named, masked
	open       int    // queued and running turns
	running    int
	turns      map[string]*transcriptTurn
	unsaid     *unsaidTurn // nil when no notice waits for the first words
}

// unsaidTurn is a turn that a notice of Marshal started and in which the agent
// has said nothing yet. The notice is not for the owner, but the answer is: with
// its first words the turn becomes visible, without the notice. One in which
// nothing is said leaves nothing.
type unsaidTurn struct {
	id         string
	generation uint64
	began      time.Time
}

type transcriptTurn struct {
	state      TranscriptTurnState
	generation uint64
	stored     transcriptPayload // the owner's text as first stored, while open
	digest     *[sha256.Size]byte
	tools      map[string]bool // true while the call has no result
	toolsLeft  bool            // the owner was told that later calls are left out
	drafts     []*transcriptDraft
	carried    bool
	own        bool
	notice     bool

	began, spoke time.Time // zero when this host did not see it
}

// transcriptDraft is a streamed message without its final text.
type transcriptDraft struct {
	message string
	text    []byte
	scanned int  // bytes of text at the last scan
	sent    int  // bytes of the cleaned text already stored
	held    bool // nothing more is stored before the message ends
	lost    bool // its beginning went with an earlier host
	stored  time.Time
}

// due reports whether enough is new since the last part.
func (d *transcriptDraft) due(now time.Time) bool {
	return len(d.text)-d.scanned >= max(transcriptDraftBytes, len(d.text)/8) ||
		now.Sub(d.stored) >= transcriptDraftPause*time.Duration(1+len(d.text)>>13)
}

// OpenSessionTranscript continues the transcript of a session, or starts one.
// Secrets returns the known secret values to mask; it may be nil. Where the
// history was removed, it goes on after that: every turn in it was over.
func OpenSessionTranscript(ctx context.Context, journal *hostlog.Store, session string, secrets func() []string) (*SessionTranscript, error) {
	s := &SessionTranscript{journal: journal, session: session, secrets: secrets, turns: map[string]*transcriptTurn{}}
	starts := map[string]uint64{}
	cursor := hostlog.TranscriptCursor{Session: session}
	for {
		page, err := journal.ReadTranscript(ctx, cursor, 1000)
		if errors.Is(err, hostlog.ErrNoSession) {
			return s, nil
		}
		if err != nil {
			return nil, err
		}
		for _, r := range page.Records {
			p, err := decodeTranscript(r)
			if err != nil {
				return nil, err
			}
			s.apply(p, r.Generation)
			// Use the start, not the answer. A No during this very turn
			// still waits for the next ordinary message.
			if p.State == TranscriptRunning && !p.Own && !p.Carried && !p.Notice && !providerCommandText(p.Text) {
				starts[p.Turn] = r.Seq
			}
			if answers(p.Event, p.Failed) {
				s.answeredStart = max(s.answeredStart, starts[p.Turn])
				delete(starts, p.Turn)
			}
		}
		if cursor = page.Next; cursor.Seq >= page.Head {
			return s, nil
		}
	}
}

// ReadSessionTranscript returns the displayed records after the cursor. A
// cursor with only a session starts from the beginning.
func ReadSessionTranscript(ctx context.Context, journal *hostlog.Store, cursor hostlog.TranscriptCursor, limit int) (SessionTranscriptPage, error) {
	replay, err := journal.ReadTranscript(ctx, cursor, limit)
	if err != nil {
		return SessionTranscriptPage{}, err
	}
	page := SessionTranscriptPage{Reset: replay.Reset, CutThrough: replay.CutThrough, Head: replay.Head, Next: replay.Next}
	page.Records, err = transcriptRecords(replay.Records)
	return page, err
}

// RecordTurn records that an owner turn reached a state, and returns what
// became visible. Record TranscriptRunning before the turn is sent: an event of
// a turn that is not running is not displayed. When the driver then refuses the
// turn, record TranscriptInterrupted; TranscriptRefused is for a turn that never
// ran.
//
// A message that only waits in the outbox has no state here and must not be
// recorded. A turn that Marshal starts itself becomes visible with its first
// words; see unsaidTurn. Recording the same state twice changes nothing. A running turn whose outcome is lost is closed
// by its caller with TranscriptInterrupted.
func (s *SessionTranscript) RecordTurn(ctx context.Context, generation uint64, turn chattransport.Turn, state TranscriptTurnState) ([]SessionTranscriptRecord, error) {
	return s.recordTurn(ctx, generation, turn, state, "")
}

// CutTurn closes the running turn of the owner because the work mode changed to
// mode. What the agent had written stays, and the record says why it ends there.
func (s *SessionTranscript) CutTurn(ctx context.Context, generation uint64, turn chattransport.Turn, mode string) ([]SessionTranscriptRecord, error) {
	return s.recordTurn(ctx, generation, turn, TranscriptInterrupted, mode)
}

// said reports whether anything was said to the provider of this conversation.
func (s *SessionTranscript) said() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.turns {
		if !t.carried && !t.own {
			return true
		}
	}
	return false
}

// startsAfresh reports whether the provider still has to be told what was said
// in this conversation; see transcriptPayload.Afresh.
func (s *SessionTranscript) startsAfresh() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.afresh
}

func (s *SessionTranscript) recordTurn(ctx context.Context, generation uint64, turn chattransport.Turn, state TranscriptTurnState, cutBy string) ([]SessionTranscriptRecord, error) {
	switch state {
	case TranscriptQueued, TranscriptRunning, TranscriptRefused, TranscriptInterrupted:
	default:
		return nil, fmt.Errorf("%w: unknown state", ErrTranscriptTurn)
	}
	if !transcriptLink(turn.ID) {
		return nil, fmt.Errorf("%w: its ID is not usable", ErrTranscriptTurn)
	}
	digest := sha256.Sum256([]byte(turn.Text))

	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.turns[turn.ID]
	if t == nil && !turn.Owner {
		s.unsaid = nil
		if state == TranscriptRunning {
			s.unsaid = &unsaidTurn{id: turn.ID, generation: generation, began: time.Now()}
		}
		return nil, nil
	}
	var entries []hostlog.TranscriptEntry
	var stored transcriptPayload
	if t == nil {
		stored.Text, stored.Shortened = s.mask(turn.Text)
		if strings.TrimSpace(stored.Text) == "" {
			return nil, fmt.Errorf("%w: it has no text", ErrTranscriptTurn)
		}
		if s.open >= transcriptOpenTurns && (state == TranscriptQueued || state == TranscriptRunning) {
			return nil, fmt.Errorf("%w: %d turns are still open", ErrTranscriptTurn, s.open)
		}
	} else {
		if t.digest != nil && *t.digest != digest {
			return nil, fmt.Errorf("%w: its ID belongs to another text", ErrTranscriptTurn)
		}
		if t.state == state {
			return nil, nil
		}
		if t.state != TranscriptQueued && (t.state != TranscriptRunning || state != TranscriptInterrupted) {
			return nil, fmt.Errorf("%w: it cannot go from %s to %s", ErrTranscriptTurn, t.state, state)
		}
		// Every record of a turn repeats the text as it was first stored, also
		// when the list of known secrets changed in between.
		stored = t.stored
		entries = s.flush(turn.ID, t, generation)
	}
	stored.Turn, stored.State, stored.CutBy = turn.ID, state, cutBy
	records, err := s.append(ctx, append(entries, transcriptEntry(stored, generation, true)))
	if err == nil {
		t = s.turns[turn.ID]
		if t.digest = &digest; state == TranscriptRunning {
			t.began = time.Now()
		}
	}
	return records, err
}

// Observe records what a provider process did and returns what became visible.
// Permission requests are not part of the transcript. After an error nothing
// was recorded, and the same observation can be given again.
func (s *SessionTranscript) Observe(ctx context.Context, o chattransport.Observation) ([]SessionTranscriptRecord, error) {
	if o.Event == nil {
		return nil, nil
	}
	e := o.Event
	id := e.TurnID
	if id == "" {
		id = string(o.Turn)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	begun, err := s.firstWords(ctx, id, o)
	if err != nil {
		return nil, err
	}
	records, err := s.observe(ctx, id, o)
	return append(begun, records...), err
}

// firstWords makes the turn of a notice visible when the agent begins to answer
// the owner in it. The caller holds mu.
func (s *SessionTranscript) firstWords(ctx context.Context, id string, o chattransport.Observation) ([]SessionTranscriptRecord, error) {
	u, e := s.unsaid, o.Event
	if u == nil || id != u.id || o.Generation != u.generation || s.turns[id] != nil {
		return nil, nil
	}
	switch e.Kind {
	case chattransport.EventResult, chattransport.EventExit:
		s.unsaid = nil
		return nil, nil
	case chattransport.EventText, chattransport.EventTextDelta:
	default:
		return nil, nil
	}
	if text, _ := s.mask(e.Text); e.IsError || strings.TrimSpace(text) == "" {
		return nil, nil
	}
	begun, err := s.append(ctx, []hostlog.TranscriptEntry{transcriptEntry(transcriptPayload{Turn: id, State: TranscriptRunning, Notice: true}, u.generation, true)})
	if err == nil {
		s.turns[id].began, s.unsaid = u.began, nil
	}
	return begun, err
}

// observe is Observe for a turn whose beginning is recorded. The caller holds mu.
func (s *SessionTranscript) observe(ctx context.Context, id string, o chattransport.Observation) ([]SessionTranscriptRecord, error) {
	e := o.Event
	t := s.turns[id]
	running := t != nil && t.state == TranscriptRunning && t.generation == o.Generation
	current := o.Generation >= s.generation

	p := transcriptPayload{Event: string(e.Kind)}
	if transcriptLink(id) {
		p.Turn = id
	}
	shown := running
	leftOut := false
	var before []hostlog.TranscriptEntry
	model := transcriptLine(s.mask, e.Model+e.Answered, transcriptIDBytes) // an event has one of them
	switch e.Kind {
	case chattransport.EventSession:
		p.Turn, shown, p.Model = "", current, model
		if p.NewModel = current && s.model != "" && model != "" && model != s.model; p.NewModel {
			p.Note, p.Detail = control.NoteModel, "The model changed: "+s.model+" → "+model
		}
	case chattransport.EventExit:
		if !running {
			// An idle process ended. While another turn runs, an exit without
			// its name says nothing certain about it.
			shown = id == "" && current && s.running == 0
		}
	case chattransport.EventResult:
		p.Failed = e.IsError
		if e.IsError && e.Text != hostedTurnInterrupted {
			p.Detail = transcriptLine(s.mask, e.Text, transcriptNoteBytes)
		}
		if u := o.Usage; u != nil {
			p.Output, p.ModelMs = u.OutputTokens, u.ModelMs
			p.Input, p.CacheRead, p.CacheWrite = u.InputTokens, u.CacheReadTokens, u.CacheWriteTokens
		}
		if running {
			p.Engine, p.Model = s.engine, model
			if took := t.spoke.Sub(t.began).Milliseconds(); !t.began.IsZero() && !t.spoke.IsZero() && took >= 0 {
				p.FirstWordsMs = &took
			}
		}
	case chattransport.EventError:
		if e.Note != "" {
			limit := transcriptNoteBytes
			if e.Note == control.NoteHelper {
				limit = transcriptAddedBytes
			}
			p.Note, p.Detail = e.Note, transcriptLine(s.mask, e.Text, limit)
			if !running && current {
				// It is about the conversation. An error without a running turn
				// would stop a display, and a session record does not.
				p.Event, p.Turn, shown = string(chattransport.EventSession), "", true
			}
		}
	case chattransport.EventTextDelta:
		if !running {
			return nil, nil
		}
		t.speaks(o.At, e.Text, o.OwnerTook)
		return s.stream(ctx, id, t, *e, o.Generation)
	case chattransport.EventText:
		if e.IsError {
			// Diagnostics in place of a reply: display that there was an error.
			p.Event = string(chattransport.EventError)
			break
		}
		p.Message = transcriptID(e.MessageID)
		p.Text, p.Shortened = s.mask(e.Text)
		if shown = shown && p.Text != ""; shown {
			t.speaks(o.At, p.Text, o.OwnerTook)
		}
	case chattransport.EventToolUse:
		p.Tool, p.ToolName, p.Message = transcriptID(e.ToolID), transcriptName(e.ToolName), transcriptID(e.MessageID)
		if shown = shown && !t.notice; shown { // how the agent deals with a notice is not for the owner
			_, known := t.tools[p.Tool]
			shown = !known && len(t.tools) < transcriptTurnTools
			leftOut = !shown && !known && !t.toolsLeft
		}
		p.Note, p.Quiet, p.Detail = e.Note, e.Quiet, transcriptLine(s.mask, e.Detail, transcriptDetailBytes)
	case chattransport.EventToolResult:
		p.Tool, p.Failed = transcriptID(e.ToolID), e.IsError
		shown = shown && t.tools[p.Tool]
		p.ToolOutput, p.Shortened = s.tail(e.EventRecord)
	default:
		p.Event, shown = "unknown", false
	}
	if running && (e.Kind == chattransport.EventExit || e.Kind == chattransport.EventResult) {
		before = s.flush(id, t, o.Generation)
	}
	if leftOut {
		before = append(before, transcriptEntry(transcriptPayload{Turn: id, Event: string(chattransport.EventError), Note: control.NoteWarning, Detail: transcriptToolsLeft}, o.Generation, true))
	}
	records, err := s.append(ctx, append(before, transcriptEntry(p, o.Generation, shown)))
	if err == nil && leftOut {
		t.toolsLeft = true
	}
	return records, err
}

// speaks notes when the first words of an answer came, without the time in which
// the provider waited for the owner's answers.
func (t *transcriptTurn) speaks(at time.Time, text string, ownerTook time.Duration) {
	if at.IsZero() {
		at = time.Now()
	}
	if t.spoke.IsZero() && text != "" {
		t.spoke = at.Add(-ownerTook)
	}
}

// tail is the end of an output for the record. All of it is masked first: a cut
// could leave half of a secret, which nothing recognizes.
func (s *SessionTranscript) tail(r chattransport.EventRecord) (text string, cut bool) {
	text, _ = s.mask(r.Output)
	if over := len(text) - transcriptOutputBytes; over > 0 {
		for over < len(text) && !utf8.RuneStart(text[over]) {
			over++
		}
		return text[over:], true
	}
	return text, r.OutputCut
}

// transcriptLine masks a whole text and then makes one short line of it.
func transcriptLine(mask func(string) (string, bool), text string, limit int) string {
	text, _ = mask(strings.ToValidUTF8(text, ""))
	text = chattransport.OneLine(text, 0)
	if len(text) > limit {
		text = strings.TrimSpace(cutTranscript(text, limit-len("…"))) + "…"
	}
	return text
}

// append stores entries and only then moves the state. The caller holds mu.
func (s *SessionTranscript) append(ctx context.Context, entries []hostlog.TranscriptEntry) ([]SessionTranscriptRecord, error) {
	stored, err := s.journal.AppendTranscript(ctx, s.session, entries...)
	if err != nil {
		return nil, err
	}
	shown := stored[:0]
	for _, r := range stored {
		if r.TranscriptSeq != 0 {
			shown = append(shown, r)
		}
	}
	for _, r := range shown {
		p, err := decodeTranscript(r)
		if err != nil {
			return nil, err
		}
		s.apply(p, r.Generation)
	}
	return transcriptRecords(shown)
}

// apply moves the state by one displayed record, both while recording and when
// a transcript is opened again. The caller holds mu.
func (s *SessionTranscript) apply(p transcriptPayload, generation uint64) {
	s.generation = max(s.generation, generation)
	if p.State != "" {
		s.enter(p.Turn, p.State, generation)
		t := s.turns[p.Turn]
		t.carried, t.own, t.notice = p.Carried, p.Own, p.Notice
		if t.state == TranscriptQueued || t.state == TranscriptRunning {
			t.stored = transcriptPayload{Text: p.Text, Shortened: p.Shortened, Notice: p.Notice}
		}
		return
	}
	if p.Event == string(chattransport.EventSession) && p.Model != "" && !p.Carried {
		s.model = p.Model
	}
	if p.Afresh && !p.Carried {
		s.afresh = true
	}
	t := s.turns[p.Turn]
	if t == nil {
		return // the session or an idle exit
	}
	if !p.Carried && answers(p.Event, p.Failed) {
		s.afresh = false
	}
	switch chattransport.EventKind(p.Event) {
	case chattransport.EventResult:
		s.enter(p.Turn, transcriptEnded, generation)
	case chattransport.EventExit:
		s.enter(p.Turn, TranscriptInterrupted, generation)
	case chattransport.EventTextDelta:
		if t.draft(p.Message) == nil {
			t.drafts = append(t.drafts, &transcriptDraft{message: p.Message, held: true, lost: true})
		}
	case chattransport.EventText:
		for i, d := range t.drafts {
			if d.message == p.Message {
				t.drafts = append(t.drafts[:i], t.drafts[i+1:]...)
				break
			}
		}
	case chattransport.EventToolUse:
		if t.tools == nil {
			t.tools = map[string]bool{}
		}
		t.tools[p.Tool] = true
	case chattransport.EventToolResult:
		t.tools[p.Tool] = false
	}
}

func (s *SessionTranscript) enter(id string, state TranscriptTurnState, generation uint64) {
	t := s.turns[id]
	if t == nil {
		t = &transcriptTurn{}
		s.turns[id] = t
	}
	s.count(t.state, -1)
	s.count(state, 1)
	t.state, t.generation = state, generation
	if state != TranscriptQueued && state != TranscriptRunning {
		t.stored, t.tools, t.drafts = transcriptPayload{}, nil, nil
	}
}

func (s *SessionTranscript) count(state TranscriptTurnState, n int) {
	switch state {
	case TranscriptRunning:
		s.running += n
		s.open += n
	case TranscriptQueued:
		s.open += n
	}
}

func (t *transcriptTurn) draft(message string) *transcriptDraft {
	for _, d := range t.drafts {
		if d.message == message {
			return d
		}
	}
	return nil
}

// transcriptLineOnly finds what can begin a secret of several words that the
// detectors know only by its end. Such a line is stored when it is whole.
var transcriptLineOnly = regexp.MustCompile(`(?i)\bcurl\b|cookie|-----BEGIN`)

// transcriptWordEnds end a word, also in a script without spaces.
const transcriptWordEnds = " \t。、，！？；："

// transcriptReady is the length of the text that can be stored while more of it
// is coming: whole words, because a secret may still be growing in the last one.
func transcriptReady(text []byte) int {
	line := bytes.LastIndexByte(text, '\n') + 1
	if transcriptLineOnly.Match(text[line:]) {
		return line
	}
	if end := bytes.LastIndexAny(text, transcriptWordEnds); end >= line {
		_, size := utf8.DecodeRune(text[end:])
		return end + size
	}
	return line
}

// stream gathers a fragment and stores the whole words gathered so far when
// there is enough of them or the last ones are some time ago. The caller holds
// mu.
func (s *SessionTranscript) stream(ctx context.Context, id string, t *transcriptTurn, e chattransport.Event, generation uint64) ([]SessionTranscriptRecord, error) {
	if e.IsError || e.Text == "" {
		return nil, nil
	}
	message := transcriptID(e.MessageID)
	d := t.draft(message)
	if d == nil {
		if len(t.drafts) >= transcriptOpenDrafts {
			return nil, nil
		}
		d = &transcriptDraft{message: message}
		t.drafts = append(t.drafts, d)
	}
	if d.lost || len(d.text) > transcriptTextBytes {
		return nil, nil
	}
	gathered := len(d.text)
	d.text = append(d.text, e.Text...)
	// The step grows with the message, so all scans together stay linear.
	now := time.Now()
	if d.held || !d.due(now) {
		return nil, nil
	}
	ready := cleanTranscript(string(d.text[:transcriptReady(d.text)]))
	if len(ready) == d.sent {
		d.scanned, d.stored = len(d.text), now // a word or a line is not whole yet
		return nil, nil
	}
	// A control sequence that ended later can change what was stored.
	if len(ready) < d.sent || len(ready) > transcriptTextBytes || !s.plain(ready) {
		d.held = true
		return nil, nil
	}
	if s.begins(ready) {
		d.scanned, d.stored = len(d.text), now
		return nil, nil
	}
	p := transcriptPayload{Turn: id, Event: string(chattransport.EventTextDelta), Message: message, Text: ready[d.sent:]}
	records, err := s.append(ctx, []hostlog.TranscriptEntry{transcriptEntry(p, generation, true)})
	if err != nil {
		d.text = d.text[:gathered]
		return nil, err
	}
	d.scanned, d.sent, d.stored = len(d.text), len(ready), now
	return records, nil
}

// flush returns the rest of messages that never got their final text, for the
// moment their turn ends. The caller holds mu.
func (s *SessionTranscript) flush(id string, t *transcriptTurn, generation uint64) []hostlog.TranscriptEntry {
	var entries []hostlog.TranscriptEntry
	for _, d := range t.drafts {
		if d.lost {
			continue
		}
		p := transcriptPayload{Turn: id, Event: string(chattransport.EventTextDelta), Message: d.message}
		p.Text, p.Shortened = s.mask(string(d.text))
		p.Shortened = p.Shortened || len(d.text) > transcriptTextBytes
		if sent := cleanTranscript(string(d.text))[:d.sent]; strings.HasPrefix(p.Text, sent) {
			p.Text = p.Text[d.sent:]
		} else {
			// Masking changed what is stored already: replace the whole text.
			p.Event = string(chattransport.EventText)
		}
		if p.Text != "" {
			entries = append(entries, transcriptEntry(p, generation, true))
		}
	}
	return entries
}

var transcriptCSI = regexp.MustCompile(`(?:\x1b\[|\x{9b})[0-?]*[ -/]*(?:[@-~]|$)`)

// cleanTranscript removes terminal controls. They could also hide a secret
// from the detectors.
func cleanTranscript(text string) string {
	return redaction.StripDiagnosticControls(transcriptCSI.ReplaceAllString(text, ""))
}

func (s *SessionTranscript) known() []string {
	if s.secrets == nil {
		return nil
	}
	return s.secrets()
}

// mask cleans a complete text, replaces secrets and then bounds it.
func (s *SessionTranscript) mask(text string) (string, bool) {
	return s.maskWithin(text, transcriptTextBytes)
}

// MaskConversation is the one rule for what a conversation shows and keeps: the
// record, the Web Board and the terminal mask alike.
func MaskConversation(text string, secrets []string) string {
	firewall := security.NewFirewall(security.FirewallConfig{CanarySecrets: secrets})
	text, _ = firewall.Redact(redaction.RedactBoardLinks(cleanTranscript(text)))
	return text
}

func (s *SessionTranscript) maskWithin(text string, limit int) (string, bool) {
	text = MaskConversation(text, s.known())
	if len(text) <= limit {
		return text, false
	}
	return cutTranscript(text, limit), true
}

// begins reports whether the text ends inside a known value of several words.
func (s *SessionTranscript) begins(text string) bool {
	for _, secret := range s.known() {
		for n := min(len(secret)-1, len(text)); n > 0; n-- {
			if strings.HasSuffix(text, secret[:n]) {
				return true
			}
		}
	}
	return false
}

// plain reports whether whole words of an unfinished message can be stored:
// there is nothing to mask in them, nor can they be a part of a known value of
// several lines.
func (s *SessionTranscript) plain(words string) bool {
	for _, secret := range s.known() {
		if strings.Contains(secret, "\n") {
			return false
		}
	}
	masked, _ := s.mask(words)
	return masked == words
}

func cutTranscript(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// transcriptLink reports whether an ID can be a link of a journal record.
func transcriptLink(id string) bool {
	if id == "" || len(id) > transcriptIDBytes {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] <= ' ' || id[i] > '~' {
			return false
		}
	}
	return true
}

// transcriptID keeps a usable provider ID and replaces any other by a stable
// one, so a reply is not lost because of its ID.
func transcriptID(id string) string {
	if transcriptLink(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "id-" + hex.EncodeToString(sum[:16])
}

// transcriptName makes one short line of a tool name.
func transcriptName(name string) string {
	name = strings.Join(strings.Fields(cleanTranscript(strings.ToValidUTF8(name, ""))), " ")
	if name = strings.TrimSpace(cutTranscript(name, transcriptIDBytes)); name == "" {
		return "tool"
	}
	return name
}

func transcriptEntry(p transcriptPayload, generation uint64, shown bool) hostlog.TranscriptEntry {
	kind := transcriptEventKind
	if p.State != "" {
		kind = transcriptTurnKind
	}
	payload, _ := json.Marshal(p) // strings, booleans and numbers always encode
	return hostlog.TranscriptEntry{
		Entry: hostlog.Entry{Generation: generation, Turn: p.Turn, Kind: kind, Payload: payload},
		Shown: shown,
	}
}

func decodeTranscript(r hostlog.TranscriptRecord) (transcriptPayload, error) {
	var p transcriptPayload
	if r.Kind != transcriptTurnKind && r.Kind != transcriptEventKind {
		return p, fmt.Errorf("displayed record %d has an unknown kind", r.TranscriptSeq)
	}
	if err := json.Unmarshal(r.Payload, &p); err != nil || (p.State == "") != (r.Kind == transcriptEventKind) || (p.State == "") == (p.Event == "") {
		return p, fmt.Errorf("displayed record %d cannot be read", r.TranscriptSeq)
	}
	return p, nil
}

// transcriptPayloadAt is the payload of a record for another journal, which
// stamps what it stores with its own time: this one says when it was said.
func transcriptPayloadAt(r hostlog.TranscriptRecord) (hostlog.Payload, error) {
	p, err := decodeTranscript(r)
	if err != nil || p.At != nil || r.At.IsZero() {
		return r.Payload, err
	}
	p.At = &r.At
	return transcriptEntry(p, r.Generation, true).Payload, nil
}

func transcriptRecords(stored []hostlog.TranscriptRecord) ([]SessionTranscriptRecord, error) {
	var out []SessionTranscriptRecord
	for _, r := range stored {
		p, err := decodeTranscript(r)
		if err != nil {
			return nil, err
		}
		record := SessionTranscriptRecord{Session: r.Session, Seq: r.TranscriptSeq, Generation: r.Generation, At: r.At, State: p.State, CutBy: p.CutBy, Carried: p.Carried, Own: p.Own, OtherModel: p.NewModel, Shortened: p.Shortened}
		if p.At != nil {
			record.At = *p.At
		}
		if p.State != "" {
			record.Turn = chattransport.Turn{ID: p.Turn, Text: p.Text, Owner: !p.Notice}
		} else {
			record.Event = chattransport.Event{
				TurnID: p.Turn, Kind: chattransport.EventKind(p.Event), MessageID: p.Message, Text: p.Text,
				ToolID: p.Tool, ToolName: p.ToolName, IsError: p.Failed,
			}
			record.JournalNote = control.JournalNote{Note: p.Note, Detail: control.Text(p.Detail), Quiet: p.Quiet,
				Output: control.Text(p.ToolOutput), HasOutput: p.ToolOutput != "", Engine: p.Engine, FirstWordsMs: p.FirstWordsMs}
			if p.Event == string(chattransport.EventResult) {
				record.Model = p.Model
			}
			used := chattransport.Usage{OutputTokens: p.Output, ModelMs: p.ModelMs, InputTokens: p.Input, CacheReadTokens: p.CacheRead, CacheWriteTokens: p.CacheWrite}
			if used != (chattransport.Usage{}) {
				record.Usage = &used
			}
		}
		out = append(out, record)
	}
	return out, nil
}
