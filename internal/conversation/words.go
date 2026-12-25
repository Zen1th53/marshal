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

	// What the user left open is empty. An existing conversation then goes on as
	// in its last turn, a new one begins as Needs.Start says.
	Engine string
	Model  string
	Effort string

	// Account is the id of one of the engine's accounts. Where it is left open, a
	// conversation stays with the one that was chosen at a limit, as long as it
	// stays with its engine; otherwise it is empty, which is the one
	// that Marshal uses with the engine everywhere.
	Account string

	// PermissionMode is the id of one of the engine's own permission modes: what
	// it does by itself and what it asks about. It belongs to the conversation.
	// Where it is left open, an existing conversation stays in its mode as long as
	// it stays with its engine; otherwise Needs.StartMode says it. A message takes
	// another mode, also the engine's start mode, by naming its id.
	PermissionMode string

	// FileChanges is replaced by PermissionMode and stays only until nobody sets
	// it any more.
	FileChanges FileChanges // empty is what Needs.Start says now, also in an existing conversation

	// About is a text for the engine that the user did not type, such as what a
	// chosen part of a drawing is. It goes in front of Text and is saved beside it.
	About string
	// AboutName is the name of what About is, for the screen, such as that of the
	// chosen part. The engine is not told it.
	AboutName string

	// Before is what was said elsewhere before a new conversation, oldest first.
	// Every session of the conversation that does not know it is told it, and it
	// is saved with the first turn. In an existing conversation it does nothing.
	Before []Said

	// Second is another model that answers beside the one above, which is the lead then.
	// Where it is nil, an existing conversation keeps the second it has, and a new one has
	// none; Head.RemoveSecond takes it away. A message whose lead is the present second
	// makes the two change places.
	Second *Voice
	// Who answers this message where two models are chosen: empty for both, or only one.
	Who Seat

	actsOn string // as in Turn.ActsOn

	// Origin is a conversation that the user had with an engine itself and goes on with
	// here, in a new conversation. Marshal cannot read what was said there, so the first
	// message goes to that engine and account, whatever else it names. In an existing
	// conversation it does nothing.
	Origin *Origin
}

// Seat is the place of one of two models in a conversation. Empty is both of them, or the
// only one.
type Seat string

const (
	SeatLead   Seat = "lead"   // it is the Marshal: it does the work and asks the user
	SeatSecond Seat = "second" // it only advises
)

// Voice is a model that answers beside the lead. The fields are as in Message.
type Voice struct {
	Engine  string `json:"engine"`
	Account string `json:"account,omitempty"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	// PermissionMode is the one that it had as the lead and gets back when it is the lead
	// again. As the second it only reads and plans, whatever stands here.
	PermissionMode string `json:"permissionMode,omitempty"`
}

// Origin is a conversation that only an engine can read.
type Origin struct {
	Engine  string `json:"engine"`            // as in Message
	Account string `json:"account,omitempty"` // as in Message
	Session string `json:"session"`           // the engine's own name of it, as in Engine.Key
	Title   string `json:"title,omitempty"`   // for the screen
}

// Said is what both sides said in one turn. Either may be empty.
type Said struct {
	User  string `json:"user,omitempty"`
	Reply string `json:"reply,omitempty"`
}

// FileChanges says whether the engine asks before it changes files. It is
// replaced by the engines' own permission modes.
type FileChanges string

const (
	ChangesFree     FileChanges = "free"      // it changes files in the project's folder by itself
	ChangesAskFirst FileChanges = "ask-first" // every change is a question first
)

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
	// come: that the message is sent, the engine is started or installed, its first word
	// is waited for. It is the first event of every reply, so a window has true words from
	// the first moment, and Thinking comes only when the engine says that it thinks.
	// A new line replaces the one before it. It holds until anything else of the reply
	// comes, and it is not saved.
	Progress EventKind = "progress"

	// Answered says that a question has got its answer, in this window or in
	// another one: Question, with only ID and Answer. Without Answer the answer
	// did not reach the engine and the question is open again.
	Answered EventKind = "answered"
	// ContextFilled tells how full the engine's context is: Context.
	ContextFilled EventKind = "context"
	// Note is a plain sentence, in Text, about the engine's session, such as a
	// tool that is not available. It stays with the turn; see Turn.Notes.
	Note EventKind = "note"
	// ModeChanged says that the engine is in another of its permission modes now:
	// PermissionMode. The conversation goes on in it; see Turn.PermissionMode.
	ModeChanged EventKind = "mode"
	// AddedToTurn says that the user added something to the running turn: Added. It
	// comes only when Engine.Add is set.
	AddedToTurn EventKind = "added"
	// StepsTold is the engine's own list of what there is to do: Steps, the whole
	// list each time, and empty when there is none any more. The last one stays with
	// the turn; see Turn.Steps.
	StepsTold EventKind = "steps"
	// TriesAgain says that the engine tries something again by itself: why, in Text.
	// It holds until anything else of the reply comes, and it is not saved.
	TriesAgain EventKind = "retry"
	// CommandQuiet says that a command runs and has written nothing for some time,
	// so it may wait for an input that nobody can give: Quiet. It holds until
	// something new comes of that activity, and it is not saved.
	CommandQuiet EventKind = "quiet"
	// VoiceStarted and VoiceEnded stand around the reply of one of two models: Voice says
	// which, and Facts names it. They come only where two are chosen, for each that is
	// asked. VoiceEnded has the facts line, Stopped as in Finished, or in Text why it
	// failed, with Button, SignIn, Limit and Silent. It does not end the stream: that is
	// done by one Finished or Failed for the whole turn, which is that of the lead where
	// the lead was asked. A window shows no second line for that one.
	VoiceStarted EventKind = "voice-started"
	VoiceEnded   EventKind = "voice-ended"
)

// Event is one event of a reply. The engine's stream and the stream Take
// returns both use it; an engine leaves Conversation, Turn, Stopped, EndedByMarshal,
// Question.At and Facts.Sent empty and never sends Answered. A Failed of an engine
// may name engine and model in Facts, and then the tokens and the duration too: a stopped
// reply has used some.
type Event struct {
	Kind           EventKind
	Conversation   string // set on every event of Take
	Turn           string // the id of the turn, as in Turn.ID and News.Turn; set on every event of Take
	Text           string
	On             bool
	Activity       Activity
	Question       Question
	Facts          Facts
	Context        Context
	Stopped        bool
	EndedByMarshal bool    // only with Stopped; as in Turn
	Button         *Button // only with Failed; nil when no click helps
	SignIn         *SignIn // only with Failed; nil when a sign-in is not what helps
	Steps          []Step  // only with StepsTold
	Quiet          Quiet   // only with CommandQuiet

	PermissionMode string // the id of the engine's permission mode; only with ModeChanged

	// Limit says that the message failed because a usage limit is reached. An
	// engine sets it with Failed. The user is then asked what to do, inside the
	// same turn, so the Failed itself is not passed on.
	Limit *Limit
	Added *Added // only with AddedToTurn

	// Missing is with Failed, and with VoiceEnded that failed: the engine is not on this
	// computer, so to send the message to it again does not help.
	Missing bool

	// Useless is with Failed, and with VoiceEnded that failed: to send the message again does
	// not help for another reason, such as that the second changed a file and would do so
	// again. Text says it, so no window should advise to send the message again.
	Useless bool
	// Limited is with the same events: a usage limit was the reason, so nothing is broken and
	// there is nothing to report. Nothing goes out again by itself.
	Limited bool

	// Voice says whose reply the event belongs to where two models are chosen. It is empty
	// for what belongs to the whole turn, and always with one model.
	Voice  Seat
	Silent *Silent // only with VoiceEnded, when it failed
}

// Silent says that one of two models gave no whole reply, and offers to go on with the
// other one alone: Head.GoOnWithOne(conversation, GoOnWith).
type Silent struct {
	Voice    Seat   `json:"voice"`
	Text     string `json:"text"` // a plain sentence
	GoOnWith Seat   `json:"goOnWith"`
	Button   string `json:"button"` // the title of the click
}

// Limit is a usage limit that is reached.
type Limit struct {
	Until time.Time // when it is free again; zero when that is not known
}

// Added is what the user added to a running turn.
type Added struct {
	Text  string `json:"text"`
	Files []File `json:"files,omitempty"`
}

// Button is the one click that helps after a failure: it opens a web address.
type Button struct {
	Title   string `json:"title"`
	Address string `json:"address"`
}

// SignIn says that a sign-in helps after a failure, and where. A window can start
// it with one click. Button, when there is one, is for where that is not possible.
type SignIn struct {
	Engine  string `json:"engine"`
	Account string `json:"account,omitempty"` // empty is the engine's usual one, also when Marshal uses another
}

// Step is one line of the engine's own list of what there is to do.
type Step struct {
	Text  string        `json:"text"`
	State ActivityState `json:"state"` // StepWaiting, ActivityStarted or ActivityDone
}

// Quiet is a command that runs and has written nothing for some time.
type Quiet struct {
	Activity string // Activity.ID
	Title    string
	For      time.Duration
}

// Context is how much of the engine's context is used, in tokens. 0 is not known.
type Context struct {
	Used int
	Size int
}

// ActivityState is how far an activity is.
type ActivityState string

const (
	ActivityStarted ActivityState = "started"
	ActivityDone    ActivityState = "done"
	ActivityFailed  ActivityState = "failed"
	StepWaiting     ActivityState = "waiting" // only of a Step
)

// Activity is one use of a tool by the engine.
type Activity struct {
	ID    string        `json:"id"`
	Title string        `json:"title"`
	State ActivityState `json:"state"`
	// Output is the end of what it wrote, such as the last lines of a command and
	// why it failed. A new one replaces the one before, and an empty one leaves it.
	Output string `json:"output,omitempty"`
	// Cut says that the beginning of Output is missing.
	Cut bool `json:"cut,omitempty"`
	// Change is what the activity changed in files, also when nobody was asked about it:
	// lines that begin with "- ", "+ " or two spaces, as in Question.Text. Mostly empty.
	Change string `json:"change,omitempty"`
	// Declined is with ActivityFailed: it did not go wrong, but was refused. It is told of
	// the steps of the second of two models, whose requests Marshal answers with no and whose
	// mode lets it change no file, of a change that nobody was asked about in a mode in which the
	// engine only reads, and of others where the engine says so. A no of the user stands in Question.Answer.
	Declined bool `json:"declined,omitempty"`
	// Took is how long an ended activity ran, in nanoseconds. 0 is not known.
	Took time.Duration `json:"took,omitempty"`
}

// Question is a question or a permission request inside a turn.
type Question struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Reason string `json:"reason,omitempty"` // why the engine asks, in its own words, so it is no fact; mostly empty
	// Plan is the plan that the engine wants approved, whole, as Markdown. Text can
	// hold it too, as plain lines under its first one, so a window shows one of the
	// two. Empty where the question is about no plan.
	Plan    string   `json:"plan,omitempty"`
	Choices []Choice `json:"choices"`
	// At is when it was asked, the same for every window, however late it looks. It
	// is not saved: a saved question waits for nobody.
	At     time.Time `json:"-"`
	Answer string    `json:"answer,omitempty"` // the ID of the chosen choice: in a saved turn, and when it was answered before this window was told
	Words  string    `json:"words,omitempty"`  // what the user wrote with the answer, see Head.AnswerWith; in a saved turn and with Answered
}

// Choice is one possible answer, given with one click.
type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	No    bool   `json:"no,omitempty"` // the choice refuses what was asked
}

// Facts is the line under a reply. Tokens are 0 when the engine does not tell them.
type Facts struct {
	Engine    string        `json:"engine"`
	Model     string        `json:"model"`
	TokensIn  int           `json:"tokensIn"`
	TokensOut int           `json:"tokensOut"`
	Duration  time.Duration `json:"duration"` // nanoseconds; what the user waited, from Sent to the end
	Sent      time.Time     `json:"sent"`     // when the user's message was sent

	// EngineDuration is the engine's own part of Duration, in nanoseconds: without
	// an installation and the opening of the session. An engine tells it as Duration.
	EngineDuration time.Duration `json:"engineDuration,omitempty"`
	// The last ContextFilled of the turn. 0 is not known.
	ContextUsed int `json:"contextUsed,omitempty"`
	ContextSize int `json:"contextSize,omitempty"`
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
	Text string `json:"text,omitempty"`
	// Thought is what the engine thought before the next part, where it tells that; of a
	// very long one only the end. No engine is told it again, and Find does not look at it.
	Thought  string    `json:"thought,omitempty"`
	Activity *Activity `json:"activity,omitempty"`
	Question *Question `json:"question,omitempty"`
	Added    *Added    `json:"added,omitempty"` // the user's own words, see Head.SendNow
}

// Turn is one message of the user and the reply to it.
type Turn struct {
	ID          string      `json:"id"`
	Text        string      `json:"text"`                // the user's message
	About       string      `json:"about,omitempty"`     // as in Message: not typed by the user
	AboutName   string      `json:"aboutName,omitempty"` // as in Message
	Before      []Said      `json:"before,omitempty"`    // as in Message: only in a first turn
	Origin      *Origin     `json:"origin,omitempty"`    // as in Message: only in a first turn
	Files       []File      `json:"files,omitempty"`
	Account     string      `json:"account,omitempty"` // as in Message
	Engine      string      `json:"engine"`            // what this message was sent with, also when the user left it open
	Model       string      `json:"model"`
	Effort      string      `json:"effort"`
	FileChanges FileChanges `json:"fileChanges,omitempty"` // replaced by PermissionMode

	// PermissionMode is the id of the engine's permission mode that the message
	// was sent with, or of the one the engine went over to during the turn. The
	// next message goes on in it. Empty is the engine's own start mode.
	PermissionMode string `json:"permissionMode,omitempty"`
	// ModeUnknown says that Needs.StartMode failed, so the message was not sent.
	ModeUnknown bool `json:"modeUnknown,omitempty"`

	Notes []string  `json:"notes,omitempty"` // plain sentences about the engine's session
	Steps []Step    `json:"steps,omitempty"` // the engine's list of what there is to do, as it was told last
	Reply []Part    `json:"reply,omitempty"` // in the order it arrived
	State TurnState `json:"state"`
	// CutOff says that Marshal itself ended before the turn did, so nobody knows
	// how far the engine came (Reply has what had come up to about two seconds before), or that the message was still waiting for a limit
	// when its window or Marshal closed. State is then TurnStopped. While such a turn is the
	// last one, a window offers two clicks: Head.SendAgain and Head.Leave.
	CutOff bool `json:"cutOff,omitempty"`
	// EndedByMarshal says of a turn with TurnStopped that the user did not stop it:
	// Marshal ended, by accident or because it was closed, or the window that sent
	// the message was closed. Unlike CutOff it stays after Head.SendAgain and
	// Head.Leave, and in a copy. Without a known end Facts.Duration is 0.
	EndedByMarshal bool `json:"endedByMarshal,omitempty"`
	// Again says that the message had been sent before; see Head.SendAgain.
	Again bool `json:"again,omitempty"`
	// EngineSession is the engine's own name of the session, see Engine.Key.
	EngineSession string `json:"engineSession,omitempty"`

	Failure string  `json:"failure,omitempty"` // one plain sentence
	Missing bool    `json:"missing,omitempty"` // with Failure; as in Event
	Useless bool    `json:"useless,omitempty"` // with Failure; as in Event
	Limited bool    `json:"limited,omitempty"` // with Failure; as in Event
	Button  *Button `json:"button,omitempty"`  // with Failure; nil when no click helps
	SignIn  *SignIn `json:"signIn,omitempty"`  // with Failure; nil when a sign-in is not what helps
	Facts   Facts   `json:"facts"`

	// Second is the model that was chosen beside the lead, or nil with one model. All
	// fields above are then the lead's, also when only the second was asked; State,
	// EndedByMarshal and Failure are then the second's, and Reply is empty.
	Second *Voice `json:"second,omitempty"`
	Who    Seat   `json:"who,omitempty"` // as in Message
	// SecondReply is what the second said; nil when it was not asked.
	SecondReply *SecondReply `json:"secondReply,omitempty"`
	// Silent are those that failed. A window offers the click only in the last turn, and
	// only while Conversation.GoesOn has a second.
	Silent []Silent `json:"silent,omitempty"`
	// ActsOn is the turn whose SecondReply the lead was to act on, see Head.LetLeadAct.
	// Text is then empty, and AboutName says what was sent.
	ActsOn string `json:"actsOn,omitempty"`
}

// SecondReply is the reply of Turn.Second. The fields are as in Turn.
type SecondReply struct {
	// PermissionMode is the mode in which the engine only reads and plans; empty when it
	// was not reached.
	PermissionMode string    `json:"permissionMode,omitempty"`
	Notes          []string  `json:"notes,omitempty"`
	Steps          []Step    `json:"steps,omitempty"`
	Reply          []Part    `json:"reply,omitempty"`
	State          TurnState `json:"state"`
	// CutOff says that Marshal itself ended before the reply did. Where the lead was done,
	// Turn.CutOff is false and this one is true, and Head.SendAgain and Head.Leave are
	// offered all the same: the message then goes to the second alone. It is false again
	// after one of them, and when another model or none is the second now.
	CutOff         bool    `json:"cutOff,omitempty"`
	EndedByMarshal bool    `json:"endedByMarshal,omitempty"`
	EngineSession  string  `json:"engineSession,omitempty"`
	Failure        string  `json:"failure,omitempty"`
	Missing        bool    `json:"missing,omitempty"`
	Useless        bool    `json:"useless,omitempty"`
	Limited        bool    `json:"limited,omitempty"`
	Button         *Button `json:"button,omitempty"`
	SignIn         *SignIn `json:"signIn,omitempty"`
	Facts          Facts   `json:"facts"`
}

// Summary is one line in the list of conversations.
type Summary struct {
	ID    string
	Title string
	Last  time.Time // when the last message was sent

	Pinned  bool // it stands before the others; see Head.Pin
	Waiting int  // how many messages wait in it; see Head.Waiting
	Cleared bool // all but its last turn was removed to make room; see Needs.Room
}

// Conversation is one conversation with all its turns, in order.
type Conversation struct {
	Summary
	Turns []Turn
	// GoesOn is what the next message goes out with where it leaves that open.
	GoesOn Settings
	// Before and Origin are as in Message: what stands before the first turn. They are
	// also here when nothing was said yet in a copy that goes back to the beginning.
	Before []Said
	Origin *Origin
}

// Settings is what a conversation goes on with: what its last turn was sent with,
// or, in a copy in which nothing was said yet, what the first conversation went on
// with when it was copied, or what was chosen since with Head.SetSecond, Head.RemoveSecond,
// Head.Swap or Head.GoOnWithOne. The fields are as in Turn, and empty where nothing is known.
type Settings struct {
	Engine         string      `json:"engine,omitempty"`
	Account        string      `json:"account,omitempty"`
	Model          string      `json:"model,omitempty"`
	Effort         string      `json:"effort,omitempty"`
	PermissionMode string      `json:"permissionMode,omitempty"`
	ModeUnknown    bool        `json:"modeUnknown,omitempty"` // Needs.StartMode is asked again
	FileChanges    FileChanges `json:"fileChanges,omitempty"`

	Second *Voice `json:"second,omitempty"` // the model that answers beside this one; nil with one model
}

// Found is one place where a searched text stands. Turn is empty when it
// stands in the title.
type Found struct {
	Conversation string
	Title        string
	Turn         string
	Excerpt      string
	Last         time.Time // when the conversation's last message was sent
	Pinned       bool      // as in Summary
}
