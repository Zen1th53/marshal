package conversation

import "time"

// File is one file attached to a message.
type File struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// Message is what the user says to the Marshal.
type Message struct {
	// Sources lists the turn IDs behind a forwarded message, including its earlier sources.
	Sources      []string
	Conversation string // empty starts a new conversation
	Text         string
	Files        []File

	// What the user left open is empty. An existing conversation then goes on as
	// in its last turn, a new one begins as Needs.Start says.
	Engine string
	Model  string
	Effort string

	// Account is the id of one of the engine's accounts. Where it is left open, a
	// conversation stays with its account on the same engine. Otherwise
	// Needs.DefaultAccount supplies the account for a new session.
	Account string

	// PermissionMode is the id of one of the engine's own permission modes: what
	// it does by itself and what it asks about. It belongs to the conversation.
	// Where it is left open, an existing conversation stays in its mode as long as
	// it stays with its engine; otherwise Needs.StartMode says it. A message takes
	// another mode, also the engine's start mode, by naming its id.
	PermissionMode string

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
	// none; Head.SetVoices takes it away. A message whose lead is the present second
	// makes the two change places.
	Second *Voice
	// Who answers this message where two models are chosen: empty for both, or only one.
	Who Seat
	// Discuss asks for a whole discussion of this message: the lead answers its adviser before
	// it changes anything, and begins only after the adviser has answered. It counts for this
	// message alone, and does nothing where the adviser is not asked.
	Discuss bool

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
	Oldest  time.Time `json:"oldest,omitzero"`
	Sources []string  `json:"sources,omitempty"`
	Turn    string    `json:"turn,omitempty"` // stable source turn, empty when unknown
	User    string    `json:"user,omitempty"`
	Reply   string    `json:"reply,omitempty"`

	Withheld bool `json:"-"` // as in Turn, only in Conversation.Before and Turn.Before of Head.Open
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
	// come: that the message is sent, the engine is started or installed, its first word
	// is waited for. It is the first event of every reply, so a window has true words from
	// the first moment, and Thinking comes only when the engine says that it thinks.
	// A new line replaces the one before it. It holds until anything else of the reply
	// comes, and it is not saved.
	Progress EventKind = "progress"

	// Answered says that a question has got its answer, in this window or in
	// another one: Question, with only ID and Answer. Without Answer the answer
	// did not reach the engine and the question is open again.
	Answered  EventKind = "answered"
	Withdrawn EventKind = "withdrawn" // Question.ID no longer accepts an answer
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
	// WrittenAnew says that the engine has given up the end of its reply so far and writes it
	// anew. Text is that end, as it was told: it is taken away, also behind a thought.
	WrittenAnew EventKind = "anew"
	// VoiceStarted and VoiceEnded stand around the reply of one of two models: Voice says
	// which, and Facts names it. They come only where two are chosen, for each that is
	// asked. VoiceEnded has the facts line, Stopped as in Finished, or in Text why it
	// failed, with Button and SignIn. It does not end the stream: that is
	// done by one Finished or Failed for the whole turn, which is that of the lead where
	// the lead was asked. A window shows no second line for that one.
	VoiceStarted EventKind = "voice-started"
	VoiceEnded   EventKind = "voice-ended"
	// Exchanged stands around each round of a discussion of the two: Exchange, first without
	// a Result, before the words that belong to it, and once more with it, behind them. Voice
	// says who speaks. The same exchange stands in the saved reply, where To is put right when
	// the words did not go out after all; see Part.Exchange. At the end of a round of the
	// adviser Facts names the model that really answered, which can be another than the
	// chosen one.
	// VoiceStarted and VoiceEnded still come once for each of the two, around the whole
	// discussion.
	Exchanged EventKind = "exchanged"
)

// Event is one event of a reply. The engine's stream and the stream Take
// returns both use it; an engine leaves Conversation, Turn, Stopped, EndedByMarshal,
// Question.At and Facts.Sent empty and never sends Answered. A Failed of an engine
// may name engine and model in Facts, and then the tokens too: a stopped reply has used
// some. Facts.Duration of an engine is not used.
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
	Unchanged      bool    // only with Finished; as in Turn
	Button         *Button // only with Failed; nil when no click helps
	SignIn         *SignIn // only with Failed; nil when a sign-in is not what helps
	Steps          []Step  // only with StepsTold
	Quiet          Quiet   // only with CommandQuiet

	PermissionMode string // the id of the engine's permission mode; only with ModeChanged

	// Limit says that the message failed because a usage limit is reached. Only an
	// engine sets it, with Failed. The user is then asked what to do, inside the
	// same turn, so the Failed itself is not passed on; of two models Limited says it.
	Limit *Limit
	Added *Added // only with AddedToTurn

	Exchange *Exchange // only with Exchanged

	// Missing is with Failed, and with VoiceEnded that failed: the engine is not on this
	// computer, so to send the message to it again does not help.
	Missing     bool
	AccountGone bool // the chosen account is gone, but the engine may have others

	// Useless is with Failed, and with VoiceEnded that failed: to send the message again does
	// not help for another reason, such as that the second changed a file and would do so
	// again. Text says it, so no window should advise to send the message again.
	Useless bool
	// Limited is with the same events: a usage limit was the reason, so nothing is broken and
	// there is nothing to report. Nothing goes out again by itself.
	Limited bool

	// Held is with the same events: Marshal itself kept the message back, such as after a memory
	// was forgotten. The engine was not asked, so it did not fall silent and nothing is broken.
	Held bool

	// Voice says whose reply the event belongs to where two models are chosen. It is empty
	// for what belongs to the whole turn, and always with one model.
	Voice Seat
}

// Limit is a usage limit that is reached.
type Limit struct {
	Until time.Time // when it is free again; zero when that is not known
}

// Added is what the user added to a running turn.
type Added struct {
	ID    string `json:"id,omitempty"` // the waiting message, for recovery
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

	// Worked is how long this one of two that discuss worked itself, in all its rounds: the
	// time to show, and the one that its tokens belong to. Not in it are the rounds of the
	// other one, and what was waited for whose way it is or for a limit. 0 is without a
	// discussion, and then Duration counts.
	Worked time.Duration `json:"worked,omitempty"`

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
	// Exchange stands before the parts of one round of a discussion of two models, up to the
	// next one. Only a turn in which both were asked has any, and an answer of the adviser alone
	// that was refused; see Exchange.Refused.
	Exchange *Exchange `json:"exchange,omitempty"`
}

// Exchange is one round of the discussion of the lead and its adviser: who speaks, to whom and
// what became of it. Turn.ID and Number name it for good.
type Exchange struct {
	Number int  `json:"number"` // 1, 2, 3 … in the order they spoke, over both replies
	From   Seat `json:"from"`
	// To is who was told these words. It is empty when they went to the user alone.
	To     Seat           `json:"to,omitempty"`
	Kind   ExchangeKind   `json:"kind"`
	Result ExchangeResult `json:"result,omitempty"` // empty only while it is coming
	At     time.Time      `json:"at"`               // when it began
	// CutShort says that the time for it was over, so its words are only a beginning.
	CutShort bool `json:"cutShort,omitempty"`
	// Why is a plain sentence with ExchangeNotReached, and where the words were not passed on.
	Why string `json:"why,omitempty"`
	// Refused says that Needs.Advised did not take it, so these words go to no other model.
	Refused bool `json:"refused,omitempty"`

	// Only with Needs.Advised: where it stands, and what was said.
	Conversation string `json:"-"`
	Turn         string `json:"-"`
	Text         string `json:"-"`
}

// ExchangeKind says what a round is about.
type ExchangeKind string

const (
	ExchangeGuidance   ExchangeKind = "guidance"    // the adviser, before the lead begins
	ExchangeToAdviser  ExchangeKind = "to-adviser"  // the lead works, or says what it has against the advice
	ExchangeAnswer     ExchangeKind = "answer"      // the adviser answers the lead
	ExchangeLook       ExchangeKind = "look"        // the adviser looks at the result
	ExchangeRepair     ExchangeKind = "repair"      // the lead answers the objection
	ExchangeSecondLook ExchangeKind = "second-look" // the adviser looks at the points it raised
	ExchangeDirect     ExchangeKind = "direct"      // the adviser alone answers the user
)

// ExchangeResult is what became of a round. Silence is told as such and never as agreement.
type ExchangeResult string

const (
	ExchangeGuided     ExchangeResult = "guidance-given"
	ExchangeNothing    ExchangeResult = "nothing-to-add"
	ExchangeAnswered   ExchangeResult = "answered"
	ExchangeAgreed     ExchangeResult = "agreed"
	ExchangeObjected   ExchangeResult = "objected"
	ExchangeNoVerdict  ExchangeResult = "no-verdict"  // it said something, and not whether it agrees
	ExchangeNotReached ExchangeResult = "not-reached" // it gave no answer of use
	ExchangeStopped    ExchangeResult = "stopped"     // by the user, by the end of Marshal or, with CutShort, by the clock

	ExchangeAsked  ExchangeResult = "asked"   // the lead said something to its adviser and waits for the answer
	ExchangeWentOn ExchangeResult = "went-on" // the lead went on without an answer to its adviser
)

// Turn is one message of the user and the reply to it.
type Turn struct {
	// Withheld says that no engine is told this turn any more, although the user still sees
	// it, such as after a memory was forgotten. A window marks the turn with it. Head.Open
	// finds it out anew each time and it is not saved. It is false while the turn runs.
	Withheld bool `json:"-"`

	QueuedAt  time.Time `json:"queuedAt,omitzero"`
	Sources   []string  `json:"sources,omitempty"`
	ID        string    `json:"id"`
	Text      string    `json:"text"`                // the user's message
	About     string    `json:"about,omitempty"`     // as in Message: not typed by the user
	AboutName string    `json:"aboutName,omitempty"` // as in Message
	Before    []Said    `json:"before,omitempty"`    // as in Message: only in a first turn
	Origin    *Origin   `json:"origin,omitempty"`    // as in Message: only in a first turn
	Files     []File    `json:"files,omitempty"`
	Account   string    `json:"account,omitempty"` // as in Message
	Engine    string    `json:"engine"`            // what this message was sent with, also when the user left it open
	Model     string    `json:"model"`
	Effort    string    `json:"effort"`

	// PermissionMode is the id of the engine's permission mode that the message
	// was sent with, or of the one the engine went over to during the turn. The
	// next message goes on in it. Empty is the engine's own start mode.
	PermissionMode string `json:"permissionMode,omitempty"`
	// ModeUnknown says that Needs.StartMode failed, so the message was not sent.
	ModeUnknown bool `json:"modeUnknown,omitempty"`

	After []string  `json:"after,omitempty"` // lines shown below the turn, in order
	Notes []string  `json:"notes,omitempty"` // plain sentences about the engine's session
	Steps []Step    `json:"steps,omitempty"` // the engine's list of what there is to do, as it was told last
	Reply []Part    `json:"reply,omitempty"` // in the order it arrived
	State TurnState `json:"state"`
	// CutOff says the window or Marshal closed while the reply was coming or
	// waiting for a limit. Reply keeps what arrived before the last save. While
	// this is the last turn, a window offers Head.SendAgain and Head.Leave.
	CutOff bool   `json:"cutOff,omitempty"`
	Retry  string `json:"retry,omitempty"` // queued retry committed by SendAgain
	// EndedByMarshal says of a turn with TurnStopped that the user did not stop it:
	// Marshal ended, by accident or because it was closed, or the window that sent
	// the message was closed. Unlike CutOff it stays after Head.SendAgain and
	// Head.Leave, and in a copy. Without a known end Facts.Duration is 0.
	EndedByMarshal bool `json:"endedByMarshal,omitempty"`
	// Unchanged says of a turn with TurnFinished that the lead and its adviser discussed it, and
	// that Marshal sees no change in the folder and no work that was ordered. If the message was
	// an order, it can still be open: Marshal does not know that, so a window should not say
	// that nothing waits for the user. A line in After says the same.
	Unchanged bool `json:"unchanged,omitempty"`
	// ReplayRevision is the permission under which the session received its context.
	ReplayRevision string `json:"replayRevision,omitempty"`
	// EngineSession is the engine's own name of the session, see Engine.Key.
	EngineSession string `json:"engineSession,omitempty"`

	Failure     string  `json:"failure,omitempty"`     // one plain sentence
	Missing     bool    `json:"missing,omitempty"`     // with Failure; as in Event
	AccountGone bool    `json:"accountGone,omitempty"` // with Failure; as in Event
	Useless     bool    `json:"useless,omitempty"`     // with Failure; as in Event
	Limited     bool    `json:"limited,omitempty"`     // with Failure; as in Event
	Held        bool    `json:"held,omitempty"`        // with Failure; as in Event
	Button      *Button `json:"button,omitempty"`      // with Failure; nil when no click helps
	SignIn      *SignIn `json:"signIn,omitempty"`      // with Failure; nil when a sign-in is not what helps
	Facts       Facts   `json:"facts"`

	// Second is the model that was chosen beside the lead, or nil with one model. All
	// fields above are then the lead's, also when only the second was asked; State,
	// EndedByMarshal and Failure are then the second's, and Reply is empty.
	Second *Voice `json:"second,omitempty"`
	Who    Seat   `json:"who,omitempty"` // as in Message
	// Discuss is as in Message. It is false where the adviser was not asked.
	Discuss bool `json:"discuss,omitempty"`
	// SecondReply is what the second said; nil when it was not asked.
	SecondReply *SecondReply `json:"secondReply,omitempty"`
}

// SecondReply is the reply of Turn.Second. The fields are as in Turn.
type SecondReply struct {
	Notes []string  `json:"notes,omitempty"`
	Steps []Step    `json:"steps,omitempty"`
	Reply []Part    `json:"reply,omitempty"`
	State TurnState `json:"state"`
	// CutOff says that Marshal itself ended before the reply did. Where the lead was done,
	// Turn.CutOff is false and this one is true, and Head.SendAgain and Head.Leave are
	// offered all the same: the message then goes to the second alone. It is false again
	// after one of them, and when another model or none is the second now.
	CutOff         bool    `json:"cutOff,omitempty"`
	EndedByMarshal bool    `json:"endedByMarshal,omitempty"`
	ReplayRevision string  `json:"replayRevision,omitempty"`
	EngineSession  string  `json:"engineSession,omitempty"`
	Failure        string  `json:"failure,omitempty"`
	Missing        bool    `json:"missing,omitempty"`
	AccountGone    bool    `json:"accountGone,omitempty"` // with Failure; as in Event
	Useless        bool    `json:"useless,omitempty"`
	Limited        bool    `json:"limited,omitempty"`
	Held           bool    `json:"held,omitempty"`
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
// with when it was copied, or what was chosen since with Head.SetVoices. The fields are as in
// Turn, and empty where nothing is known.
type Settings struct {
	Engine         string `json:"engine,omitempty"`
	Account        string `json:"account,omitempty"`
	Model          string `json:"model,omitempty"`
	Effort         string `json:"effort,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	ModeUnknown    bool   `json:"modeUnknown,omitempty"` // Needs.StartMode is asked again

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
