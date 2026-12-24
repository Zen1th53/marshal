package webboard

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/crashsend"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

// Actions are bound to the card and a single-use token before reaching the
// input loop. Named choices call the same handlers as terminal controls.

// Action is one owner action from the page.
type Action struct {
	Command *store.WebIntent
	Commit  func(func() Result) Result
	// Memory is a memory op's admitted payload, kept in memory only: the
	// journal holds a digest of its text (MemoryJournalValue).
	Memory *SettingPayload

	// Kind selects a named choice, command or message.
	Kind string
	// Card is the card the page acted on (CardID of its frame).
	Card string
	// Key is the card's key for "key" ("⏎", "x", "a", "esc", …).
	Key string
	// Text is the message for "say", or what a hard gate's confirmation
	// asks to type (the canonical id) for "key".
	Text string
	// Confirmed is set on the second click of a two-step action.
	Confirmed bool
	// Choice and Value name a decision card's typed choice for "decide";
	// Revision is the card's bound revision the page saw, Digest the plan
	// digest the owner read, Line the requirement line an edit changes and
	// Reason a return's reason.
	Choice, Value, Revision, Digest, Line, Reason string
}

// Result is what happened, for the page to say.
type Result struct {
	// Status is "done", "started" (a command the key started is still
	// running), "sent", "queued" or "refused"; "stale" means the
	// card changed on the Board (the page gets 409 and looks again).
	Status string `json:"status"`
	// Text is the Board's own answer in plain words.
	Text string `json:"text"`
	// FailureSequence matches the refusal to its streamed Board status.
	FailureSequence uint64 `json:"commandFailureSequence,omitempty"`
	// Link is the architecture review's private link after "open the
	// review": it goes only into this answer, never into a frame.
	Link string `json:"link,omitempty"`
	// Request is the journal id of the Manual step a chat sentence started;
	// the page follows its receipt (the architecture's opens the review).
	Request string `json:"request,omitempty"`
	// Confirm is set when the key armed a second step (the plan's reply,
	// the inbox's allow or deny): the page shows a Confirm button.
	Confirm *Confirm `json:"confirm,omitempty"`
	// Typed refusal metadata when Status is "refused" (or queued behind a blocker).
	Code         string                   `json:"code,omitempty"`
	Blocker      *marshal.OperationHolder `json:"blocker,omitempty"`
	Effects      marshal.RefusalEffects   `json:"effects,omitempty"`
	NextCommands []string                 `json:"nextCommands,omitempty"`
	EscalationID string                   `json:"escalationId,omitempty"`
	Attempt      int                      `json:"attempt,omitempty"`
}

// WithRefusal attaches a sanitized RefusalReceipt to the Web action reply.
func (r Result) WithRefusal(receipt marshal.RefusalReceipt) Result {
	s := receipt.Sanitized()
	r.Code = s.Code
	r.Blocker = s.Blocker
	r.Effects = s.Effects
	r.NextCommands = s.NextCommands
	r.EscalationID = s.EscalationID
	r.Attempt = s.Attempt
	return r
}

// Confirm is a second step the Board waits for.
type Confirm struct {
	Label  string `json:"label"`
	Prompt string `json:"prompt"`
	// Text is set when the confirmation reads typed text (a hard gate's
	// canonical id).
	Text         bool `json:"text"`
	TextOptional bool `json:"textOptional,omitempty"`
}

// Sink runs an action on the Board. It is nil for a read-only server.
type Sink func(ctx context.Context, a Action) Result

// Act is a frame's action section: the card on screen and one token per
// action the page may send for it. Each token is bound to the card's
// identity and content, the action, and the server's action count, so it
// works once and only for the card the page shows.
type Act struct {
	Card   string            `json:"card"`
	Tokens map[string]string `json:"tokens"`
	SayMax int               `json:"sayMax"`
}

// Limits of an action request.
const (
	// An owner memory edit carries a body of up to 16 KiB, JSON-escaped.
	maxActBody = 64 << 10
	// SayMax is the longest message to the Marshal, in characters.
	SayMax = 2000
	// actWait is how long the page waits for the Board to take an action.
	actWait = 20 * time.Second
)

// sayKey is the token name for a message to the Marshal.
const sayKey = "say"

// cardDigest is a short digest of v's JSON.
func cardDigest(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:12])
}

// CardID names the card f shows: its kind and a digest of what it says, so
// a card whose content changed is a different card: everything the owner
// decides on (what the buttons say, what the main one will do, the lines and
// parts shown) is in it. Only text that moves by itself is left out (the
// reset note, a task's progress and what of it is kept, the room left on
// other providers, the other lanes), so a card does not change under the
// owner's finger while nothing about the choice changed. With no card it is
// the screen.
func CardID(f Frame) string {
	switch {
	case f.Decision != nil:
		d := f.Decision
		plan := ""
		if d.Plan != nil {
			plan = d.Plan.Digest
		}
		return "decision:" + cardDigest(struct {
			Binding, Kind, Title, Corner, Summary, Changed, Self string
			Nodes                                                []Node
			Lines                                                []CardLine
			Actions                                              []Key
			Revision, Plan                                       string
			Choices                                              []Choice
		}{d.Binding, d.Kind, d.Title, d.Corner, d.Summary, d.ChangedNote, d.SelfApproval, d.Nodes, d.Lines, d.Actions, d.Revision, plan, d.Choices})
	case f.Paused != nil:
		p := f.Paused
		titles := make([]string, 0, len(p.Tasks))
		for _, t := range p.Tasks {
			titles = append(titles, t.Title)
		}
		return "paused:" + cardDigest(struct {
			Binding, Revision, Kind, Title, Cause, Will string
			Tasks                                       []string
			Actions                                     []Key
		}{p.Binding, p.Revision, p.Kind, p.Title, p.Cause, p.Will, titles, p.Actions})
	}
	return "screen:" + f.Screen + ":" + cardDigest(f.Keys)
}

func actionKeys(ks []Key) []string {
	out := make([]string, 0, len(ks))
	for _, k := range ks {
		out = append(out, k.Key)
	}
	return out
}

// ActionKeys are the keys the page may send for f's card: the card's
// buttons, and esc ("later") on a decision; with no card, the screen's
// buttons in f.Keys.
func ActionKeys(f Frame) []string {
	out := cardActionKeys(f)
	for _, key := range slices.Concat(f.Inbox.Open, f.Inbox.BesideOpen) {
		if key != "" {
			out = append(out, ChoiceToken("card/open", key))
		}
	}
	if f.Inbox.Inspecting {
		out = append(out, ChoiceToken("card/primary", ""))
	}
	return out
}

func cardActionKeys(f Frame) []string {
	switch {
	case f.Decision != nil:
		out := append(actionKeys(f.Decision.Actions), "esc", ChoiceToken("card/dismiss", ""))
		for _, c := range f.Decision.Choices {
			if !c.Local {
				out = append(out, ChoiceToken(c.ID, c.Value))
			}
		}
		if f.Paused != nil && f.Paused.Kind == "final_check" {
			out = append(out, ChoiceToken("pause/continue", ""))
		}
		return out
	case f.Paused != nil:
		out := actionKeys(f.Paused.Actions)
		for _, k := range f.Paused.Actions {
			if op := PauseOp(k.Key); op != "" {
				out = append(out, ChoiceToken(op, ""))
			}
		}
		return out
	}
	// With no card, the screen's own buttons the Board put in the key list
	// (retry the stuck task, stop all workers).
	return actionKeys(f.Keys)
}

// ChoiceToken is the token name of a decision card's typed choice.
func ChoiceToken(id, value string) string { return "choice:" + id + "/" + value }

// actToken is the token for action on card at epoch.
func (s *Server) actToken(card string, epoch uint64, action string) string {
	m := hmac.New(sha256.New, s.actKey)
	m.Write([]byte(card))
	m.Write([]byte{0})
	m.Write([]byte(strconv.FormatUint(epoch, 10)))
	m.Write([]byte{0})
	m.Write([]byte(action))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// mint is f's action section at epoch.
func (s *Server) mint(f Frame, epoch uint64) *Act {
	card := CardID(f)
	a := &Act{Card: card, Tokens: map[string]string{}, SayMax: SayMax}
	for _, k := range ActionKeys(f) {
		a.Tokens[k] = s.actToken(card, epoch, k)
	}
	if binding := FirstUseBinding(f); binding != "" {
		a.Tokens[FirstUseRecheck] = s.actToken(card, epoch, FirstUseRecheck+":"+binding)
	}
	a.Tokens[sayKey] = s.actToken(card, epoch, sayKey)
	return a
}

// originAllowed is the page's own origin, exactly.
func (s *Server) originAllowed(origin string) bool {
	return origin == "http://127.0.0.1:"+s.port || origin == "http://localhost:"+s.port
}

// actRequest is the body of POST /api/act.
type actRequest struct {
	Command

	Action          string `json:"action"` // "key" or "say"
	Card            string `json:"card"`
	Key             string `json:"key"`
	Text            string `json:"text"`
	Token           string `json:"token"`
	Confirmed       bool   `json:"confirmed"`
	FailureSequence uint64 `json:"commandFailureSequence"`
	// A decision card's typed choice ("decide").
	Choice       string `json:"choice"`
	Value        string `json:"value"`
	CardRevision string `json:"cardRevision"`
	PlanDigest   string `json:"planDigest"`
	Line         string `json:"line"`
	Reason       string `json:"reason"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func refuse(w http.ResponseWriter, status int, text string) {
	writeJSON(w, status, Result{Status: "refused", Text: text})
}

// ConfigureActionFailure publishes refusals that never reach the action sink.
func (s *Server) ConfigureActionFailure(update func(*app.CommandFailureUpdate) app.CommandFailureState) {
	s.actionFailure.Store(&update)
}

// refuseAction is for requests from the authenticated Board page. Report only
// server-provided reasons, without forwarding the rejected action to the sink.
func (s *Server) refuseAction(w http.ResponseWriter, q *http.Request, status int, reason string) {
	writeJSON(w, status, s.publishActionFailure(q, reason))
}

func (s *Server) publishActionFailure(q *http.Request, reason string) Result {
	result := Result{Status: "refused", Text: plain(reason, DetailChars)}
	if update := s.actionFailure.Load(); update != nil && s.authorized(q) {
		failure := (*update)(&app.CommandFailureUpdate{Text: reason})
		result.Text = plain(failure.Text, DetailChars)
		result.FailureSequence = failure.Sequence
		s.invalidateFrame()
	}
	return result
}

// serveCommandFailure accepts status only. Refusal messages are selected
// server-side, and neither action uses or spends a card token.
func (s *Server) serveCommandFailure(w http.ResponseWriter, q *http.Request, req actRequest) {
	if req.Action == "dismiss-command-failure" {
		if req.FailureSequence == 0 || !reflect.DeepEqual(req, actRequest{Action: req.Action, FailureSequence: req.FailureSequence}) {
			refuse(w, http.StatusBadRequest, "The dismissal could not be read.")
			return
		}
		if update := s.actionFailure.Load(); update != nil && s.authorized(q) {
			(*update)(&app.CommandFailureUpdate{DismissSequence: req.FailureSequence})
			s.invalidateFrame()
		}
		writeJSON(w, http.StatusOK, Result{Status: "done"})
		return
	}

	if reflect.DeepEqual(req, actRequest{Action: req.Action, Choice: req.Choice}) {
		switch req.Choice {
		case "stale-card":
			s.refuseAction(w, q, http.StatusConflict, "The card changed. Look it over and choose the action again.")
			return
		case "confirmation-too-soon":
			s.refuseAction(w, q, http.StatusConflict, "Press y, then Enter a moment later.")
			return
		case "missing-button":
			s.refuseAction(w, q, http.StatusConflict, "Refused: that button is not on the Board now.")
			return
		}
	}
	refuse(w, http.StatusBadRequest, "The refusal could not be read.")
}

// serveAct is POST /api/act, after the Host and bearer checks.
func (s *Server) serveAct(w http.ResponseWriter, q *http.Request) {
	// The page's own origin only; a POST without Origin is refused (every
	// browser sends it on a fetch POST).
	if !s.originAllowed(q.Header.Get("Origin")) {
		refuse(w, http.StatusForbidden, "Actions are taken only from the Board's own page.")
		return
	}
	if site := q.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		refuse(w, http.StatusForbidden, "Actions are taken only from the Board's own page.")
		return
	}
	if mt, _, err := mime.ParseMediaType(q.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		s.refuseAction(w, q, http.StatusUnsupportedMediaType, "Send the action as application/json.")
		return
	}
	var req actRequest
	var body bytes.Buffer
	dec := json.NewDecoder(io.TeeReader(http.MaxBytesReader(w, q.Body, maxActBody), &body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			s.refuseAction(w, q, http.StatusRequestEntityTooLarge, "The action is too large.")
			return
		}
		s.refuseAction(w, q, http.StatusBadRequest, "The action could not be read.")
		return
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		s.refuseAction(w, q, http.StatusBadRequest, "The action could not be read.")
		return
	}
	if req.Op == "settings/set" && req.Payload.Key == settingscatalog.ConsolePreferenceKey && !uniqueConsoleFields(json.NewDecoder(&body)) {
		s.refuseAction(w, q, http.StatusBadRequest, "Invalid Console request.")
		return
	}
	if req.Action == ackProjectNotice {
		s.serveProjectNotice(w, q, req)
		return
	}
	if req.Action == refreshLimitsAction {
		s.serveLimitsRefresh(w, q, req)
		return
	}
	if req.Action == "ack-crash-drops" {
		ids := strings.Split(req.Value, " ")
		for _, id := range ids {
			if !bugreport.ValidReportID(id) {
				refuse(w, http.StatusBadRequest, "Invalid report ID.")
				return
			}
		}
		dir, err := bugreport.Dir()
		if err != nil || crashsend.New(dir, "").AcknowledgeWeb(ids) != nil {
			refuse(w, http.StatusServiceUnavailable, "Could not acknowledge the delivery notice.")
			return
		}
		writeJSON(w, http.StatusOK, Result{Status: "ok"})
		return
	}
	if req.Action == "report-card-refusal" || req.Action == "dismiss-command-failure" {
		s.serveCommandFailure(w, q, req)
		return
	}
	if s.sink == nil {
		s.refuseAction(w, q, http.StatusForbidden, "This Board is read-only.")
		return
	}
	if req.Action == "cmd" {
		s.serveCommand(w, q, req)
		return
	}
	a := Action{Card: req.Card, Text: req.Text, Confirmed: req.Confirmed}
	name := req.Key
	switch req.Action {
	case FirstUseRecheck:
		if req != (actRequest{Action: FirstUseRecheck, Card: req.Card, Token: req.Token}) {
			s.refuseAction(w, q, http.StatusBadRequest, "Check again takes no arguments.")
			return
		}
		a.Kind, name = FirstUseRecheck, FirstUseRecheck
	case "key":
		s.refuseAction(w, q, http.StatusBadRequest, "Key actions are no longer supported. Refresh the page and use a named action.")
		return
	case "decide":
		a.Kind, a.Choice, a.Value, a.Revision, a.Digest, a.Line, a.Reason = "decide", req.Choice, req.Value, req.CardRevision, req.PlanDigest, req.Line, req.Reason
		name = ChoiceToken(req.Choice, req.Value)
		if utf8.RuneCountInString(req.Text) > 200 || utf8.RuneCountInString(req.Reason) > 2000 || len(req.Choice) > 64 || len(req.Value) > 64 || len(req.Line) > 1 {
			s.refuseAction(w, q, http.StatusRequestEntityTooLarge, "The choice is too large.")
			return
		}
	case "say":
		a.Kind, name = "say", sayKey
		if utf8.RuneCountInString(req.Text) > SayMax {
			s.refuseAction(w, q, http.StatusRequestEntityTooLarge, "The message is too long: at most "+strconv.Itoa(SayMax)+" characters.")
			return
		}
	default:
		s.refuseAction(w, q, http.StatusBadRequest, "Unknown action.")
		return
	}

	// One action at a time: the token is checked against the card the Board
	// shows now and spent before the action runs, so a replay or a second
	// tab acting on the same frame is refused.
	s.actMu.Lock()
	locked := true
	defer func() {
		if locked {
			s.actMu.Unlock()
		}
	}()
	if !s.authorized(q) {
		refuse(w, http.StatusUnauthorized, s.sessionRequired(w, q))
		return
	}
	if a.Kind == "decide" && a.Choice == "pause/continue" {
		if config := s.settings.Load(); config != nil && config.AuditContinue != nil {
			// Record the click even when the card or its token has gone stale.
			ctx, cancel := context.WithTimeout(s.ctx, actWait)
			err := config.AuditContinue(ctx)
			cancel()
			if err != nil {
				s.refuseAction(w, q, http.StatusServiceUnavailable, "Could not record Continue in the audit log. Try again.")
				return
			}
		}
	}
	f, epoch, err := s.currentFrame()
	if err != nil {
		s.refuseAction(w, q, http.StatusServiceUnavailable, "The Board frame could not be built.")
		return
	}
	act := s.mint(f, epoch)
	want, listed := act.Tokens[name]
	switch {
	case req.Card != act.Card:
		s.refuseAction(w, q, http.StatusConflict, "The Board changed since this page showed it; look again.")
		return
	case !listed:
		s.refuseAction(w, q, http.StatusConflict, "That button is not on the Board now; look again.")
		return
	case len(req.Token) != len(want) || !hmac.Equal([]byte(req.Token), []byte(want)):
		s.refuseAction(w, q, http.StatusConflict, "This action was already sent or the page is out of date; look again.")
		return
	}
	if a.Kind == FirstUseRecheck {
		a.Revision = FirstUseBinding(f)
	}
	s.spend()
	s.actMu.Unlock()
	locked = false
	ctx, cancel := context.WithTimeout(q.Context(), actWait)
	defer cancel()
	res := s.sink(ctx, a)
	s.invalidateFrame()
	if res.Status == "" {
		res.Status = "done"
	}
	status := http.StatusOK
	if res.Status == "stale" {
		status = http.StatusConflict
	}
	writeJSON(w, status, res)
}

// spend makes every token minted so far stale and drops the cached frame,
// so the next frame (and the event stream) carries new ones.
func (s *Server) spend() {
	s.frameMu.Lock()
	s.epoch++
	s.frameRev++
	s.lastBody = nil
	s.frameMu.Unlock()
}

// PauseOp names the action offered by a paused card control.
func PauseOp(key string) string {
	switch key {
	case "1", "2", "3", "4":
		return "pause/check-" + key
	case "y", "⏎":
		return "pause/continue"
	case "w":
		return "pause/wait"
	case "d":
		return "pause/details"
	case "n":
		return "pause/accept-na"
	case "b":
		return "pause/keep"
	case "t":
		return "pause/change"
	case "k":
		return "pause/drop-task"
	case "x":
		return "pause/stop"
	}
	return ""
}
