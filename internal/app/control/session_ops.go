package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"reflect"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// Limits of one session operation. The host may accept less.
const (
	MaxSessionText       = 512 << 10
	MaxAttachmentBytes   = 10 << 20
	MaxSessionPage       = 1000
	MaxSessionFolders    = 16
	MaxOwnerCommandInput = 512 << 10
	maxSessionRef        = 200
)

// SessionClient carries out everything an owner can do with a hosted
// conversation, from any terminal or the Web Board. It is apart from Client
// because an endpoint can offer one without the other.
type SessionClient interface {
	SessionOperation(context.Context, SessionCommand) (SessionReply, error)
}

// SessionCommand is one operation of the owner.
type SessionCommand struct {
	// RequestID names the owner's action. The same ID with the same operation
	// has one effect and returns the first reply; with another operation it is
	// refused. Operations that are Repeatable do not need one.
	RequestID string
	ProjectID string
	// Session is the conversation the operation is about. Operations that
	// belong to the project leave it empty.
	Session   string
	Operation SessionOperation
}

// SessionOperation is the closed set of operations below. The set may grow: a
// host refuses a name it does not know, and nothing else changes for the client.
type SessionOperation interface {
	sessionOperation()
	Name() string
	// Validate checks the form only. Whether the operation is possible now is
	// decided by the host.
	Validate() error
}

// Ref is a value that a client gives back exactly as it received it: an ID, or
// the masked label of an account. It is never rewritten, so a Ref that would
// disclose a path, an address or a credential is refused as a whole.
type Ref string

// Valid reports whether the reference can be sent.
func (r Ref) Valid() bool {
	s := string(r)
	if s == "" || len(s) > maxSessionRef || strings.TrimSpace(s) != s || !utf8.ValidString(s) ||
		strings.ContainsFunc(s, unicode.IsControl) || strings.ContainsRune(s, '\\') || path.IsAbs(s) || strings.HasPrefix(s, "~") {
		return false
	}
	return redaction.MaskEmails(s) == s && redaction.DetectCredentialShape(s) == ""
}

// ProjectPath is a file named from the project's top folder, with slashes.
type ProjectPath string

// Valid reports whether the path stays inside the project.
func (p ProjectPath) Valid() bool {
	s := string(p)
	return s != "" && s != "." && len(s) <= 4096 && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl) &&
		!path.IsAbs(s) && path.Clean(s) == s && s != ".." && !strings.HasPrefix(s, "../")
}

// Text is written by a person, a provider or a worker. It can name any file or
// address, so the host masks it before it leaves.
type Text string

// Unknown is a state of its own in every reply: a nil pointer, a nil list or an
// empty string means "not known". It is never zero, "none" or a guess. A known
// empty list is not nil, and JSON keeps the difference.

// JournalCursor is the client's place in one conversation: the last record it
// has, and the host run that told it so. It is durable, unlike Cursor, which
// only says that something changed.
type JournalCursor struct {
	HostEpoch string
	Seq       uint64
}

// JournalReset says why a client must drop what it has and start again.
type JournalReset string

const (
	JournalContinues  JournalReset = ""      // the records follow the cursor
	JournalResetEpoch JournalReset = "epoch" // new cursor, or another host run
	JournalResetCut   JournalReset = "cut"   // later records were removed
	JournalResetAhead JournalReset = "ahead" // the cursor is past the end
)

// Operations.

// ReadJournal returns the displayed conversation after a cursor, together with
// the waiting messages. An empty cursor starts from the beginning. To follow a
// conversation, read again from Next after each event of the session. Before
// asks for the records just before that number instead, for an earlier page.
type ReadJournal struct {
	After  JournalCursor
	Before uint64 `json:",omitempty"`
	Limit  int    `json:",omitempty"` // 0 leaves it to the host
}

// ListQueue returns the waiting messages and those whose fate is not known.
type ListQueue struct{}

// EditQueued changes a message that was not sent. Revision is the one shown. It
// is refused for a message whose text was shown with something masked.
type EditQueued struct {
	Message  Ref
	Revision uint64
	Text     string
}

// RemoveQueued takes a message out of the queue.
type RemoveQueued struct {
	Message  Ref
	Revision uint64
}

// SendQueuedNow sends a waiting message before the others.
type SendQueuedNow struct {
	Message  Ref
	Revision uint64
}

// ContinueQueue lets the messages that a stop held wait for their turn again.
// Held names the ones the owner saw. When another one is held by now, because
// of a later stop, the request is refused and changes nothing.
type ContinueQueue struct{ Held []Ref }

// MessageArrived is the owner's word that an uncertain message reached the
// provider.
type MessageArrived struct{ Message Ref }

// SendMessageAgain repeats an uncertain message under a new ID.
type SendMessageAgain struct{ Message, NewID Ref }

// ReadFacts returns what is known about the conversation and its provider.
type ReadFacts struct{}

// ChooseModel, ChooseLevel and ChooseMode carry the owner's choice for this
// conversation. A value that is not offered is refused and changes nothing.
type ChooseModel struct{ Model Ref }
type ChooseLevel struct{ Level Ref }
type ChooseMode struct{ Mode Ref }

// RunProviderCommand runs one of the provider's own commands. It is a message
// of the owner and gets the same receipt. Command has no leading slash.
type RunProviderCommand struct {
	Command   Ref
	Arguments string `json:",omitempty"`
}

// StopTurn stops this turn and no later one.
type StopTurn struct{ Turn Ref }

// AddToTurn adds a message to this running turn. It is refused when the turn
// has ended; it never starts another one.
type AddToTurn struct {
	Turn, Message Ref
	Text          string
}

// FindFiles lists project files that match what the owner typed.
type FindFiles struct {
	Query string `json:",omitempty"`
	Limit int    `json:",omitempty"`
}

// PutAttachment hands over a picture or file for a later message. FileName
// is only a label.
type PutAttachment struct {
	FileName, MediaType string
	Data                []byte
}

// ListSessions lists the conversations of this project, newest first.
type ListSessions struct {
	Limit int `json:",omitempty"`
}

// NewSession starts a conversation. Without a provider it is the Marshal's; with
// one it is a conversation of the owner's own, beside the Marshal's.
type NewSession struct {
	Provider Ref `json:",omitempty"`
	// From is an earlier conversation of the list that the provider goes on with
	// here, as one of the owner's own. The provider has to be named too.
	From Ref `json:",omitempty"`
	// Folders are more folders, with their full paths, that the agent may work
	// in. The launch is refused when the provider cannot be given them.
	Folders []string `json:",omitempty"`
	// Settings are the provider's own launch settings, such as search=on. The
	// launch is refused for one that the provider's row does not name.
	Settings []string `json:",omitempty"`
	// Worker is the attempt of a worker that has ended. Its provider goes on with
	// its conversation in the worker's own folder. Anew starts a new conversation
	// there instead.
	Worker Ref  `json:",omitempty"`
	Anew   bool `json:",omitempty"`
	// Last continues the Marshal's last conversation instead, if there is one. A
	// window asks so for one of an earlier version, which has no ID here.
	Last bool `json:",omitempty"`
}

// ResumeSession continues an earlier conversation.
type ResumeSession struct{}

// EndSession closes a conversation of the owner's own. Its history stays. A task
// that it was opened on can go back to a worker.
type EndSession struct{}

// CopySession starts a new conversation with the same history.
type CopySession struct{}

// RewindSession takes the conversation back to before this turn. Files are not
// changed back.
type RewindSession struct{ Turn Ref }

// ReadWorkerOutput returns a worker's output. After is Next of the last reply;
// Attempt keeps a viewer from being shown another attempt.
type ReadWorkerOutput struct {
	Worker, Attempt Ref
	After           uint64 `json:",omitempty"`
	Limit           int    `json:",omitempty"`
}

// OwnerCommand runs a Board command in the host. RunID, Attempt and Revision
// name what the owner saw; the host refuses it when that has changed.
type OwnerCommand struct {
	Client   Ref
	Command  Ref
	RunID    Ref             `json:",omitempty"`
	Attempt  Ref             `json:",omitempty"`
	Revision int64           `json:",omitempty"`
	Input    json.RawMessage `json:",omitempty"`
}

// AnswerCodexCard answers the question about a used-up Codex account. Nothing
// else switches an account.
type AnswerCodexCard struct {
	Card, Candidate Ref
	Choice          CodexCardChoice
}

// CodexCardChoice is one of the two answers.
type CodexCardChoice string

const (
	CodexCardSwitch CodexCardChoice = "switch"
	CodexCardWait   CodexCardChoice = "wait"
)

// BeginSignIn asks for the provider's own sign-in program, to be run in the
// terminal of this client. EndSignIn returns that terminal; the host then
// checks for itself whether the provider is signed in. Neither carries any
// sign-in data.
type BeginSignIn struct{ Client, Provider Ref }
type EndSignIn struct {
	Client, Handover Ref
	Finished         bool // the program ran to its end
}

// ClientJoined says that a terminal or browser is open. A client repeats it
// before the lease in the reply ends, because one that is killed cannot say
// that it left.
type ClientJoined struct {
	Client Ref
	Kind   ClientKind
}

// ClientLeft ends the lease of a client.
type ClientLeft struct{ Client Ref }

// ListPermissions returns the permission requests of agents that wait for the
// owner. The event target "permissions", or the conversation, says that they
// changed.
type ListPermissions struct{}

// AnswerPermission is the owner's answer to one of them. The first valid answer
// counts.
type AnswerPermission struct {
	ID     Ref
	Allow  bool
	Reason string `json:",omitempty"`
}

// ClientKind says what kind of surface a client is.
type ClientKind string

const (
	ClientTerminal ClientKind = "terminal"
	ClientBrowser  ClientKind = "browser"
)

func (ReadJournal) sessionOperation()        {}
func (ListQueue) sessionOperation()          {}
func (EditQueued) sessionOperation()         {}
func (RemoveQueued) sessionOperation()       {}
func (SendQueuedNow) sessionOperation()      {}
func (ContinueQueue) sessionOperation()      {}
func (MessageArrived) sessionOperation()     {}
func (SendMessageAgain) sessionOperation()   {}
func (ReadFacts) sessionOperation()          {}
func (ChooseModel) sessionOperation()        {}
func (ChooseLevel) sessionOperation()        {}
func (ChooseMode) sessionOperation()         {}
func (RunProviderCommand) sessionOperation() {}
func (StopTurn) sessionOperation()           {}
func (AddToTurn) sessionOperation()          {}
func (FindFiles) sessionOperation()          {}
func (PutAttachment) sessionOperation()      {}
func (ListSessions) sessionOperation()       {}
func (NewSession) sessionOperation()         {}
func (ResumeSession) sessionOperation()      {}
func (CopySession) sessionOperation()        {}
func (EndSession) sessionOperation()         {}
func (RewindSession) sessionOperation()      {}
func (ReadWorkerOutput) sessionOperation()   {}
func (ReadOutput) sessionOperation()         {}
func (OwnerCommand) sessionOperation()       {}
func (AnswerCodexCard) sessionOperation()    {}
func (BeginSignIn) sessionOperation()        {}
func (EndSignIn) sessionOperation()          {}
func (ClientJoined) sessionOperation()       {}
func (ClientLeft) sessionOperation()         {}
func (ListPermissions) sessionOperation()    {}
func (AnswerPermission) sessionOperation()   {}

func (ReadJournal) Name() string        { return "session/journal" }
func (ListQueue) Name() string          { return "queue/list" }
func (EditQueued) Name() string         { return "queue/edit" }
func (RemoveQueued) Name() string       { return "queue/remove" }
func (SendQueuedNow) Name() string      { return "queue/send-now" }
func (ContinueQueue) Name() string      { return "queue/continue" }
func (MessageArrived) Name() string     { return "message/arrived" }
func (SendMessageAgain) Name() string   { return "message/send-again" }
func (ReadFacts) Name() string          { return "session/facts" }
func (ChooseModel) Name() string        { return "session/model" }
func (ChooseLevel) Name() string        { return "session/level" }
func (ChooseMode) Name() string         { return "session/mode" }
func (RunProviderCommand) Name() string { return "session/command" }
func (StopTurn) Name() string           { return "turn/stop" }
func (AddToTurn) Name() string          { return "turn/add" }
func (FindFiles) Name() string          { return "files/find" }
func (PutAttachment) Name() string      { return "attachment/put" }
func (ListSessions) Name() string       { return "session/list" }
func (NewSession) Name() string         { return "session/new" }
func (ResumeSession) Name() string      { return "session/resume" }
func (CopySession) Name() string        { return "session/copy" }
func (EndSession) Name() string         { return "session/end" }
func (RewindSession) Name() string      { return "session/rewind" }
func (ReadWorkerOutput) Name() string   { return "worker/output" }
func (ReadOutput) Name() string         { return "session/output" }
func (OwnerCommand) Name() string       { return "owner/command" }
func (AnswerCodexCard) Name() string    { return "codex/answer" }
func (BeginSignIn) Name() string        { return "sign-in/begin" }
func (EndSignIn) Name() string          { return "sign-in/end" }
func (ClientJoined) Name() string       { return "client/joined" }
func (ClientLeft) Name() string         { return "client/left" }
func (ListPermissions) Name() string    { return "permission/list" }
func (AnswerPermission) Name() string   { return "permission/answer" }

func (o ReadJournal) Validate() error {
	if o.Before != 0 && o.After != (JournalCursor{}) {
		return invalidOperation("a page is either after or before a record")
	}
	return validLimit(o.Limit)
}
func (ListQueue) Validate() error { return nil }
func (o EditQueued) Validate() error {
	return firstError(validRevision(o.Revision), validRefs(o.Message), validText(o.Text))
}
func (o RemoveQueued) Validate() error {
	return firstError(validRevision(o.Revision), validRefs(o.Message))
}
func (o SendQueuedNow) Validate() error {
	return firstError(validRevision(o.Revision), validRefs(o.Message))
}
func (o ContinueQueue) Validate() error {
	if len(o.Held) == 0 || len(o.Held) > MaxSessionPage {
		return invalidOperation("the held messages that were shown are missing")
	}
	return validRefs(o.Held...)
}
func (o MessageArrived) Validate() error { return validRefs(o.Message) }
func (o SendMessageAgain) Validate() error {
	if o.Message == o.NewID {
		return invalidOperation("a repeated message needs a new ID")
	}
	return validRefs(o.Message, o.NewID)
}
func (ReadFacts) Validate() error     { return nil }
func (o ChooseModel) Validate() error { return validRefs(o.Model) }
func (o ChooseLevel) Validate() error { return validRefs(o.Level) }
func (o ChooseMode) Validate() error  { return validRefs(o.Mode) }
func (o RunProviderCommand) Validate() error {
	if len(o.Arguments) > MaxSessionText || !utf8.ValidString(o.Arguments) {
		return invalidOperation("the arguments are too long or not text")
	}
	return validRefs(o.Command)
}
func (o StopTurn) Validate() error { return validRefs(o.Turn) }
func (o AddToTurn) Validate() error {
	return firstError(validRefs(o.Turn, o.Message), validText(o.Text))
}
func (o FindFiles) Validate() error {
	if len(o.Query) > 4096 || !utf8.ValidString(o.Query) {
		return invalidOperation("the file name is too long or not text")
	}
	return validLimit(o.Limit)
}
func (o PutAttachment) Validate() error {
	if len(o.Data) == 0 || len(o.Data) > MaxAttachmentBytes {
		return invalidOperation(fmt.Sprintf("an attachment has 1 byte to %d MiB", MaxAttachmentBytes>>20))
	}
	if o.FileName == "" || len(o.FileName) > 255 || strings.ContainsAny(o.FileName, `/\`) || strings.ContainsFunc(o.FileName, unicode.IsControl) || !utf8.ValidString(o.FileName) {
		return invalidOperation("an attachment needs a plain file name")
	}
	if len(o.MediaType) > 100 || !strings.Contains(o.MediaType, "/") {
		return invalidOperation("an attachment needs a media type")
	}
	return nil
}
func (o ListSessions) Validate() error { return validLimit(o.Limit) }
func (o NewSession) Validate() error {
	if o.Provider == "" && (o.From != "" || o.Worker != "" || len(o.Folders) > 0) {
		return invalidOperation("a conversation of the owner's own names its provider")
	}
	if o.Last && o.Provider != "" {
		return invalidOperation("only the Marshal's last conversation is continued without its ID")
	}
	if o.Worker != "" && o.From != "" || o.Anew && o.Worker == "" {
		return invalidOperation("a conversation goes on with one thing")
	}
	if len(o.Folders) > MaxSessionFolders {
		return invalidOperation("too many folders")
	}
	for _, f := range o.Folders {
		if !path.IsAbs(f) || len(f) > 4096 || !utf8.ValidString(f) || strings.ContainsFunc(f, unicode.IsControl) {
			return invalidOperation("a folder is named with its full path")
		}
	}
	return validOptionalRefs(o.Provider, o.From, o.Worker)
}
func (ResumeSession) Validate() error { return nil }
func (CopySession) Validate() error   { return nil }
func (EndSession) Validate() error    { return nil }
func (o RewindSession) Validate() error {
	return validRefs(o.Turn)
}
func (o ReadWorkerOutput) Validate() error {
	return firstError(validRefs(o.Worker, o.Attempt), validLimit(o.Limit))
}
func (o OwnerCommand) Validate() error {
	if o.Revision < 0 || len(o.Input) > MaxOwnerCommandInput || len(o.Input) != 0 && !json.Valid(o.Input) {
		return invalidOperation("the command is malformed")
	}
	return firstError(validRefs(o.Client, o.Command), validOptionalRefs(o.RunID, o.Attempt))
}
func (o AnswerCodexCard) Validate() error {
	if o.Choice != CodexCardSwitch && o.Choice != CodexCardWait {
		return invalidOperation("the answer is switch or wait")
	}
	return validRefs(o.Card, o.Candidate)
}
func (o BeginSignIn) Validate() error { return validRefs(o.Client, o.Provider) }
func (o EndSignIn) Validate() error   { return validRefs(o.Client, o.Handover) }
func (o ClientJoined) Validate() error {
	if o.Kind != ClientTerminal && o.Kind != ClientBrowser {
		return invalidOperation("a client is a terminal or a browser")
	}
	return validRefs(o.Client)
}
func (o ClientLeft) Validate() error    { return validRefs(o.Client) }
func (ListPermissions) Validate() error { return nil }
func (o AnswerPermission) Validate() error {
	if len(o.Reason) > 4096 || !utf8.ValidString(o.Reason) {
		return invalidOperation("the reason is too long or not text")
	}
	return validRefs(o.ID)
}

func invalidOperation(reason string) error { return fmt.Errorf("%w: %s", model.ErrInvalid, reason) }

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func validRefs(refs ...Ref) error {
	for _, r := range refs {
		if !r.Valid() {
			return invalidOperation("a name or ID is missing or malformed")
		}
	}
	return nil
}

func validOptionalRefs(refs ...Ref) error {
	for _, r := range refs {
		if r != "" && !r.Valid() {
			return invalidOperation("a name or ID is malformed")
		}
	}
	return nil
}

func validRevision(revision uint64) error {
	if revision == 0 {
		return invalidOperation("the revision that was shown is missing")
	}
	return nil
}

func validText(text string) error {
	if strings.TrimSpace(text) == "" || len(text) > MaxSessionText || !utf8.ValidString(text) {
		return invalidOperation("the message is empty, too long or not text")
	}
	return nil
}

func validLimit(limit int) error {
	if limit < 0 || limit > MaxSessionPage {
		return invalidOperation(fmt.Sprintf("a page has at most %d entries", MaxSessionPage))
	}
	return nil
}

// sessionOperationSpec is what the protocol fixes for each operation.
type sessionOperationSpec struct {
	payload reflect.Type
	// inSession operations need SessionCommand.Session.
	inSession bool
	// repeatable operations can run any number of times.
	repeatable bool
	// answered reports whether a reply has what the operation promises.
	answered func(SessionReply) bool
}

// ErrNoSessionOperations says that the process that holds the project carries
// out no session operations at all. Nothing was run.
var ErrNoSessionOperations = errors.New("no session operations")

var sessionOperations = func() map[string]sessionOperationSpec {
	const inSession, inProject, repeatable, once = true, false, true, false
	done := func(SessionReply) bool { return true }
	queue := func(r SessionReply) bool { return r.Queue != nil }
	message := func(r SessionReply) bool { return r.Message != nil }
	facts := func(r SessionReply) bool { return r.Facts != nil }
	session := func(r SessionReply) bool { return r.Session != nil }
	specs := map[string]sessionOperationSpec{}
	add := func(op SessionOperation, inSession, repeatable bool, answered func(SessionReply) bool) {
		if _, exists := specs[op.Name()]; exists {
			panic("session operation named twice: " + op.Name())
		}
		specs[op.Name()] = sessionOperationSpec{payload: reflect.TypeOf(op), inSession: inSession, repeatable: repeatable, answered: answered}
	}
	add(ReadJournal{}, inSession, repeatable, func(r SessionReply) bool { return r.Journal != nil })
	add(ListQueue{}, inSession, repeatable, queue)
	add(ReadOutput{}, inSession, repeatable, func(r SessionReply) bool { return r.Output != nil })
	add(MoveQueued{}, inSession, once, message)
	add(EditQueued{}, inSession, once, message)
	add(RemoveQueued{}, inSession, once, message)
	add(SendQueuedNow{}, inSession, once, message)
	add(ContinueQueue{}, inSession, once, queue)
	add(MessageArrived{}, inSession, once, message)
	add(SendMessageAgain{}, inSession, once, message)
	add(ReadFacts{}, inSession, repeatable, facts)
	add(ChooseModel{}, inSession, once, facts)
	add(ChooseLevel{}, inSession, once, facts)
	add(ChooseMode{}, inSession, once, facts)
	add(RunProviderCommand{}, inSession, once, message)
	add(StopTurn{}, inSession, once, done)
	add(AddToTurn{}, inSession, once, message)
	add(NoteOrder{}, inSession, once, done)
	add(FindFiles{}, inProject, repeatable, func(r SessionReply) bool { return r.Files != nil })
	add(PutAttachment{}, inSession, once, func(r SessionReply) bool { return r.Attachment != nil })
	add(LabelSession{}, inSession, once, done)
	add(ListSessions{}, inProject, repeatable, func(r SessionReply) bool { return r.Sessions != nil })
	add(NewSession{}, inProject, once, session)
	add(ResumeSession{}, inSession, once, session)
	add(CopySession{}, inSession, once, session)
	add(EndSession{}, inSession, once, done)
	add(RewindSession{}, inSession, once, session)
	add(ReadWorkerOutput{}, inProject, repeatable, func(r SessionReply) bool { return r.Worker != nil })
	add(OwnerCommand{}, inProject, once, func(r SessionReply) bool { return r.Command != nil })
	add(AnswerCodexCard{}, inProject, once, done)
	add(BeginSignIn{}, inProject, once, func(r SessionReply) bool { return r.SignIn != nil })
	add(EndSignIn{}, inProject, once, done)
	add(ClientJoined{}, inProject, repeatable, func(r SessionReply) bool { return r.Lease != nil })
	add(ClientLeft{}, inProject, once, done)
	add(ListPermissions{}, inProject, repeatable, func(r SessionReply) bool { return r.Permissions != nil })
	add(AnswerPermission{}, inProject, once, done)
	return specs
}()

// SessionOperationNames lists every operation of the protocol, sorted.
func SessionOperationNames() []string {
	names := make([]string, 0, len(sessionOperations))
	for name := range sessionOperations {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Repeatable reports whether the operation may run again for the same request:
// it only reads, or it renews what is already so.
func (c SessionCommand) Repeatable() bool {
	return c.Operation != nil && sessionOperations[c.Operation.Name()].repeatable
}

// Answered reports whether the reply has the result this operation promises.
func (c SessionCommand) Answered(reply SessionReply) bool {
	if c.Operation == nil {
		return false
	}
	spec, ok := sessionOperations[c.Operation.Name()]
	return ok && spec.answered(reply)
}

// Validate checks the form of the command, not whether it is allowed.
func (c SessionCommand) Validate() error {
	if c.Operation == nil {
		return invalidOperation("the operation is missing")
	}
	spec, ok := sessionOperations[c.Operation.Name()]
	if !ok || reflect.TypeOf(c.Operation) != spec.payload {
		return invalidOperation("unknown session operation")
	}
	if c.RequestID == "" && !spec.repeatable || c.RequestID != "" && !Ref(c.RequestID).Valid() {
		return invalidOperation("the request ID is missing or malformed")
	}
	if c.Session == "" && spec.inSession || c.Session != "" && !Ref(c.Session).Valid() {
		return invalidOperation("the conversation is missing or malformed")
	}
	return c.Operation.Validate()
}

// DecodeSessionOperation reads the payload of a named operation. Fields that
// this version does not know are refused, because leaving one out could change
// what the owner asked for.
func DecodeSessionOperation(name string, payload []byte) (SessionOperation, error) {
	spec, ok := sessionOperations[name]
	if !ok {
		return nil, invalidOperation("this version does not know the session operation")
	}
	value := reflect.New(spec.payload)
	if len(payload) != 0 {
		decoder := json.NewDecoder(bytes.NewReader(payload))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(value.Interface()); err != nil {
			return nil, invalidOperation("malformed session operation")
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return nil, invalidOperation("malformed session operation")
		}
	}
	return value.Elem().Interface().(SessionOperation), nil
}

// SessionReply answers one operation. Exactly the result that belongs to the
// operation is set. State Accepted means that the same request is still being
// carried out; ask again with the same RequestID.
type SessionReply struct {
	RequestID string `json:",omitempty"`
	State     ReceiptState

	Journal    *JournalPage        `json:",omitempty"` // session/journal
	Queue      *MessageQueue       `json:",omitempty"` // queue/list, queue/continue
	Message    *QueuedMessage      `json:",omitempty"` // queue and message changes, session/command, turn/add
	Facts      *SessionFacts       `json:",omitempty"` // session/facts, model, level, mode
	Files      *FileMatches        `json:",omitempty"` // files/find
	Attachment *Attachment         `json:",omitempty"` // attachment/put
	Sessions   *SessionList        `json:",omitempty"` // session/list
	Session    *SessionEntry       `json:",omitempty"` // session/new, resume, copy, rewind
	Worker     *WorkerOutput       `json:",omitempty"` // worker/output
	Output     *CallOutput         `json:",omitempty"` // session/output
	Command    *OwnerCommandResult `json:",omitempty"` // owner/command
	SignIn     *SignInHandover     `json:",omitempty"` // sign-in/begin
	Lease      *ClientLease        `json:",omitempty"` // client/joined

	Permissions *PermissionList `json:",omitempty"` // permission/list
}

// SessionOutcome is how a request ended, for a repeated request. The host keeps
// it in memory only, and it has no form outside its process.
type SessionOutcome struct {
	Reply SessionReply
	Err   error
}

// JournalPage is what a client needs to catch up. On a Reset it drops what it
// has first. It reads again from Next while Next.Seq is below Head.
type JournalPage struct {
	Reset JournalReset
	// CutThrough is the last record that was removed, 0 when all are there.
	CutThrough uint64
	// CutHere marks an earlier page that begins where the history was cut:
	// what came before it is not kept. It is a fact to show, not an error.
	CutHere bool `json:",omitempty"`
	Records []JournalRecord
	Head    uint64
	Next    JournalCursor
	// Generation is the newest provider process of the conversation. It can be
	// ahead of the records: a process that has just started has said nothing.
	Generation uint64 `json:",omitempty"`
	// Queue is the waiting messages at the same moment, nil when not known.
	Queue *MessageQueue
}

// JournalRecord is one displayed step of a conversation. Seq starts at 1 and
// has no holes. It has either a State, when the owner's turn changed, or a Kind.
type JournalRecord struct {
	Seq        uint64
	Generation uint64 // which provider process
	At         time.Time
	Turn       Ref    `json:",omitempty"`
	State      string `json:",omitempty"` // queued, running, refused, interrupted
	// CutBy is on an interrupted turn that a change of the work mode ended: the
	// new mode, "manual" or "auto". Nobody finishes that answer.
	CutBy string `json:",omitempty"`
	// Carried is on a record that is repeated from an earlier conversation. The
	// agent of this one knows nothing of it.
	Carried bool `json:",omitempty"`
	// Own is on every record of a turn that Marshal answered itself; see
	// NoteOrder. The agent of the conversation knows nothing of it.
	Own bool `json:",omitempty"`
	// FromMarshal is on the State records of a turn that a notice of Marshal
	// started. What the agent says in it is for the owner; the notice is not,
	// so Text is empty.
	FromMarshal bool `json:",omitempty"`

	Kind       string `json:",omitempty"` // text, text_delta (a part of a text), tool_use, tool_result, result, error, exit, session (nothing to show), thinking, plan
	Message    Ref    `json:",omitempty"`
	Call       Ref    `json:",omitempty"` // the tool call
	ParentCall Ref    `json:",omitempty"` // the tool call of the helper that made it
	Tool       string `json:",omitempty"`
	Text       Text   `json:",omitempty"`
	Plan       []PlanStep
	Failed     bool `json:",omitempty"`
	Shortened  bool `json:",omitempty"` // the end of the text was left out
	// OtherModel is on a session record: from here on another model answers than
	// before in the same process.
	OtherModel bool `json:",omitempty"`
	// Usage is on a result: what that turn took. Nil when it is not known.
	Usage *UsageReading `json:",omitempty"`
	JournalNote
}

// PlanStep is one step of the provider's plan or to-do list.
type PlanStep struct {
	Step  Text
	State string
}

// MessageQueue is the messages that wait, in order, and those whose fate the
// owner has to say.
type MessageQueue struct {
	Messages []QueuedMessage
	// Limit is set while the messages wait for the provider's limit.
	Limit *QueueLimit `json:",omitempty"`
}

// QueueLimit is a limit that the provider has reached. What waits goes out once
// after Until. Without Until the reset is not known, and it waits for the owner.
// SendQueuedNow tries at once in both cases.
type QueueLimit struct {
	Until *time.Time `json:",omitempty"`
}

// QueuedMessage is a message on its way.
type QueuedMessage struct {
	ID       Ref
	Revision uint64
	// State is intent, sending, acknowledged, completed, uncertain, refused,
	// withdrawn, interrupted, arrived or resent.
	State string
	Held  bool
	// FromMarshal marks a notice that the owner did not write.
	FromMarshal bool
	Turn        Ref `json:",omitempty"` // the running turn it was added to
	Repeats     Ref `json:",omitempty"`
	RepeatedBy  Ref `json:",omitempty"`
	Text        Text
	// Masked means that Text is not what the message says word for word. Such a
	// message is not edited over the wire, because the mask would be saved.
	Masked bool `json:",omitempty"`
}

// SessionFacts is what is known about one conversation.
type SessionFacts struct {
	// Generation is the provider process that the facts are from.
	Generation uint64

	Provider   Ref
	CLIVersion string
	// Connection is how Marshal talks to the provider in this conversation:
	// "ACP 2.17.0" over the provider's ACP adapter, "direct" over Marshal's own
	// connection. It is empty where there is no choice between the two.
	Connection string `json:",omitempty"`
	Account    string // masked
	Plan       string
	SignedIn   *bool

	Title          Text
	ConversationID Ref // the provider's own ID
	Todo           []PlanStep

	Commands []ProviderCommand
	Model    Choices
	Level    Choices // for the current model
	Mode     Choices
	// KeptMode is a mode the owner chose that is in force since the start of the
	// process, although this connection does not have it among its modes.
	KeptMode Ref `json:",omitempty"`
	// RunsModel and RunsLevel are what every surface names as the model and the
	// level of the conversation: what the provider last said, the model by its
	// full name, and until it has said it, what the conversation was started
	// with. Empty is unknown.
	RunsModel Ref `json:",omitempty"`
	RunsLevel Ref `json:",omitempty"`

	Context *ContextReading
	Usage   *UsageReading
	Can     Abilities

	Helpers     []SessionHelper
	ToolServers []ToolServer
	Turn        *TurnFacts
	Signals     HostSignals
}

// ProviderCommand is a command of the provider, without the slash.
type ProviderCommand struct {
	Name        Ref
	Description Text
	Kind        ProviderCommandKind
}

// ProviderCommandKind tells a command from a skill.
type ProviderCommandKind string

const (
	ProviderCommandBuiltIn ProviderCommandKind = "command"
	ProviderCommandSkill   ProviderCommandKind = "skill"
)

// ChosenBy says whose choice a value is.
type ChosenBy string

const (
	ChosenByOwner   ChosenBy = "owner"
	ChosenByDefault ChosenBy = "default"
)

// Choices is a setting of the conversation and what it can be.
type Choices struct {
	Current  Ref
	ChosenBy ChosenBy
	Options  []Choice
}

// Choice is one option.
type Choice struct {
	ID      Ref
	Name    string
	Meaning Text
	// Forbidden is why Marshal's rules do not allow it here, empty when they do.
	Forbidden string
}

// ContextReading is how full the provider's memory of the conversation is.
type ContextReading struct {
	Used, Size *int64
	At         time.Time
}

// UsageReading is what the last answer took.
type UsageReading struct {
	OutputTokens *int64
	// InputTokens is what was sent and read anew: neither read from the
	// provider's cache nor written to it, which the next two are.
	InputTokens, CacheReadTokens, CacheWriteTokens *int64 `json:",omitempty"`

	ModelTime *time.Duration
	At        time.Time
}

// Abilities is what the provider offers in this conversation.
type Abilities struct {
	Steer, Stop, Permission, Question, Resume, Copy, Compact, Pictures, EmbeddedFiles *bool
}

// SessionHelper is a sub-agent or background job of the provider. It is not a
// Marshal worker.
type SessionHelper struct {
	Name  Text
	State string
	Call  Ref
	// Kind is agent or background (a command that runs on), empty when the
	// provider does not tell them apart.
	Kind string `json:",omitempty"`
}

// ToolServer is a tool server of the provider.
type ToolServer struct {
	Name      Text
	Connected *bool
}

// TurnFacts is the newest turn.
type TurnFacts struct {
	ID                      Ref
	State                   string
	StartedAt, FirstWordsAt *time.Time
}

// HostSignals is what the host wants the owner to see.
type HostSignals struct {
	Warnings []HostWarning
	// ReadsLimits says whether Marshal may read the provider's limits.
	ReadsLimits *bool
	// OutsideEdits names settings files that were changed outside Marshal.
	OutsideEdits []string
	CodexCard    *CodexCard
}

// HostWarning is one warning about the computer.
type HostWarning struct {
	Rule       Ref
	Reason     Text
	Reading    string
	Suggestion Text
}

// CodexCard asks what to do about a used-up Codex account.
type CodexCard struct {
	ID                 Ref
	Account, Candidate CodexCardAccount
	Model              string
	ResetsAt, OpenedAt time.Time
}

// CodexCardAccount is one account of the card, by its masked label.
type CodexCardAccount struct {
	Label Ref
	Plan  string
	Left  *int // percent
}

// FileMatches is the answer to FindFiles.
type FileMatches struct {
	Files []ProjectPath
	More  bool // there are more matches
}

// Attachment is a kept file, named by its ID in the message.
type Attachment struct {
	ID        Ref
	FileName  Text
	MediaType string
	Size      int64
}

// SessionList is the answer to ListSessions.
type SessionList struct {
	Sessions []SessionEntry
	More     bool
	// Notes say what is not in the list and why, one short line each.
	Notes []Text `json:",omitempty"`
}

// SessionEntry is one conversation of the project.
type SessionEntry struct {
	Pinned    bool `json:",omitempty"`
	OwnName   Text `json:",omitempty"`
	Session   Ref
	Provider  Ref
	Title     Text
	UpdatedAt time.Time
	// Open means that the conversation runs now.
	Open *bool
	// Own marks a conversation that the owner opened beside the Marshal's.
	Own bool `json:",omitempty"`
	// Copy and Rewind say whether this conversation offers them.
	Copy, Rewind *bool
	Recovery     SessionRecovery
}

// SessionRecovery says why a conversation did not go on by itself. State is
// empty when nothing is wrong. "lost": the host died and nobody continued it
// yet. "cut-off": the host died while the provider started. "refused": the
// provider did not continue it. "unreadable": what the dead host left could not
// be settled.
type SessionRecovery struct {
	State  string
	Reason Text
}

// WorkerOutput is a part of a worker's output.
type WorkerOutput struct {
	Lines []Text
	// Skipped is how many lines before Lines are not kept.
	Skipped  uint64
	Next     uint64
	Ended    bool
	ExitCode *int
}

// OwnerCommandResult is what the Board shows after a command.
type OwnerCommandResult struct {
	Status string
	Text   Text
}

// SignInHandover is the program for the owner's terminal. Program and Arguments
// are run as they are, without a shell.
type SignInHandover struct {
	ID        Ref
	Program   Ref
	Arguments []Ref
}

// PermissionList is the permission requests that wait for the owner.
type PermissionList struct{ Requests []PermissionRequest }

// PermissionRequest is one tool call that an agent may not make without the
// owner. Its technical details are never sent.
type PermissionRequest struct {
	ID Ref
	// Session is the hosted conversation that asks, empty for a request that
	// the Board holds.
	Session  Ref `json:",omitempty"`
	Provider Ref `json:",omitempty"`
	Tool     string
	Summary  Text
	Run      Ref `json:",omitempty"`
	// NeedsAnswers marks a request that asks the owner something. It can be
	// refused here, but only answers sent to its conversation allow it.
	NeedsAnswers bool                 `json:",omitempty"`
	Questions    []PermissionQuestion `json:",omitempty"`
}

// PermissionQuestion is one question of such a request.
type PermissionQuestion struct {
	ID       Ref
	Header   Text
	Text     Text
	Options  []PermissionOption
	Multiple bool
	FreeText bool
	Secret   bool // the answer must not be shown
}

// PermissionOption is one possible answer.
type PermissionOption struct{ Label, Description Text }

// ClientLease says when the client must announce itself again, and how many other
// terminals are open.
type ClientLease struct {
	RenewBefore time.Time
	Others      int `json:",omitempty"`
}

// SessionClaim marks the request ID of a session operation as used. It keeps a
// digest, so no message or picture stays in memory for it.
type SessionClaim struct{ Operation, Digest string }

func (SessionClaim) operation()     {}
func (c SessionClaim) Name() string { return c.Operation }
