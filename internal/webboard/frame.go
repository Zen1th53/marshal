// Package webboard serves the Board v2 view model to a local browser: a
// loopback-only page that shows what the terminal Board shows and, behind
// the same private link, lets the owner press the buttons of the card on
// screen (act.go).
//
// The wire form is its own set of structs, not vm.Board with JSON tags, so
// a field added to the view model reaches the browser only when it is
// mapped here on purpose (TestFrameMapsEveryField pins the list). Links that
// carry a private token (Decision.Link) and the collectors' internal ids
// (Refs, Ref) are never sent.
package webboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/setup"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/plan"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/usage"
)

// Version is the frame format version, the "v" field of every frame.
const Version = 1

// Frame is one Board frame as the browser reads it. Times are RFC 3339 with
// their zone ("" when unknown), durations whole seconds (0 when unknown).
type Frame struct {
	Console           *Console                        `json:"console,omitempty"`
	SettingsActions   *SettingsState                  `json:"settingsActions,omitempty"`
	MarshalModelRule  *settingscatalog.ModelInputRule `json:"marshalModelRule,omitempty"`
	ManualMergeAction string                          `json:"manualMergeAction,omitempty"`
	// Review is the architecture review the Architecture section embeds:
	// its key and read-only flag, never its address. Absent when none is live.
	Review       *ReviewInfo            `json:"review,omitempty"`
	Architecture *vm.ArchitectureStatus `json:"architecture,omitempty"`

	CommandWaits           []string `json:"commandWaits,omitempty"`
	CommandFailure         string   `json:"commandFailure,omitempty"`
	CommandFailureSequence uint64   `json:"commandFailureSequence,omitempty"`
	// ProjectNotice is a sentence about the project that the owner has not
	// seen on a page yet, such as the move out of Auto. The page confirms it
	// with ackProjectNotice, and it is not sent again.
	ProjectNotice *Notice  `json:"projectNotice,omitempty"`
	CurrentRunID  string   `json:"currentRunId,omitempty"`
	LastRun       bool     `json:"lastRun"`
	V             int      `json:"v"`
	Screen        string   `json:"screen"`
	Now           string   `json:"now"`
	Top           TopBar   `json:"top"`
	NowLine       NowLine  `json:"nowLine"`
	Marshal       Marshal  `json:"marshal"`
	Plan          Plan     `json:"plan"`
	Lanes         Lanes    `json:"lanes"`
	Tasks         []Task   `json:"tasks"`
	Workers       []Worker `json:"workers"`
	// Waiting is why the run does not move, null while it moves; Approvals
	// is every approval awaiting an answer or just expired. Both added in
	// version 1 without a version change.
	Waiting   *Waiting   `json:"waiting"`
	Approvals []Approval `json:"approvals"`

	Settings settingscatalog.Snapshot `json:"settings"`
	FirstUse *FirstUse                `json:"firstUse,omitempty"`
	// Limits is every provider's limit rows and dispatch state; added in
	// version 1 without a version change (a reader that ignores it is
	// unaffected).
	Limits   []ProviderLimits `json:"limits"`
	Inbox    Inbox            `json:"inbox"`
	Activity []Event          `json:"activity"`
	Steps    Steps            `json:"steps"`
	Requests []Request        `json:"requests"`
	Chat     Chat             `json:"chat"`
	Ready    Readiness        `json:"ready"`
	Decision *Decision        `json:"decision"`
	Paused   *Paused          `json:"paused"`
	Keys     []Key            `json:"keys"`
	System   System           `json:"system"`
	// MarshalSays is the Marshal's last chat turn to the owner, scrubbed
	// and capped (marshalSays).
	MarshalSays MarshalSays `json:"marshalSays"`
	// Thread is optional in v1. Neither Chat nor MarshalSays proves a replay.
	Thread *Thread `json:"thread,omitempty"`
	// Conversation is what the host knows about the conversation of Thread.
	// Absent for a chat that the host does not keep.
	Conversation *Conversation `json:"conversation,omitempty"`
	// Act is the owner actions the page may send now (phase 2); nil on a
	// read-only server. It is minted by the server, not read from vm.
	Act *Act `json:"act,omitempty"`
}

// Conversation is a conversation that the host keeps. Everywhere in it null and
// "" mean "not known", never zero or none; a known empty list is [].
type Conversation struct {
	ID string `json:"id"`
	// Oldest is the number of the oldest record behind Thread. When it is above
	// 1, session/journal has the records before it.
	Oldest uint64             `json:"oldest"`
	Queue  []QueuedMessage    `json:"queue"`
	Limit  *QueueLimit        `json:"limit,omitempty"` // what waits, waits for this
	Facts  *ConversationFacts `json:"facts"`
}

// QueuedMessage is a message that waits or whose fate is not settled, in order.
type QueuedMessage struct {
	ID       string `json:"id"`
	Revision uint64 `json:"revision"` // what an answer about it must name
	// State is intent (waits), sending, acknowledged, uncertain, refused and the
	// other words of control.QueuedMessage.
	State       string `json:"state"`
	Held        bool   `json:"held"`
	FromMarshal bool   `json:"fromMarshal"`
	Turn        string `json:"turn,omitempty"`
	Repeats     string `json:"repeats,omitempty"`
	RepeatedBy  string `json:"repeatedBy,omitempty"`
	Text        string `json:"text"`
	Shortened   bool   `json:"shortened,omitempty"` // queue/list has the whole text
}

// QueueLimit is control.QueueLimit for the browser.
type QueueLimit struct {
	Until string `json:"until,omitempty"` // not known without it
}

// ConversationFacts is control.SessionFacts for the browser.
type ConversationFacts struct {
	Generation     uint64                 `json:"generation"`
	Provider       string                 `json:"provider"`
	CLIVersion     string                 `json:"cliVersion"`
	Connection     string                 `json:"connection,omitempty"` // "ACP 2.17.0" or "direct"
	Account        string                 `json:"account"`
	Plan           string                 `json:"plan"`
	SignedIn       *bool                  `json:"signedIn"`
	Title          string                 `json:"title"`
	ConversationID string                 `json:"conversationId"`
	Todo           []ConversationStep     `json:"todo"`
	Commands       []ConversationCommand  `json:"commands"`
	Model          ConversationChoices    `json:"model"`
	Level          ConversationChoices    `json:"level"`
	Mode           ConversationChoices    `json:"mode"`
	KeptMode       string                 `json:"keptMode,omitempty"` // the owner's choice, in force since the start and not among Mode
	Context        *ConversationContext   `json:"context"`
	Usage          *ConversationUsage     `json:"usage"`
	Can            ConversationAbilities  `json:"can"`
	Helpers        []ConversationHelper   `json:"helpers"`
	ToolServers    []ConversationToolHost `json:"toolServers"`
	Turn           *ConversationTurn      `json:"turn"`
	Signals        ConversationSignals    `json:"signals"`
}

type ConversationStep struct {
	Step  string `json:"step"`
	State string `json:"state"`
}

type ConversationCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Kind        string `json:"kind"` // command or skill
}

type ConversationChoices struct {
	Current  string               `json:"current"`
	ChosenBy string               `json:"chosenBy"` // owner or default
	Options  []ConversationChoice `json:"options"`
}

type ConversationChoice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Meaning   string `json:"meaning"`
	Forbidden string `json:"forbidden,omitempty"` // why Marshal does not allow it
}

type ConversationContext struct {
	Used *int64 `json:"used"`
	Size *int64 `json:"size"`
	At   string `json:"at"`
}

type ConversationUsage struct {
	OutputTokens     *int64 `json:"outputTokens"`
	InputTokens      *int64 `json:"inputTokens"` // without what the next two count
	CacheReadTokens  *int64 `json:"cacheReadTokens"`
	CacheWriteTokens *int64 `json:"cacheWriteTokens"`
	ModelTime        *int64 `json:"modelTime"` // milliseconds
	At               string `json:"at"`
}

type ConversationAbilities struct {
	Steer         *bool `json:"steer"`
	Stop          *bool `json:"stop"`
	Permission    *bool `json:"permission"`
	Question      *bool `json:"question"`
	Resume        *bool `json:"resume"`
	Copy          *bool `json:"copy"`
	Compact       *bool `json:"compact"`
	Pictures      *bool `json:"pictures"`
	EmbeddedFiles *bool `json:"embeddedFiles"`
}

type ConversationHelper struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Call  string `json:"call"`
	Kind  string `json:"kind"` // agent or background, empty when not known
}

type ConversationToolHost struct {
	Name      string `json:"name"`
	Connected *bool  `json:"connected"`
}

type ConversationTurn struct {
	ID           string `json:"id"`
	State        string `json:"state"`
	StartedAt    string `json:"startedAt"`
	FirstWordsAt string `json:"firstWordsAt"`
}

type ConversationSignals struct {
	Warnings     []ConversationWarning  `json:"warnings"`
	ReadsLimits  *bool                  `json:"readsLimits"`
	OutsideEdits []string               `json:"outsideEdits"`
	CodexCard    *ConversationCodexCard `json:"codexCard"`
}

type ConversationWarning struct {
	Rule       string `json:"rule"`
	Reason     string `json:"reason"`
	Reading    string `json:"reading"`
	Suggestion string `json:"suggestion"`
}

type ConversationCodexCard struct {
	ID        string                   `json:"id"`
	Account   ConversationCodexAccount `json:"account"`
	Candidate ConversationCodexAccount `json:"candidate"`
	Model     string                   `json:"model"`
	ResetsAt  string                   `json:"resetsAt"`
	OpenedAt  string                   `json:"openedAt"`
}

type ConversationCodexAccount struct {
	Label string `json:"label"`
	Plan  string `json:"plan"`
	Left  *int   `json:"left"` // percent
}

// conversationText bounds one waiting message in a frame.
const conversationText = 32 << 10

// eachWire maps a list and keeps "not known" apart from "none".
func eachWire[A, B any](in []A, do func(A) B) []B {
	if in == nil {
		return nil
	}
	out := make([]B, 0, len(in))
	for _, v := range in {
		out = append(out, do(v))
	}
	return out
}

// conversationForFrame masks once more what the host already masked, now with
// the workspace's known secrets. IDs go out as they are: the page gives them
// back.
func conversationForFrame(src ThreadSource) *Conversation {
	if src.Conversation == "" {
		return nil
	}
	mask := func(text string) string {
		return redaction.Private(redaction.RedactContent(redaction.StripDiagnosticControls(text), src.Secrets))
	}
	at := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.Format(time.RFC3339Nano)
	}
	when := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return at(*t)
	}
	out := &Conversation{ID: src.Conversation, Oldest: 1}
	if src.Truncated {
		out.Oldest = src.First + 1
	}
	if src.Queue != nil {
		out.Queue = eachWire(append([]control.QueuedMessage{}, src.Queue.Messages...), func(m control.QueuedMessage) QueuedMessage {
			q := QueuedMessage{ID: string(m.ID), Revision: m.Revision, State: m.State, Held: m.Held, FromMarshal: m.FromMarshal,
				Turn: string(m.Turn), Repeats: string(m.Repeats), RepeatedBy: string(m.RepeatedBy), Text: mask(string(m.Text))}
			if len(q.Text) > conversationText {
				q.Text, q.Shortened = strings.ToValidUTF8(q.Text[:conversationText], ""), true
			}
			return q
		})
		if limit := src.Queue.Limit; limit != nil {
			out.Limit = &QueueLimit{Until: when(limit.Until)}
		}
	}
	f := src.Facts
	if f == nil {
		return out
	}
	choices := func(c control.Choices) ConversationChoices {
		return ConversationChoices{Current: string(c.Current), ChosenBy: string(c.ChosenBy), Options: eachWire(c.Options, func(o control.Choice) ConversationChoice {
			return ConversationChoice{ID: string(o.ID), Name: mask(o.Name), Meaning: mask(string(o.Meaning)), Forbidden: mask(o.Forbidden)}
		})}
	}
	out.Facts = &ConversationFacts{
		Generation: f.Generation, Provider: string(f.Provider), CLIVersion: mask(f.CLIVersion), Connection: mask(f.Connection), Account: mask(f.Account), Plan: mask(f.Plan), SignedIn: f.SignedIn,
		Title: mask(string(f.Title)), ConversationID: string(f.ConversationID),
		Todo: eachWire(f.Todo, func(s control.PlanStep) ConversationStep {
			return ConversationStep{Step: mask(string(s.Step)), State: s.State}
		}),
		Commands: eachWire(f.Commands, func(c control.ProviderCommand) ConversationCommand {
			return ConversationCommand{Name: string(c.Name), Description: mask(string(c.Description)), Kind: string(c.Kind)}
		}),
		Model: choices(f.Model), Level: choices(f.Level), Mode: choices(f.Mode), KeptMode: mask(string(f.KeptMode)),
		Can: ConversationAbilities(f.Can),
		Helpers: eachWire(f.Helpers, func(h control.SessionHelper) ConversationHelper {
			return ConversationHelper{Name: mask(string(h.Name)), State: h.State, Call: string(h.Call), Kind: h.Kind}
		}),
		ToolServers: eachWire(f.ToolServers, func(t control.ToolServer) ConversationToolHost {
			return ConversationToolHost{Name: mask(string(t.Name)), Connected: t.Connected}
		}),
		Signals: ConversationSignals{ReadsLimits: f.Signals.ReadsLimits, OutsideEdits: eachWire(f.Signals.OutsideEdits, mask),
			Warnings: eachWire(f.Signals.Warnings, func(w control.HostWarning) ConversationWarning {
				return ConversationWarning{Rule: string(w.Rule), Reason: mask(string(w.Reason)), Reading: mask(w.Reading), Suggestion: mask(string(w.Suggestion))}
			})},
	}
	if c := f.Context; c != nil {
		out.Facts.Context = &ConversationContext{Used: c.Used, Size: c.Size, At: at(c.At)}
	}
	if u := f.Usage; u != nil {
		out.Facts.Usage = &ConversationUsage{OutputTokens: u.OutputTokens, InputTokens: u.InputTokens, CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens, At: at(u.At)}
		if u.ModelTime != nil {
			ms := u.ModelTime.Milliseconds()
			out.Facts.Usage.ModelTime = &ms
		}
	}
	if t := f.Turn; t != nil {
		out.Facts.Turn = &ConversationTurn{ID: string(t.ID), State: t.State, StartedAt: when(t.StartedAt), FirstWordsAt: when(t.FirstWordsAt)}
	}
	if c := f.Signals.CodexCard; c != nil {
		account := func(a control.CodexCardAccount) ConversationCodexAccount {
			return ConversationCodexAccount{Label: string(a.Label), Plan: a.Plan, Left: a.Left}
		}
		out.Facts.Signals.CodexCard = &ConversationCodexCard{ID: string(c.ID), Account: account(c.Account), Candidate: account(c.Candidate),
			Model: c.Model, ResetsAt: at(c.ResetsAt), OpenedAt: at(c.OpenedAt)}
	}
	return out
}

// Console adds classifications, measurements and fixed status notices.
// Bound actions remain on the original frame.
type Console struct {
	Mode      string        `json:"mode,omitempty"`
	Run       string        `json:"run,omitempty"`
	Attention *Attention    `json:"attention,omitempty"`
	Status    ConsoleStatus `json:"status"`
}

type Attention struct {
	RunID     string `json:"runId,omitempty"`
	TaskID    string `json:"taskId,omitempty"`
	AttemptID string `json:"attemptId,omitempty"`
	ResultID  string `json:"resultId,omitempty"`
	Kind      string `json:"kind"`
	Remaining *int   `json:"remaining,omitempty"`
}

// Only the primary item can name evidence. Inspection can replace a
// decision while leaving the original Home facts in the same frame.
func bindAttention(c *Console, b vm.Board) {
	if c == nil || c.Attention == nil {
		return
	}
	a := c.Attention
	var id *vm.DecisionIdentity
	switch vm.AttentionKind(a.Kind) {
	case vm.AttentionDecision:
		d := b.Decision
		if d == nil || d.AnswerPending || d.Identity == nil || d.Revision == "" || d.Revision != d.Identity.Revision {
			return
		}
		id = d.Identity
	case vm.AttentionOwner, vm.AttentionInbox:
		if b.OwnerTurn == nil || b.OwnerTurn.Revision != "" || string(b.Home.Source) != a.Kind || b.Inbox.Inspecting {
			return
		}
		id = b.OwnerTurn
	default:
		return
	}
	// Reject malformed identifiers instead of rewriting them to a different
	// evidence target. A result, when known, is a full Git object ID.
	for _, value := range []string{id.RunID, id.TaskID, id.AttemptID} {
		if !plan.SafeTaskID(value) || redaction.RedactAll(value) != value {
			return
		}
	}
	if id.ResultID != "" {
		if len(id.ResultID) != 40 && len(id.ResultID) != 64 {
			return
		}
		if _, err := hex.DecodeString(id.ResultID); err != nil {
			return
		}
	}
	if id.Revision == "" && id.ResultID == "" {
		return
	}
	a.RunID, a.TaskID, a.AttemptID, a.ResultID = id.RunID, id.TaskID, id.AttemptID, id.ResultID
}

type TaskProgress struct {
	Built  int `json:"built,omitempty"`
	Failed int `json:"failed,omitempty"`
	Done   int `json:"done"`
	Total  int `json:"total"`
}

// ConsoleStatus is what the status line shows. An absent field is not
// known or has nothing to show, which is not zero.
type ConsoleStatus struct {
	Tasks      *TaskProgress `json:"tasks,omitempty"`
	ContextPct *int          `json:"contextPct,omitempty"`
	// Tokens is the context size of the Marshal chat's last turn. The run's
	// own total is plan.tokens.
	Tokens *int64 `json:"tokens,omitempty"`
	// Answer is ready text: what the last answer took, "in 40k · cache 32k · out 6k".
	Answer     string        `json:"answer,omitempty"`
	Repository *StatusBranch `json:"repository,omitempty"`
	// Rate is the Marshal chat's output tokens per second of model time;
	// 0 is a measured speed below one ("<1 t/s").
	Rate *int `json:"rate,omitempty"`
	// Turn is the Marshal chat's newest turn.
	Turn           *TurnStatus   `json:"turn,omitempty"`
	Limits         *LimitsStatus `json:"limits,omitempty"`
	Resets         *ResetsStatus `json:"resets,omitempty"`
	LimitsStale    bool          `json:"limitsStale,omitempty"`
	ThermalGuard   bool          `json:"thermalGuard,omitempty"`
	CoreCopyNotice string        `json:"coreCopyNotice,omitempty"`
}

// TurnStatus is the turn element. While endedAt is absent the turn runs, and
// the page counts from startedAt. firstWords is ready text, absent while there
// are none or when their time is not known.
type TurnStatus struct {
	StartedAt  string `json:"startedAt"`
	EndedAt    string `json:"endedAt,omitempty"`
	FirstWords string `json:"firstWords,omitempty"`
}

// LimitsStatus is the limits element at three widths. timed is whether full
// has a reset time in it; medium and short never do. reset5h and resetWk are
// the times full counts down to, the 5-hour one first. A countdown moving on
// is no change of the frame (changeKey): the page moves it from these times.
type LimitsStatus struct {
	Full    string `json:"full"`
	Medium  string `json:"medium"`
	Short   string `json:"short"`
	Stale   bool   `json:"stale,omitempty"`
	Timed   bool   `json:"timed,omitempty"`
	Reset5h string `json:"reset5h,omitempty"`
	ResetWk string `json:"resetWk,omitempty"`
}

// ResetsStatus is the resets element at three widths. While the limits
// element is drawn at full width and is timed, besideLimits replaces these
// texts and tone, and its absence hides the element. at is the one time the
// texts count down to.
type ResetsStatus struct {
	Full         string        `json:"full"`
	Medium       string        `json:"medium"`
	Short        string        `json:"short"`
	Tone         string        `json:"tone,omitempty"`
	BesideLimits *ResetsBeside `json:"besideLimits,omitempty"`
	At           string        `json:"at,omitempty"`
}

type ResetsBeside struct {
	Full   string `json:"full"`
	Medium string `json:"medium"`
	Short  string `json:"short"`
	Tone   string `json:"tone,omitempty"`
}

func consoleFrame(c vm.Console) *Console {
	if c == (vm.Console{}) {
		return nil
	}
	s := c.Status
	out := &Console{
		Mode: string(c.Mode), Run: string(c.Run),
		Status: ConsoleStatus{
			ContextPct: s.ContextPct, Tokens: s.Tokens, Answer: s.Answer, Repository: statusBranch(s.Repo), Rate: s.Rate,
			LimitsStale: s.LimitsStale, ThermalGuard: s.ThermalGuard,
			CoreCopyNotice: s.CoreCopyNotice,
		},
	}
	if t := s.Tasks; t != nil {
		out.Status.Tasks = &TaskProgress{Done: t.Done, Total: t.Total, Built: t.Built, Failed: t.Failed}
	}
	if t := s.Turn; t != nil {
		out.Status.Turn = &TurnStatus{StartedAt: stamp(t.StartedAt), EndedAt: stamp(t.EndedAt), FirstWords: vm.FirstWordsText(t.FirstWords)}
	}
	if l := s.Limits; l != nil {
		out.Status.Limits = &LimitsStatus{Full: l.Full, Medium: l.Medium, Short: l.Short, Stale: l.Stale, Timed: l.Timed,
			Reset5h: stamp(l.Reset5h), ResetWk: stamp(l.ResetWk)}
	}
	if r := s.Resets; r != nil {
		out.Status.Resets = &ResetsStatus{Full: plain(r.Full, DetailChars), Medium: plain(r.Medium, DetailChars), Short: plain(r.Short, DetailChars),
			Tone: string(r.Tone), At: stamp(r.At)}
		if b := r.BesideLimits; b != nil {
			out.Status.Resets.BesideLimits = &ResetsBeside{Full: plain(b.Full, DetailChars), Medium: plain(b.Medium, DetailChars),
				Short: plain(b.Short, DetailChars), Tone: string(b.Tone)}
		}
	}
	if a := c.Attention; a != nil {
		out.Attention = &Attention{Kind: string(a.Kind), Remaining: a.Remaining}
	}
	return out
}

// MarshalSays is the Marshal's last chat turn to the owner: Text is at most
// SaysMax characters (Truncated when cut), Answered once someone wrote in
// the chat after it. Whether it asks the owner something is
// NowLine.ChatAsked, not read from this text.
type MarshalSays struct {
	Text      string `json:"text"`
	At        string `json:"at"`
	Answered  bool   `json:"answered"`
	Truncated bool   `json:"truncated"`
}

// SaysMax is the most of the Marshal's message a frame carries, in
// characters; the rest is read in the terminal chat.
const SaysMax = 1200

// marshalSays is m in its wire form: every secret the detectors know
// redacted (again: the collector did it once), then capped.
func marshalSays(m vm.MarshalSays) MarshalSays {
	text := strings.TrimSpace(redaction.RedactAll(m.Text))
	out := MarshalSays{At: stamp(m.At), Answered: m.Answered}
	if r := []rune(text); len(r) > SaysMax {
		text, out.Truncated = strings.TrimSpace(string(r[:SaysMax]))+"…", true
	}
	out.Text = text
	return out
}

// Space is the bytes in use of the whole memory or disk.
type Space struct {
	Used  uint64 `json:"used"`
	Total uint64 `json:"total"`
}

// spaceOf is nil for a size that is not known, or that a browser cannot hold.
func spaceOf(s vm.Space) *Space {
	if s.Total == 0 || s.Used > s.Total || s.Total > 1<<53-1 {
		return nil
	}
	return &Space{Used: s.Used, Total: s.Total}
}

// System is the computer and the install; figures are -1 when unknown.
type System struct {
	CPUPct          int    `json:"cpuPct"`
	MemPct          int    `json:"memPct"`
	DiskPct         int    `json:"diskPct"`
	TempC           int    `json:"tempC"`
	Memory          *Space `json:"memory,omitempty"`
	Disk            *Space `json:"disk,omitempty"`
	LowDisk         bool   `json:"lowDisk"`
	ThermalGuard    bool   `json:"thermalGuard"`
	ThermalCap      int    `json:"thermalCap"`
	Notice          string `json:"notice"`
	UpdateAvailable string `json:"updateAvailable"`
	MCPFailed       bool   `json:"mcpFailed"`
	MCPFailure      string `json:"mcpFailure,omitempty"`
	// History is the gauges of the last two minutes, the oldest first, so
	// that a page has a line as soon as it opens. The page goes on from it
	// with the vitals events.
	History []Gauge `json:"history,omitempty"`
}

// Gauge is one earlier reading of the host gauges; -1 is unknown.
type Gauge struct {
	At     time.Time `json:"at"`
	CPUPct int       `json:"cpuPct"`
	MemPct int       `json:"memPct"`
	TempC  int       `json:"tempC"`
}

func gauges(in []vm.Gauge) []Gauge {
	out := make([]Gauge, 0, len(in))
	for _, g := range in {
		out = append(out, Gauge{At: g.At, CPUPct: g.CPUPct, MemPct: g.MemPct, TempC: g.TempC})
	}
	return out
}

// Notice is a sentence that the owner is told once.
type Notice struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type TopBar struct {
	WorkMode       string `json:"workMode,omitempty"`
	ChooseWorkMode bool   `json:"chooseWorkMode,omitempty"`
	// AutoLocked is what the page answers when Auto is chosen while it is
	// locked; empty means that Auto can be chosen.
	AutoLocked         string `json:"autoLocked,omitempty"`
	Version            string `json:"version"`
	Project            string `json:"project"`
	Run                string `json:"run"`
	State              string `json:"state"`
	StateTone          string `json:"stateTone"`
	Finalization       string `json:"finalization,omitempty"`
	Workers            int    `json:"workers"`
	Reviewing          int    `json:"reviewing"`
	Built              int    `json:"built,omitempty"`
	Failed             int    `json:"failed,omitempty"`
	Inbox              int    `json:"inbox"`
	Clock              string `json:"clock"`
	ProviderHomeNotice string `json:"providerHomeNotice,omitempty"`
}

type NowLine struct {
	ManualDelivered     bool   `json:"manualDelivered,omitempty"`
	VerificationNext    string `json:"verificationNext,omitempty"`
	DeliveryBranch      string `json:"deliveryBranch,omitempty"`
	Marshal             string `json:"marshal"`
	Work                string `json:"work"`
	StallWaiting        string `json:"stallWaiting,omitempty"`
	EarlierRuns         string `json:"earlierRuns,omitempty"`
	FromYou             string `json:"fromYou"`
	FromYouArchitecture bool   `json:"fromYouArchitecture,omitempty"`
	FromYouOK           bool   `json:"fromYouOK"`
	// ChatAsked: FromYou is the Marshal's question in its chat (the one
	// source of "the Marshal asked you something", vm.NowLine.ChatAsked).
	ChatAsked           bool   `json:"chatAsked"`
	ChatPrompt          string `json:"chatPrompt,omitempty"`
	ChatStartup         string `json:"chatStartup,omitempty"`
	ChatQueued          bool   `json:"chatQueued"`
	ArchitecturePending bool   `json:"architecturePending,omitempty"`
	// NotDeliveredBranch: the run was closed without delivering; its
	// merged work is on this branch.
	NotDeliveredBranch string `json:"notDeliveredBranch,omitempty"`
	// NotDelivered says in full where the work of that run is, also when
	// nothing was merged.
	NotDelivered string `json:"notDelivered,omitempty"`
}

type Marshal struct {
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	ModelDefault  bool   `json:"modelDefault,omitempty"`
	Effort        string `json:"effort"`
	Connection    string `json:"connection,omitempty"` // "ACP 2.17.0" or "direct"
	InUse         bool   `json:"inUse"`
	Doing         string `json:"doing"`
	ContextPct    int    `json:"contextPct"`
	ContextUsed   int    `json:"contextUsed"`
	ContextWindow int    `json:"contextWindow"`
	Limit5hPct    int    `json:"limit5hPct"`
	WeeklyPct     int    `json:"weeklyPct"`
	ChatBound     bool   `json:"chatBound"`
	InputClear    bool   `json:"inputClear"`
	InputKnown    bool   `json:"inputKnown"`

	Limit5hResets []vm.LimitReset `json:"limit5hResets,omitempty"`
	WeeklyResets  []vm.LimitReset `json:"weeklyResets,omitempty"`
}

type Stage struct {
	Name        string `json:"name"`
	State       string `json:"state"`
	Note        string `json:"note"`
	ReviewReady bool   `json:"reviewReady,omitempty"`
}

type Plan struct {
	Goal        string  `json:"goal,omitempty"`
	Title       string  `json:"title"`
	Accepted    string  `json:"accepted"`
	Stages      []Stage `json:"stages"`
	Done        int     `json:"done"`
	Active      int     `json:"active"`
	Waiting     int     `json:"waiting"`
	Total       int     `json:"total"`
	ETA         int64   `json:"etaSec"`
	Throughput  []int   `json:"throughput"`
	MergedPerHr int     `json:"mergedPerHr"`
	Reworked    int     `json:"reworked"`
	Tokens      int64   `json:"tokens"`
	TokensKnown bool    `json:"tokensKnown,omitempty"`
}

type Lane struct {
	Name       string `json:"name"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Effort     string `json:"effort,omitempty"`
	Task       string `json:"task"`
	Step       string `json:"step"`
	Reviewing  bool   `json:"reviewing"`
	Elapsed    int64  `json:"elapsedSec"`
	LastSignal int64  `json:"lastSignalSec"`
	Stale      bool   `json:"stale"`
	Selected   bool   `json:"selected"`
	Process    string `json:"process,omitempty"`
	Turn       string `json:"turn,omitempty"`
	ModelWait  int64  `json:"modelWaitSec,omitempty"`
	Note       string `json:"note,omitempty"`
	// Rate is the lane's last finished task in output tokens per second of
	// model time, absent when not reported; 0 is a speed below one.
	Rate *int `json:"rate,omitempty"`
	// Signal is the last worker signal: its observed time, so the page
	// ticks its age, and its state as the server judged it.
	Signal  Signal   `json:"signal"`
	Waiting *Waiting `json:"waiting"`
	vm.LaneActivity
}

// laneActivity is a for the page: its texts are the worker's.
func laneActivity(a vm.LaneActivity) vm.LaneActivity {
	a.Doing, a.TodoNow, a.Notice = plain(a.Doing, DetailChars), plain(a.TodoNow, DetailChars), plain(a.Notice, DetailChars)
	return a
}

// Signal is a lane's last worker signal. State is live, quiet, stale,
// unverifiable, exited or none; only the server says stale, unverifiable
// or exited, and unverifiable is never shown as exited.
type Signal struct {
	At    string `json:"at"`
	State string `json:"state"`
	Label string `json:"label"`
}

// Waiting is why a run, task, lane or approval waits: a code ("unknown"
// when no cause is known), a label, what blocks it and when it may move
// again ("" when unknown), where the reason came from and where to look.
type Waiting struct {
	Code      string `json:"code"`
	Label     string `json:"label"`
	BlockerID string `json:"blockerId,omitempty"`
	RetryAt   string `json:"retryAt,omitempty"`
	Source    string `json:"source"`
	Inspect   string `json:"inspect"`
}

// Approval is one approval awaiting an answer. createdAt and expiresAt let
// the page tick its age; ageSec is its age when the frame was made (0 when
// the frame has no clock). reason is redacted and capped. actions are the
// owner's bound answers, empty when it cannot be answered from here.
type Approval struct {
	ID          string   `json:"id"`
	TaskID      string   `json:"taskId"`
	Awaiting    string   `json:"awaiting"`
	CreatedAt   string   `json:"createdAt"`
	ExpiresAt   string   `json:"expiresAt"`
	AgeSec      int64    `json:"ageSec"`
	Status      string   `json:"status"`
	Reason      string   `json:"reason"`
	Destination string   `json:"destination"`
	Command     string   `json:"command"`
	Actions     []Key    `json:"actions"`
	Waiting     *Waiting `json:"waiting"`
}

// ReasonMax is the most of an approval's reason a frame carries.
const ReasonMax = 160

func waiting(w *vm.Waiting) *Waiting {
	if w == nil {
		return nil
	}
	return &Waiting{Code: w.Code, Label: redaction.RedactAll(w.Label), BlockerID: w.BlockerID, RetryAt: stamp(w.RetryAt),
		Source: w.Source, Inspect: redaction.RedactAll(w.Inspect)}
}

func approvals(in []vm.Approval, now time.Time) []Approval {
	out := make([]Approval, 0, len(in))
	for _, a := range in {
		reason := strings.TrimSpace(redaction.RedactAll(a.Reason))
		if r := []rune(reason); len(r) > ReasonMax {
			reason = string(r[:ReasonMax]) + "…"
		}
		row := Approval{ID: a.ID, TaskID: a.TaskID, Awaiting: a.Awaiting, CreatedAt: stamp(a.CreatedAt), ExpiresAt: stamp(a.ExpiresAt),
			Status: a.Status, Reason: reason, Destination: redaction.RedactAll(a.Destination), Command: redaction.RedactAll(a.Command),
			Actions: keys(a.Actions), Waiting: waiting(a.Waiting)}
		if !now.IsZero() && !a.CreatedAt.IsZero() {
			row.AgeSec = secs(now.Sub(a.CreatedAt))
		}
		out = append(out, row)
	}
	return out
}

type Lanes struct {
	Items  []Lane `json:"items"`
	Limits string `json:"limits"`
	// Max is the most workers that can run at once; absent when unknown.
	Max int `json:"max,omitempty"`
}

type Task struct {
	Returns        int                     `json:"returns,omitempty"`
	Starts         int                     `json:"starts,omitempty"`
	ManualAttempts []marshal.ManualAttempt `json:"manualAttempts,omitempty"`
	ID             string                  `json:"id"`
	Title          string                  `json:"title"`
	Files          string                  `json:"files"`
	Writer         string                  `json:"writer"`
	Model          string                  `json:"model,omitempty"`
	Effort         string                  `json:"effort,omitempty"`
	Reviewer       string                  `json:"reviewer"`
	State          string                  `json:"state"`
	Note           string                  `json:"note"`
	// Check is "check not run: <reason>", "" when the check ran.
	Check string `json:"check,omitempty"`
	// Provider is its worker's retry or capacity notice, "" for none.
	Provider string `json:"wait"`
	// Waiting is why the task does not move, null while it builds or is done.
	Waiting      *Waiting       `json:"waiting"`
	ReviewWait   *vm.ReviewWait `json:"reviewWait,omitempty"`
	ReviewQueued bool           `json:"reviewQueued,omitempty"`
}

type Worker struct {
	Provider  string         `json:"provider"`
	Glyph     string         `json:"glyph"`
	LeftPct   int            `json:"leftPct"`
	Tag       string         `json:"tag"`
	TagTone   string         `json:"tagTone"`
	Detail    string         `json:"detail"`
	SignedIn  bool           `json:"signedIn"`
	Installed bool           `json:"installed"`
	Reason    string         `json:"reason"`
	FirstRun  string         `json:"firstRun,omitempty"`
	Facts     *ProviderFacts `json:"facts,omitempty"`
}

type ProviderFacts struct {
	Installation string `json:"installation"`
	Version      string `json:"version,omitempty"`
	SignIn       string `json:"signIn"`
	AuthSource   string `json:"authSource,omitempty"`
	VerifiedAt   string `json:"verifiedAt,omitempty"`
	VerifiedTill string `json:"verifiedTill,omitempty"`
}

// FirstUse contains only display labels and dispatch readiness. Guidance
// is absent until a trusted host can verify a copy target for this check.
type FirstUse struct {
	Engines  []EngineReadiness `json:"engines"`
	Guidance *SetupGuidance    `json:"guidance,omitempty"`
}

type EngineReadiness struct {
	Label    string `json:"label"`
	State    string `json:"state"`
	Required bool   `json:"required,omitempty"` // a program Marshal needs, not an engine
	Reason   string `json:"reason,omitempty"`
	Install  string `json:"install,omitempty"` // the known install command or link
}

type SetupGuidance struct {
	Label       string `json:"label"`
	Reason      string `json:"reason"`
	CopyCommand string `json:"copyCommand"`
}

func firstUseFrame(limits []vm.ProviderLimits, setup vm.PlatformSetup) *FirstUse {
	card := vm.ProjectFirstUse(limits, setup)
	if len(card.Engines) == 0 {
		return nil
	}
	out := &FirstUse{Engines: make([]EngineReadiness, 0, len(card.Engines))}
	for _, engine := range card.Engines {
		// ProjectFirstUse accepts only canonical engines and host prerequisites.
		label := engine.Label()
		install, _ := card.RowInstall(engine)
		out.Engines = append(out.Engines, EngineReadiness{
			Label: label, State: string(engine.State), Required: engine.Required(),
			Reason: card.RowReason(engine), Install: install,
		})
		if g := card.Guidance; g != nil && g.Provider == engine.Provider {
			out.Guidance = &SetupGuidance{Label: label, Reason: g.Reason, CopyCommand: g.CopyCommand}
		}
	}
	return out
}

// ProviderLimits is one provider's limits. State is "usable", "out", "not
// signed in", "not checked" or "not installed"; the rows with drives set
// decide it.
type ProviderLimits struct {
	Provider    string     `json:"provider"`
	Model       string     `json:"model"`
	State       string     `json:"state"`
	Reason      string     `json:"reason"`
	Rows        []LimitRow `json:"rows"`
	Account     string     `json:"account,omitempty"`
	Label       string     `json:"label,omitempty"`
	Plan        string     `json:"plan,omitempty"`
	Email       string     `json:"email,omitempty"` // masked
	Dispatch    bool       `json:"dispatch,omitempty"`
	OnlyAccount bool       `json:"onlyAccount,omitempty"`
	From        string     `json:"from,omitempty"`
	AsOf        string     `json:"asOf,omitempty"`
	ReadAt      string     `json:"readAt,omitempty"`
	Err         string     `json:"err,omitempty"`
	Stale       bool       `json:"stale,omitempty"`
	FreshForSec int64      `json:"freshForSec,omitempty"`
	// ResetCredits is how many limit resets the account can still use, and
	// UsageAllowed whether the provider allows ordinary use now. Both are
	// absent when the provider did not say.
	ResetCredits *int  `json:"resetCredits,omitempty"`
	UsageAllowed *bool `json:"usageAllowed,omitempty"`
	// Room is absent for a provider that has no account limits to read.
	Room *AccountRoom `json:"room,omitempty"`
}

// AccountRoom is whether the account can take work: "room", "limited" or
// "unknown". returnsAt is when a limited account is back, absent when that
// is not known. name and resetsNext are sent only when the provider has
// several accounts: a masked email or "Codex 2", never a folder.
type AccountRoom struct {
	State      string `json:"state"`
	ReturnsAt  string `json:"returnsAt,omitempty"`
	ResetsNext bool   `json:"resetsNext,omitempty"`
	Name       string `json:"name,omitempty"`
}

// LimitRow is one limit window. percentLeft is -1 when the provider does not
// report it (source says why): the page draws no bar for it. resetsAt and
// observedAt are RFC 3339 with their zone, "" when unknown.
type LimitRow struct {
	Family      string   `json:"family"`
	Window      string   `json:"window"`
	PercentLeft int      `json:"percentLeft"`
	ResetsAt    string   `json:"resetsAt"`
	ObservedAt  string   `json:"observedAt"`
	Source      string   `json:"source"`
	Drives      bool     `json:"drives"`
	Label       string   `json:"label,omitempty"`
	OtherModel  bool     `json:"otherModel,omitempty"`
	ExactLeft   *float64 `json:"exactLeft,omitempty"`
	Duration    int64    `json:"durationSec,omitempty"`
	NotStarted  bool     `json:"notStarted,omitempty"`
}

type Inbox struct {
	Selected   string   `json:"selected,omitempty"`
	Beside     []string `json:"beside,omitempty"`
	BesideOpen []string `json:"besideOpen,omitempty"` // per title, what opens its card
	Open       []string `json:"open,omitempty"`
	Inspecting bool     `json:"inspecting,omitempty"`
	Setup      bool     `json:"setup,omitempty"`
	Count      int      `json:"count"`
	Lines      []string `json:"lines"`
	Next       string   `json:"next"`
}

type Event struct {
	At     string `json:"at"`
	Kind   string `json:"kind"`
	Text   string `json:"text"`
	Detail string `json:"detail,omitempty"`
	Tone   string `json:"tone"`
	Count  int    `json:"count"`
	Last   string `json:"last"`
	ID     string `json:"id,omitempty"`
	Task   string `json:"task,omitempty"`
	Branch string `json:"branch,omitempty"`
}

type Step struct {
	At   string `json:"at"`
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type Steps struct {
	Items []Step `json:"items"`
	Quiet int64  `json:"quietSec"`
	Model string `json:"model"`
}

type Request struct {
	Sent    string `json:"sent"`
	What    string `json:"what"`
	Answer  string `json:"answer"`
	Latency int64  `json:"latencySec"`
	Tone    string `json:"tone"`
}

type Chat struct {
	Bound      bool   `json:"bound"`
	Restarts   int    `json:"restarts"`
	ReboundAt  string `json:"reboundAt"`
	Resent     int    `json:"resent"`
	InputClear bool   `json:"inputClear"`
	InputKnown bool   `json:"inputKnown"`
	Answered   int    `json:"answered"`
	Stage      string `json:"stage"`
	Error      string `json:"error,omitempty"`
}

type Check struct {
	Mark  string `json:"mark"`
	Label string `json:"label"`
	Text  string `json:"text"`
	Tag   string `json:"tag"`
	Hint  string `json:"hint"`
}

type Setting struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type Readiness struct {
	SessionLabel string    `json:"sessionLabel"`
	Checks       []Check   `json:"checks"`
	Ready        int       `json:"ready"`
	Total        int       `json:"total"`
	TelemetryOn  bool      `json:"telemetryOn"`
	TelemetryAsk bool      `json:"telemetryAsk"`
	Defaults     []Setting `json:"defaults"`
	Checked      string    `json:"checked"`
	Actions      []Key     `json:"actions"`
}

type Node struct {
	Name    string `json:"name"`
	Sub     string `json:"sub"`
	Changed bool   `json:"changed"`
}

type CardLine struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Text  string `json:"text"`
	Note  string `json:"note"`
	Tone  string `json:"tone"`
}

type Link struct {
	From    int  `json:"from"`
	To      int  `json:"to"`
	Both    bool `json:"both"`
	Changed bool `json:"changed"`
}

// Decision is the owner card. The review link is never sent: it carries the
// architecture review's private token, which is the owner's Accept.
type Decision struct {
	Resume       bool       `json:"resume,omitempty"`
	Binding      string     `json:"binding,omitempty"`
	Kind         string     `json:"kind"`
	Title        string     `json:"title"`
	Corner       string     `json:"corner"`
	Summary      string     `json:"summary"`
	ChangedNote  string     `json:"changedNote"`
	Nodes        []Node     `json:"nodes"`
	Lines        []CardLine `json:"lines"`
	HasLink      bool       `json:"hasLink"`
	NoDisplay    bool       `json:"noDisplay"`
	SelfApproval string     `json:"selfApproval"`
	Actions      []Key      `json:"actions"`
	Links        []Link     `json:"links"`
	// Revision is what a typed choice binds; Choices every action of the
	// card by typed id; Plan the drafted plan an approval binds (nil for
	// other cards).
	Revision string       `json:"revision"`
	Choices  []Choice     `json:"choices"`
	Plan     *PlanPreview `json:"plan,omitempty"`

	AnswerPending bool `json:"answerPending,omitempty"`
}

// Choice is one typed action of a decision card.
type Choice struct {
	ID    string `json:"id"`
	Value string `json:"value"`
	Key   string `json:"key"`
	Label string `json:"label"`
	Local bool   `json:"local"`
}

// PlanPreview is the drafted plan, redacted, with the digest its approval
// must carry.
type PlanPreview struct {
	ID      string     `json:"id"`
	Version int64      `json:"version"`
	Digest  string     `json:"digest"`
	Tasks   []PlanTask `json:"tasks"`
}

type PlanTask struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	DependsOn []string `json:"dependsOn"`
	Files     []string `json:"files"`
	Criteria  []string `json:"criteria"`
	Checks    []string `json:"checks"`
}

// planLines is ss redacted, at most 50 of them.
func planLines(ss []string) []string {
	out := []string{}
	for i, x := range ss {
		if i == 50 {
			out = append(out, "…")
			break
		}
		out = append(out, redaction.RedactAll(x))
	}
	return out
}

func planPreview(p *vm.PlanPreview) *PlanPreview {
	if p == nil {
		return nil
	}
	out := &PlanPreview{ID: p.ID, Version: p.Version, Digest: p.Digest, Tasks: []PlanTask{}}
	for _, t := range p.Tasks {
		out.Tasks = append(out.Tasks, PlanTask{ID: redaction.RedactAll(t.ID), Title: redaction.RedactAll(t.Title), DependsOn: planLines(t.DependsOn), Files: planLines(t.Files), Criteria: planLines(t.Criteria), Checks: planLines(t.Checks)})
	}
	return out
}

type PausedTask struct {
	Title    string `json:"title"`
	Progress string `json:"progress"`
	Kept     string `json:"kept"`
}

type Paused struct {
	Revision         string       `json:"revision,omitempty"`
	AmendedPlanReady bool         `json:"amendedPlanReady,omitempty"`
	Binding          string       `json:"binding,omitempty"`
	Kind             string       `json:"kind"`
	Title            string       `json:"title"`
	Resets           string       `json:"resets"`
	Cause            string       `json:"cause"`
	Tasks            []PausedTask `json:"tasks"`
	Will             string       `json:"will"`
	Actions          []Key        `json:"actions"`
	Room             string       `json:"room"`
	Run              string       `json:"run"`
}

type Key struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// stampMs is the time of a frame. The page counts on from it, and without the
// milliseconds its clocks would run up to a second behind the terminal.
func stampMs(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02T15:04:05.000Z07:00")
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

func secs(d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	return int64(d / time.Second)
}

func keys(in []vm.Key) []Key {
	out := make([]Key, 0, len(in))
	for _, k := range in {
		out = append(out, Key{Key: k.Key, Label: k.Label})
	}
	return out
}

// CardButtonLabel formats the label used by the browser and by chat guidance.
func CardButtonLabel(label string) string {
	if label == "" {
		return ""
	}
	first, size := utf8.DecodeRuneInString(label)
	return string(unicode.ToUpper(first)) + label[size:]
}

func limits(in []vm.ProviderLimits, now time.Time) []ProviderLimits {
	out := make([]ProviderLimits, 0, len(in))
	type account struct{ provider, id string }
	rooms := map[account]*AccountRoom{}
	if !now.IsZero() { // without a clock nothing can be told of a reset
		for _, a := range vm.Accounts(in, now) {
			rooms[account{a.Provider, a.Account}] = &AccountRoom{State: string(a.State), ReturnsAt: stamp(a.ReturnsAt),
				ResetsNext: a.ResetsNext, Name: plain(a.Label, 120)}
		}
	}
	for _, p := range in {
		l := ProviderLimits{Provider: p.Provider, Model: p.Model, State: string(p.State), Reason: p.Reason, Rows: make([]LimitRow, 0, len(p.Rows))}
		l.Account, l.From, l.AsOf, l.ReadAt, l.Err, l.Stale = plain(p.Account, DetailChars), plain(p.From, DetailChars), stamp(p.AsOf), stamp(p.ReadAt), plain(p.Err, DetailChars), p.Stale
		l.Label, l.Plan, l.Email, l.Dispatch = plain(p.Label, 80), plain(p.Plan, 40), plain(p.Email, 120), p.Dispatch
		l.OnlyAccount = p.OnlyAccount
		l.ResetCredits, l.UsageAllowed, l.Room = p.ResetCredits, p.UsageAllowed, rooms[account{p.Provider, p.Account}]
		if l.AsOf != "" {
			l.FreshForSec = secs(usage.FreshFor)
		}
		for _, r := range p.Rows {
			percent, exact := r.PercentLeft, r.ExactLeft
			if exact != nil && !(*exact >= 0 && *exact <= 100) {
				percent, exact = -1, nil
			}
			l.Rows = append(l.Rows, LimitRow{Family: r.Family, Window: usage.HumaneWindow(r.Window), PercentLeft: percent, ResetsAt: stamp(r.ResetsAt),
				ObservedAt: stamp(r.ObservedAt), Source: r.Source, Drives: r.Drives, OtherModel: r.OtherModel, Label: r.Label, ExactLeft: exact, Duration: secs(r.Duration), NotStarted: r.NotStarted})
		}
		out = append(out, l)
	}
	return out
}

// A provider can report milliseconds as Unix seconds. Keep the measured
// headline and only send deadlines that time.Time can encode as RFC 3339.
func plannerResets(resets []vm.LimitReset) []vm.LimitReset {
	var valid []vm.LimitReset
	var buf [40]byte
	for _, reset := range resets {
		if _, err := reset.At.AppendText(buf[:0]); err == nil {
			valid = append(valid, reset)
		}
	}
	return valid
}

func autoLockedText() string {
	if marshal.AutoLocked() {
		return marshal.AutoLockedText
	}
	return ""
}

// FromBoard is b in its wire form. Every slice is non-nil, so the page reads
// an empty list, never null.
func FromBoard(b vm.Board) Frame {
	f := Frame{
		Console:      consoleFrame(vm.ProjectConsole(b)),
		Settings:     b.Settings,
		Architecture: b.Architecture,
		CommandWaits: b.CommandWaits,
		CurrentRunID: vm.DisplayRunID(b.CurrentRunID),
		LastRun:      b.LastRun, V: Version, Screen: string(b.Screen), Now: stampMs(b.Now),
		Top: TopBar{WorkMode: b.Top.WorkMode, ChooseWorkMode: b.Top.ChooseWorkMode, AutoLocked: autoLockedText(), Version: b.Top.Version, Project: b.Top.Project, Run: b.Top.Run, State: b.Top.State, StateTone: string(b.Top.StateTone),
			Finalization: string(b.Top.Finalization), Workers: b.Top.Workers, Reviewing: b.Top.Reviewing, Built: b.Top.Built, Failed: b.Top.Failed, Inbox: b.Top.Inbox, Clock: stamp(b.Top.Clock), ProviderHomeNotice: b.Top.ProviderHomeNotice},
		NowLine: NowLine{ManualDelivered: b.NowLine.ManualDelivered, VerificationNext: b.NowLine.VerificationNext, DeliveryBranch: b.NowLine.DeliveryBranch, Marshal: b.NowLine.Marshal, Work: b.NowLine.Work, StallWaiting: b.NowLine.StallWaiting, EarlierRuns: b.NowLine.EarlierRuns, FromYou: b.NowLine.FromYou, FromYouArchitecture: b.NowLine.FromYouArchitecture, FromYouOK: b.NowLine.FromYouOK, ChatAsked: b.NowLine.ChatAsked, ChatPrompt: b.NowLine.ChatPrompt, ChatStartup: b.NowLine.ChatStartup, ChatQueued: b.NowLine.ChatQueued, ArchitecturePending: b.NowLine.ArchitecturePending, NotDeliveredBranch: b.NowLine.NotDeliveredBranch, NotDelivered: b.NowLine.NotDelivered},
		Marshal: Marshal{Provider: b.Marshal.Provider, Model: b.Marshal.Model, ModelDefault: b.Marshal.ModelDefault, Effort: b.Marshal.Effort, Connection: b.Marshal.Connection, InUse: b.Marshal.InUse, Doing: b.Marshal.Doing,
			ContextPct: b.Marshal.ContextPct, ContextUsed: b.Marshal.ContextUsed, ContextWindow: b.Marshal.ContextWindow,
			Limit5hResets: plannerResets(b.Marshal.Limit5hResets), WeeklyResets: plannerResets(b.Marshal.WeeklyResets),
			Limit5hPct: b.Marshal.Limit5hPct, WeeklyPct: b.Marshal.WeeklyPct, ChatBound: b.Marshal.ChatBound,
			InputClear: b.Marshal.InputClear, InputKnown: b.Marshal.InputKnown},
		Plan: Plan{Goal: redaction.Private(b.Plan.Goal), Title: b.Plan.Title, Accepted: b.Plan.Accepted, Stages: []Stage{}, Done: b.Plan.Done, Active: b.Plan.Active,
			Waiting: b.Plan.Waiting, Total: b.Plan.Total, ETA: secs(b.Plan.ETA), Throughput: append([]int{}, b.Plan.Throughput...),
			MergedPerHr: b.Plan.MergedPerHr, Reworked: b.Plan.Reworked, Tokens: b.Plan.Tokens, TokensKnown: b.Plan.TokensKnown},
		Lanes:     Lanes{Items: []Lane{}, Limits: b.Lanes.Limits, Max: b.Lanes.Max},
		Tasks:     []Task{},
		Waiting:   waiting(b.Waiting),
		Approvals: approvals(b.Approvals, b.Now),
		Workers:   []Worker{},
		Limits:    limits(b.Limits, b.StatusNow()),
		FirstUse:  firstUseFrame(b.Limits, setup.Current()),
		Inbox:     Inbox{Selected: b.Inbox.Selected, Beside: b.Inbox.Beside, BesideOpen: b.Inbox.BesideOpen, Open: b.Inbox.Open, Inspecting: b.Inbox.Inspecting, Setup: b.Inbox.Setup, Count: b.Inbox.Count, Lines: append([]string{}, b.Inbox.Lines...), Next: b.Inbox.Next},
		Activity:  []Event{},
		Steps:     Steps{Items: []Step{}, Quiet: secs(b.Steps.Quiet), Model: b.Steps.Model},
		Requests:  []Request{},
		Chat: Chat{Bound: b.Chat.Bound, Restarts: b.Chat.Restarts, ReboundAt: stamp(b.Chat.ReboundAt), Resent: b.Chat.Resent,
			InputClear: b.Chat.InputClear, InputKnown: b.Chat.InputKnown, Answered: b.Chat.Answered, Stage: b.Chat.Stage, Error: b.Chat.Error},
		Ready: Readiness{SessionLabel: b.Ready.SessionLabel, Checks: []Check{}, Ready: b.Ready.Ready, Total: b.Ready.Total, TelemetryOn: b.Ready.TelemetryOn,
			TelemetryAsk: b.Ready.TelemetryAsk, Defaults: []Setting{}, Checked: stamp(b.Ready.Checked), Actions: keys(b.Ready.Actions)},
		Keys: keys(b.Keys),
		System: System{CPUPct: b.System.CPUPct, MemPct: b.System.MemPct, DiskPct: b.System.DiskPct, TempC: b.System.TempC,
			Memory: spaceOf(b.System.Memory), Disk: spaceOf(b.System.Disk),
			LowDisk: b.System.LowDisk, ThermalGuard: b.System.ThermalGuard, ThermalCap: b.System.ThermalCap, Notice: b.System.Notice,
			UpdateAvailable: b.System.UpdateAvailable, MCPFailed: b.System.MCPFailed, MCPFailure: plain(b.System.MCPFailure, DetailChars),
			History: gauges(b.System.History)},
		MarshalSays: marshalSays(b.MarshalSays),
	}
	f.CommandFailure = plain(b.CommandFailure, DetailChars)
	f.CommandFailureSequence = b.CommandFailureSequence
	if n := b.ProjectNotice; n.ID != "" {
		f.ProjectNotice = &Notice{ID: n.ID, Text: plain(n.Text, DetailChars)}
	}
	if settingscatalog.EditionLabel == "default" && f.Top.WorkMode == string(marshal.WorkModeManual) {
		rule := settingscatalog.MarshalModelInputRule()
		f.MarshalModelRule = &rule
	}
	if marshal.ManualSafeguardsOptional {
		f.ManualMergeAction = app.ManualMergeAction
	}
	for _, s := range b.Plan.Stages {
		f.Plan.Stages = append(f.Plan.Stages, Stage{Name: s.Name, State: s.State, Note: s.Note, ReviewReady: s.ReviewReady})
	}
	for _, l := range b.Lanes.Items {
		f.Lanes.Items = append(f.Lanes.Items, Lane{Name: redaction.Private(l.Name), Provider: l.Provider, Model: l.Model, Effort: l.Effort, Task: redaction.Private(l.Task), Step: l.Step,
			Reviewing: l.Reviewing, Elapsed: secs(l.Elapsed), LastSignal: secs(l.LastSignal), Stale: l.Stale, Selected: l.Selected,
			Process: l.Process, Turn: l.Turn, ModelWait: secs(l.ModelWait), Note: l.Note, Rate: vm.RateFigure(l.Rate),
			Signal: Signal{At: stamp(l.Signal.At), State: l.Signal.State, Label: l.Signal.Label}, Waiting: waiting(l.Waiting), LaneActivity: laneActivity(l.LaneActivity)})
	}
	for _, t := range b.Tasks {
		row := Task{Returns: t.Returns, Starts: t.Starts, ManualAttempts: slices.Clone(t.ManualAttempts), ReviewQueued: t.ReviewQueued, ID: t.ID, Title: t.Title, Files: t.Files, Writer: t.Writer, Model: plain(t.Model, DetailChars), Effort: plain(t.Effort, DetailChars), Reviewer: t.Reviewer, State: t.State, Note: redaction.Private(t.Note), Check: plain(t.Check, DetailChars), Provider: plain(t.Provider, DetailChars), Waiting: waiting(t.Waiting)}
		for i := range row.ManualAttempts {
			a := &row.ManualAttempts[i]
			a.Stage = redaction.Private(a.Stage)
			a.Phase = redaction.Private(a.Phase)
			a.Outcome = redaction.Private(a.Outcome)
		}
		if t.ReviewWait != nil {
			review := *t.ReviewWait
			review.Description = plain(review.Description, DetailChars)
			row.ReviewWait = &review
		}
		f.Tasks = append(f.Tasks, row)
	}
	for _, w := range b.Workers {
		row := Worker{Provider: w.Provider, Glyph: w.Glyph, LeftPct: w.LeftPct, Tag: w.Tag, TagTone: string(w.TagTone),
			Detail: w.Detail, SignedIn: w.SignedIn, Installed: w.Installed, Reason: w.Reason, FirstRun: w.FirstRun}
		if facts := w.Facts; facts != nil {
			row.Facts = &ProviderFacts{Installation: facts.Installation, Version: plain(facts.Version, DetailChars),
				SignIn: facts.SignIn, AuthSource: plain(facts.AuthSource, DetailChars), VerifiedAt: stamp(facts.VerifiedAt), VerifiedTill: stamp(facts.VerifiedTill)}
		}
		f.Workers = append(f.Workers, row)
	}
	for _, e := range b.Activity {
		f.Activity = append(f.Activity, Event{At: stamp(e.At), Kind: e.Kind, Text: redaction.Private(e.Text), Detail: redaction.Private(e.Detail), Tone: string(e.Tone), Count: e.Count, Last: stamp(e.Last),
			ID: e.ID, Task: redaction.Private(e.Task), Branch: redaction.Private(e.Branch)})
	}
	for _, s := range b.Steps.Items {
		f.Steps.Items = append(f.Steps.Items, Step{At: stamp(s.At), Kind: s.Kind, Text: redaction.Private(s.Text)})
	}
	for _, r := range b.Requests {
		f.Requests = append(f.Requests, Request{Sent: stamp(r.Sent), What: r.What, Answer: r.Answer, Latency: secs(r.Latency), Tone: string(r.Tone)})
	}
	for _, c := range b.Ready.Checks {
		f.Ready.Checks = append(f.Ready.Checks, Check{Mark: c.Mark, Label: c.Label, Text: c.Text, Tag: c.Tag, Hint: c.Hint})
	}
	for _, d := range b.Ready.Defaults {
		f.Ready.Defaults = append(f.Ready.Defaults, Setting{Name: d[0], Value: d[1]})
	}
	if d := b.Decision; d != nil {
		c := &Decision{Resume: d.Resume, AnswerPending: d.AnswerPending, Binding: d.Binding, Kind: d.Kind, Title: d.Title, Corner: d.Corner, Summary: d.Summary, ChangedNote: d.ChangedNote,
			Nodes: []Node{}, Lines: []CardLine{}, HasLink: d.Link != "", NoDisplay: d.NoDisplay, SelfApproval: d.SelfApproval,
			Actions: keys(d.Actions), Links: []Link{}, Revision: d.Revision, Choices: []Choice{}, Plan: planPreview(d.Plan)}
		for _, x := range d.Choices {
			c.Choices = append(c.Choices, Choice{ID: x.ID, Value: x.Value, Key: x.Key, Label: CardButtonLabel(x.Label), Local: x.Local})
		}
		for _, n := range d.Nodes {
			c.Nodes = append(c.Nodes, Node{Name: n.Name, Sub: n.Sub, Changed: n.Changed})
		}
		for _, l := range d.Lines {
			c.Lines = append(c.Lines, CardLine{Key: l.Key, Label: l.Label, Text: l.Text, Note: l.Note, Tone: string(l.Tone)})
		}
		for _, l := range d.Links {
			c.Links = append(c.Links, Link{From: l.From, To: l.To, Both: l.Both, Changed: l.Changed})
		}
		f.Decision = c
	}
	if p := b.Paused; p != nil {
		c := &Paused{Revision: p.Revision, AmendedPlanReady: p.AmendedPlanReady, Binding: p.Binding, Kind: p.Kind, Title: p.Title, Resets: p.Resets, Cause: p.Cause, Tasks: []PausedTask{}, Will: p.Will,
			Actions: keys(p.Actions), Room: p.Room, Run: p.Run}
		for _, t := range p.Tasks {
			c.Tasks = append(c.Tasks, PausedTask{Title: t.Title, Progress: t.Progress, Kept: t.Kept})
		}
		f.Paused = c
	}
	if f.Settings.Rows == nil {
		f.Settings.Rows = []settingscatalog.Row{}
	}
	if f.Settings.Changes == nil {
		f.Settings.Changes = []settingscatalog.Change{}
	}
	bindAttention(f.Console, b)
	return f
}

// encodeFrame is f as JSON with private link keys cut out of free text.
func encodeFrame(f Frame) ([]byte, error) {
	body, _, err := encodeFrameKeyed(f)
	return body, err
}

// encodeFrameKeyed is encodeFrame and f's change key from one encode of the
// frame. The key is a hash of the body without what changes on its own:
// the clock (now, top.clock), the time left in the status line's texts, the
// approvals' ages and the seconds since the last tool call (the page ticks
// them from the frame's times; only whether there was a tool call stays) and
// the host gauges (sent apart as vitals). Everything else, the action tokens
// included, is in it, so spending a token or any other change wakes the
// stream. When a part cannot be found the key is the whole body: the frame
// counts as changed, never as unchanged.
func encodeFrameKeyed(f Frame) (body, key []byte, err error) {
	raw, err := json.Marshal(f)
	if err != nil {
		return nil, nil, err
	}
	body = redactTokenParams(raw)
	key, _ = changeKey(body, f)
	return body, key, nil
}

// changeKey hashes body with the volatile parts of f replaced by their
// blank forms; ok is false when a part was not found and the whole body
// was hashed. The parts are listed in the order json.Marshal writes them.
func changeKey(body []byte, f Frame) (key []byte, ok bool) {
	blankTop := f.Top
	blankTop.Clock = ""
	var parts [][2][]byte
	if blank := withoutCountdowns(f); blank != nil {
		parts = append(parts, [2][]byte{jsonFields("console", f.Console), jsonFields("console", blank)})
	}
	parts = append(parts, [2][]byte{
		jsonFields("now", f.Now, "top", f.Top),
		jsonFields("now", "", "top", blankTop),
	})
	if slices.ContainsFunc(f.Approvals, func(a Approval) bool { return a.AgeSec != 0 }) {
		blank := slices.Clone(f.Approvals)
		for n := range blank {
			blank[n].AgeSec = 0
		}
		parts = append(parts, [2][]byte{jsonFields("approvals", f.Approvals), jsonFields("approvals", blank)})
	}
	if f.Steps.Quiet > 1 {
		blank := f.Steps
		blank.Quiet = 1
		parts = append(parts, [2][]byte{jsonFields("steps", f.Steps), jsonFields("steps", blank)})
	}
	blankSystem := f.System
	blankSystem.CPUPct, blankSystem.MemPct, blankSystem.DiskPct, blankSystem.TempC = 0, 0, 0, 0
	blankSystem.Memory, blankSystem.Disk, blankSystem.History = nil, nil, nil
	parts = append(parts, [2][]byte{jsonFields("system", f.System), jsonFields("system", blankSystem)})

	h := sha256.New()
	rest := body
	for _, p := range parts {
		i := bytes.Index(rest, p[0])
		if p[0] == nil || p[1] == nil || i < 0 {
			sum := sha256.Sum256(body)
			return sum[:], false
		}
		h.Write(rest[:i])
		h.Write(p[1])
		rest = rest[i+len(p[0]):]
	}
	h.Write(rest)
	return h.Sum(nil), true
}

// withoutCountdowns is f's Console with the time left cut out of the limits
// and resets texts; nil without a Console or a clock. Everything else in them stays,
// so another percentage, account or reset is a change.
func withoutCountdowns(f Frame) *Console {
	if f.Console == nil {
		return nil
	}
	now, err := time.Parse(time.RFC3339, f.Now)
	if err != nil {
		return nil
	}
	now = now.Truncate(time.Second) // as the times it is compared with
	cut := func(at string, texts ...*string) {
		reset, err := time.Parse(time.RFC3339, at)
		if err != nil {
			return
		}
		left := vm.Left(reset, now)
		for _, s := range texts {
			*s = strings.Replace(strings.Replace(*s, "("+left+")", "()", 1), " "+left, " ", 1)
		}
	}
	out := *f.Console
	if l := out.Status.Limits; l != nil {
		c := *l
		cut(c.Reset5h, &c.Full)
		cut(c.ResetWk, &c.Full)
		out.Status.Limits = &c
	}
	if r := out.Status.Resets; r != nil {
		c := *r
		cut(c.At, &c.Full, &c.Medium, &c.Short)
		if c.BesideLimits != nil {
			b := *c.BesideLimits
			cut(c.At, &b.Full, &b.Medium, &b.Short)
			c.BesideLimits = &b
		}
		out.Status.Resets = &c
	}
	return &out
}

// jsonFields is how a frame's body writes consecutive fields: name, value
// pairs as "name":value,"name":value, private link keys cut as in the
// body. nil when a value does not encode.
func jsonFields(pairs ...any) []byte {
	var out []byte
	for n := 0; n+1 < len(pairs); n += 2 {
		name, err := json.Marshal(pairs[n])
		if err != nil {
			return nil
		}
		value, err := json.Marshal(pairs[n+1])
		if err != nil {
			return nil
		}
		if n > 0 {
			out = append(out, ',')
		}
		out = append(append(append(out, name...), ':'), value...)
	}
	return redactTokenParams(out)
}

// redactTokenParams cuts private link keys out of encoded JSON: the value
// after every "?token=", "&token=", "?t=" or "&t=" (& also as JSON writes
// it, \u0026) becomes "…". One pass that looks only at the "=" signs; it
// does exactly what replacing the regular expression
// ((?:[?&]|\\u0026)(?:token|t)=)[A-Za-z0-9_.~%-]+ by "${1}…" did
// (TestRedactTokenParamsMatchesRegexp, FuzzRedactTokenParams).
func redactTokenParams(body []byte) []byte {
	var out []byte // nil until the first key: most frames have none
	copied, last := 0, 0
	for i := 0; i < len(body); {
		j := bytes.IndexByte(body[i:], '=')
		if j < 0 {
			break
		}
		eq := i + j
		i = eq + 1
		if !linkKeyBefore(body, eq, last) {
			continue
		}
		end := eq + 1
		for end < len(body) && tokenParamByte(body[end]) {
			end++
		}
		if end == eq+1 {
			continue
		}
		out = append(out, body[copied:eq+1]...)
		out = append(out, "…"...)
		copied, last, i = end, end, end
	}
	if out == nil {
		return body
	}
	return append(out, body[copied:]...)
}

// linkKeyBefore reports whether body[:eq] ends with "token" or "t" after
// "?", "&" or "\u0026", all of it at or after from.
func linkKeyBefore(body []byte, eq, from int) bool {
	name := eq - 1
	switch {
	case name >= 0 && body[name] == 't':
	case bytes.HasSuffix(body[:eq], []byte("token")):
		name = eq - len("token")
	default:
		return false
	}
	if name-1 >= from && (body[name-1] == '?' || body[name-1] == '&') {
		return true
	}
	return name-6 >= from && bytes.HasSuffix(body[:name], []byte(`\u0026`))
}

// tokenParamByte is a byte of a link key's value: A-Z a-z 0-9 _ . ~ % -.
func tokenParamByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_' || c == '.' || c == '~' || c == '%' || c == '-'
}
