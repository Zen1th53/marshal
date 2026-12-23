package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

// OwnerQuestionSource binds a question to the host's authenticated receiver.
type OwnerQuestionSource struct{ Launch, Owner, Provider, Session string }

// OwnerAnswerQueued is a saved answer that has not crossed the provider boundary.
const OwnerAnswerQueued = "queued"

// IsQueued reports whether the receipt still awaits a delivery attempt.
func (r *OwnerAnswerReceipt) IsQueued() bool {
	return r != nil && r.DeliveryState == OwnerAnswerQueued
}

type OwnerQuestionStatus string

const (
	OwnerQuestionStatusOpen       OwnerQuestionStatus = "open"
	OwnerQuestionStatusAnswered   OwnerQuestionStatus = "answered"
	OwnerQuestionStatusSuperseded OwnerQuestionStatus = "superseded"
)

const (
	markerOwnerQuestionRecordPrefix    = "card:ask:record:"
	markerOwnerQuestionCurrentKey      = "card:ask:current"
	markerOwnerQuestionLegacyPrefix    = "card:ask:legacy:"
	markerOwnerQuestionAdmissionPrefix = "card:ask:admission:"
)

// OwnerQuestionChoice is one answer the owner can pick: Key is "enter" for the first
// (recommended) choice, otherwise one lowercase ASCII letter.
type OwnerQuestionChoice struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// OwnerAnswerReceipt records the journaled and admitted answer delivery for an
// ask so replays by ID return the original receipt without re-delivering.
type OwnerAnswerReceipt struct {
	ReceiptID     string     `json:"receiptId"`
	Action        string     `json:"action"`
	ChoiceIndex   int        `json:"choiceIndex"`
	Label         string     `json:"label"`
	Actor         string     `json:"actor"`
	Receiver      string     `json:"receiver"`
	JournaledAt   time.Time  `json:"journaledAt"`
	AdmittedAt    *time.Time `json:"admittedAt,omitempty"`
	DeliveryState string     `json:"deliveryState"` // "queued", "journaled", "admitted", "failed"
}

// OwnerQuestion is the durable representation of one ask question and its answer
// receipt.
type OwnerQuestion struct {
	Source         OwnerQuestionSource   `json:"source,omitzero"`
	Project        string                `json:"project"`
	ID             string                `json:"id"`
	Launch         string                `json:"launch"`
	Revision       int64                 `json:"revision"`
	Status         OwnerQuestionStatus   `json:"status"`
	Question       string                `json:"question"`
	Choices        []OwnerQuestionChoice `json:"choices"`
	Digest         string                `json:"digest"`
	OpenedAt       time.Time             `json:"openedAt"`
	AnsweredAt     *time.Time            `json:"answeredAt,omitempty"`
	RequestReceipt *OwnerAnswerReceipt   `json:"requestReceipt,omitempty"`
	// AskedSession is the provider session that asked, "" when it was not known.
	// Source changes when a later start of the conversation takes the question
	// over; Launch stays the one that asked.
	AskedSession string `json:"askedSession,omitempty"`
	// InTurn is a question of the provider itself. Its turn may wait for the
	// answer, so the answer never waits for the end of the turn.
	InTurn bool `json:"inTurn,omitempty"`
}

type ownerQuestionPointer struct {
	Project  string `json:"project"`
	ID       string `json:"id"`
	Launch   string `json:"launch"`
	Revision int64  `json:"revision"`
}

// OwnerAnswerBinding carries the exact identity, launch, revision and actor
// required to answer an ask card.
type OwnerAnswerBinding struct {
	Project  string
	ID       string
	Launch   string
	Revision int64
	Actor    string
	Choice   int
	Key      string
}

// OwnerAnswerResult describes the bound owner action and its durable receipt.
type OwnerAnswerResult struct {
	Status  string // "queued", "answered", "replayed", "refused", "stale"
	Record  OwnerQuestion
	Receipt *OwnerAnswerReceipt
	Err     error
}

// OwnerQuestion reads a value copy from the canonical journal. A question with
// no source is a legacy card and remains with its original composition.
func (h *ExecutionHost) OwnerQuestion(ctx context.Context, id string) (OwnerQuestion, error) {
	raw, found, err := h.runtime.store.MarshalProposalMarker(ctx, h.runtime.ProjectID(), markerOwnerQuestionRecordPrefix+id)
	if err != nil {
		return OwnerQuestion{}, err
	}
	if !found {
		return OwnerQuestion{}, model.ErrNotFound
	}
	var rec OwnerQuestion
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return rec, err
	}
	if rec.Project != h.runtime.ProjectID() || rec.ID != id {
		return rec, model.ErrConflict
	}
	return rec, nil
}

func (h *ExecutionHost) CurrentOwnerQuestion(ctx context.Context) (OwnerQuestion, error) {
	raw, found, err := h.runtime.store.MarshalProposalMarker(ctx, h.runtime.ProjectID(), markerOwnerQuestionCurrentKey)
	if err != nil {
		return OwnerQuestion{}, err
	}
	if !found {
		return OwnerQuestion{}, model.ErrNotFound
	}
	var ptr ownerQuestionPointer
	if err := json.Unmarshal([]byte(raw), &ptr); err != nil {
		return OwnerQuestion{}, err
	}
	rec, err := h.OwnerQuestion(ctx, ptr.ID)
	if err == nil && (rec.Source.Launch == "" || rec.Status != OwnerQuestionStatusOpen || rec.Launch != ptr.Launch || rec.Revision != ptr.Revision) {
		err = model.ErrNotFound
	}
	return rec, err
}

func (h *ExecutionHost) saveOwnerQuestion(ctx context.Context, rec OwnerQuestion) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return h.runtime.store.RecordMarshalProposalMarker(ctx, h.runtime.ProjectID(), markerOwnerQuestionRecordPrefix+rec.ID, string(raw), string(rec.Status))
}

// lockOwnerQuestion serializes card changes and delivery admission while allowing
// disconnected callers to stop waiting for an in-flight provider delivery.
func (h *ExecutionHost) lockOwnerQuestion(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case h.ownerQuestionSlot <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-h.ownerQuestionSlot
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *ExecutionHost) unlockOwnerQuestion() { <-h.ownerQuestionSlot }

// openOwnerQuestion runs only after the authenticated proposal is admitted.
func (h *ExecutionHost) openOwnerQuestion(ctx context.Context, source OwnerQuestionSource, id, question string, choices []OwnerQuestionChoice) error {
	return h.openQuestion(ctx, source, id, question, choices, false)
}

func (h *ExecutionHost) openQuestion(ctx context.Context, source OwnerQuestionSource, id, question string, choices []OwnerQuestionChoice, inTurn bool) error {
	if source.Launch == "" || source.Owner == "" || source.Provider == "" || id == "" {
		return model.ErrInvalid
	}
	if err := h.lockOwnerQuestion(ctx); err != nil {
		return err
	}
	defer h.unlockOwnerQuestion()
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return os.ErrClosed
	}
	existing, loadErr := h.OwnerQuestion(ctx, id)
	if loadErr == nil {
		if existing.Source != source {
			return model.ErrConflict
		}
		if existing.Status != OwnerQuestionStatusOpen {
			return nil
		}
	} else if !errors.Is(loadErr, model.ErrNotFound) {
		return loadErr
	}
	raw, found, err := h.runtime.store.MarshalProposalMarker(ctx, h.runtime.ProjectID(), markerOwnerQuestionCurrentKey)
	if err != nil {
		return err
	}
	var ptr ownerQuestionPointer
	if found {
		if err := json.Unmarshal([]byte(raw), &ptr); err != nil {
			return err
		}
	}
	if loadErr == nil && ptr.Revision > existing.Revision {
		return model.ErrConflict
	}
	if ptr.ID != "" && ptr.ID != id {
		previous, err := h.OwnerQuestion(ctx, ptr.ID)
		if err != nil {
			return err
		}
		if previous.Status == OwnerQuestionStatusOpen && !previous.RequestReceipt.IsQueued() {
			previous.Status = OwnerQuestionStatusSuperseded
			if err := h.saveOwnerQuestion(ctx, previous); err != nil {
				return err
			}
		}
	}
	var digest strings.Builder
	digest.WriteString(strings.Join(strings.Fields(question), " "))
	for _, c := range choices {
		digest.WriteByte(0)
		digest.WriteString(c.Key + "=" + strings.TrimSpace(c.Label))
	}
	sum := sha256.Sum256([]byte(digest.String()))
	rec := OwnerQuestion{Source: source, Project: h.runtime.ProjectID(), ID: id, Launch: source.Launch, Revision: ptr.Revision + 1, Status: OwnerQuestionStatusOpen, Question: strings.TrimSpace(question), Choices: choices, Digest: hex.EncodeToString(sum[:]), OpenedAt: time.Now().UTC(), InTurn: inTurn}
	// The launch may not have known its session yet: the first turn makes it.
	if rec.AskedSession = source.Session; rec.AskedSession == "" {
		rec.AskedSession, _ = h.Brokers().BrokerTransportSession(source.Launch, source.Owner, source.Provider)
	}
	if loadErr == nil {
		rec = existing
	}
	if err := h.saveOwnerQuestion(ctx, rec); err != nil {
		return err
	}
	ptr = ownerQuestionPointer{Project: rec.Project, ID: rec.ID, Launch: rec.Launch, Revision: rec.Revision}
	data, err := json.Marshal(ptr)
	if err != nil {
		return err
	}
	if err := h.runtime.store.RecordMarshalProposalMarker(ctx, rec.Project, markerOwnerQuestionCurrentKey, string(data), "current"); err != nil {
		return err
	}
	h.hub.Publish("owner-question", rec.Revision)
	return nil
}

// AnswerOwnerQuestion validates the exact card and owner authority, journals
// before sending, and never resends an uncertain delivery. The host receiver
// remains available when all terminal clients have detached.
func (h *ExecutionHost) AnswerOwnerQuestion(ctx context.Context, req OwnerAnswerBinding) OwnerAnswerResult {
	fail := func(status string, rec OwnerQuestion, err error) OwnerAnswerResult {
		return OwnerAnswerResult{Status: status, Record: rec, Receipt: rec.RequestReceipt, Err: err}
	}
	principal, ok := auth.LocalFromContext(ctx)
	if !ok || ctx.Value(localControlKey{}) != h.runtime || principal.ProjectID() != h.runtime.ProjectIdentity() || !authorizedOwnerAnswerActor(req.Actor) {
		return fail("refused", OwnerQuestion{}, authz.ErrDenied)
	}
	if err := h.lockOwnerQuestion(ctx); err != nil {
		return fail("refused", OwnerQuestion{}, err)
	}
	defer h.unlockOwnerQuestion()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return fail("refused", OwnerQuestion{}, os.ErrClosed)
	}
	// The admitted action belongs to the host once it has the question slot.
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	h.ownerQuestionCancel = cancel
	h.wg.Add(1)
	h.mu.Unlock()
	defer func() { cancel(); h.mu.Lock(); h.ownerQuestionCancel = nil; h.mu.Unlock(); h.wg.Done() }()
	if err := ctx.Err(); err != nil {
		return fail("refused", OwnerQuestion{}, err)
	}
	rec, err := h.OwnerQuestion(ctx, req.ID)
	if err != nil {
		return fail("stale", rec, err)
	}
	if req.Project != rec.Project || req.Launch != rec.Launch || req.Revision != rec.Revision || req.Revision <= 0 || rec.Source.Launch == "" {
		return fail("stale", rec, model.ErrConflict)
	}
	choice := req.Choice
	if req.Key != "" {
		choice = -1
		for i, c := range rec.Choices {
			if c.Key == req.Key {
				choice = i
				break
			}
		}
	}
	if choice < 0 || choice >= len(rec.Choices) {
		return fail("refused", rec, model.ErrInvalid)
	}
	if rec.Status == OwnerQuestionStatusSuperseded {
		return fail("stale", rec, model.ErrConflict)
	}
	if receipt := rec.RequestReceipt; receipt != nil {
		if receipt.ChoiceIndex != choice || receipt.Actor != req.Actor {
			return fail("stale", rec, model.ErrConflict)
		}
		if rec.Status == OwnerQuestionStatusAnswered {
			if err := h.recordOwnerAnswerDigest(ctx, rec); err != nil {
				return fail("refused", rec, err)
			}
			return OwnerAnswerResult{Status: "replayed", Record: rec, Receipt: receipt}
		}
		if receipt.DeliveryState == OwnerAnswerQueued {
			return fail("replayed", rec, nil)
		}
		if receipt.DeliveryState == "journaled" {
			raw, found, err := h.runtime.store.MarshalProposalMarker(ctx, rec.Project, markerOwnerQuestionAdmissionPrefix+receipt.ReceiptID)
			if err != nil {
				return fail("refused", rec, err)
			}
			var admitted OwnerAnswerReceipt
			if found && json.Unmarshal([]byte(raw), &admitted) == nil && admitted.ReceiptID == receipt.ReceiptID && admitted.Actor == receipt.Actor && admitted.ChoiceIndex == choice && admitted.DeliveryState == "admitted" {
				rec.RequestReceipt = &admitted
				rec.AnsweredAt = admitted.AdmittedAt
				rec.Status = OwnerQuestionStatusAnswered
				if err := h.saveOwnerQuestion(ctx, rec); err != nil {
					return fail("refused", rec, err)
				}
				if err := h.recordOwnerAnswerDigest(ctx, rec); err != nil {
					return fail("refused", rec, err)
				}
				return OwnerAnswerResult{Status: "replayed", Record: rec, Receipt: rec.RequestReceipt}
			}
			return fail("refused", rec, errors.New("answer delivery awaits acknowledgement; it will not be sent twice"))
		}
	}
	current, err := h.CurrentOwnerQuestion(ctx)
	if err != nil || current.ID != rec.ID {
		return fail("stale", rec, errors.Join(model.ErrConflict, err))
	}
	source := rec.Source
	session, live := h.Brokers().BrokerTransportSession(source.Launch, source.Owner, source.Provider)
	live = live && (source.Session == "" || session == source.Session)
	h.mu.Lock()
	canOpen := h.chatOpener != nil
	h.mu.Unlock()
	if !live && !canOpen {
		return fail("stale", rec, model.ErrNotFound)
	}
	c := rec.Choices[choice]
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%s", rec.ID, rec.Launch, rec.Revision, choice, req.Actor)))
	receipt := &OwnerAnswerReceipt{ReceiptID: "ask-rcpt-" + hex.EncodeToString(sum[:12]), Action: c.Key, ChoiceIndex: choice, Label: c.Label, Actor: req.Actor, Receiver: "native-chat:" + source.Provider, JournaledAt: time.Now().UTC(), DeliveryState: OwnerAnswerQueued}
	rec.RequestReceipt = receipt
	if err := h.saveOwnerQuestion(ctx, rec); err != nil {
		return fail("refused", rec, err)
	}
	if !live {
		// The conversation that asked is not open, for example after a
		// restart. The saved answer goes to it as soon as it is.
		h.hub.Publish("owner-question", rec.Revision)
		h.openChatForOwnerAnswer(rec)
		return OwnerAnswerResult{Status: OwnerAnswerQueued, Record: rec, Receipt: receipt}
	}
	result := h.deliverOwnerAnswer(ctx, rec)
	if result.Status == OwnerAnswerQueued {
		h.hub.Publish("owner-question", rec.Revision)
		h.startQueuedOwnerAnswer(rec)
	}
	return result
}

// startQueuedOwnerAnswer waits independently of the submitting client and of
// newer questions. Each receipt has its own worker, serialized with owner actions.
func (h *ExecutionHost) startQueuedOwnerAnswer(saved OwnerQuestion) {
	id := saved.RequestReceipt.ReceiptID
	h.mu.Lock()
	if h.closed || h.queuedOwnerAnswerCancels[id] != nil {
		h.mu.Unlock()
		return
	}
	if h.queuedOwnerAnswerCancels == nil {
		h.queuedOwnerAnswerCancels = make(map[string]context.CancelFunc)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.queuedOwnerAnswerCancels[id] = cancel
	h.wg.Add(1)
	h.mu.Unlock()
	go func() {
		defer h.wg.Done()
		defer func() {
			cancel()
			h.mu.Lock()
			delete(h.queuedOwnerAnswerCancels, id)
			h.mu.Unlock()
		}()
		tick := time.NewTicker(700 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if err := h.lockOwnerQuestion(ctx); err != nil {
				return
			}
			rec, err := h.OwnerQuestion(ctx, saved.ID)
			if err != nil && !errors.Is(err, model.ErrNotFound) {
				h.unlockOwnerQuestion()
				continue
			}
			if err != nil || rec.Status != OwnerQuestionStatusOpen || rec.Revision != saved.Revision ||
				!rec.RequestReceipt.IsQueued() || rec.RequestReceipt.ReceiptID != id {
				h.unlockOwnerQuestion()
				return
			}
			result := h.deliverOwnerAnswer(ctx, rec)
			h.unlockOwnerQuestion()
			// Without an open conversation the answer waits for the next one.
			if result.Status != OwnerAnswerQueued && !result.Receipt.IsQueued() {
				return
			}
		}
	}()
}

func (h *ExecutionHost) deliverOwnerAnswer(ctx context.Context, rec OwnerQuestion) OwnerAnswerResult {
	receipt := rec.RequestReceipt
	fail := func(err error) OwnerAnswerResult {
		return OwnerAnswerResult{Status: "refused", Record: rec, Receipt: receipt, Err: err}
	}
	source := rec.Source
	if session, live := h.Brokers().BrokerTransportSession(source.Launch, source.Owner, source.Provider); !live || (source.Session != "" && session != source.Session) {
		return fail(model.ErrNotFound)
	}
	queued := OwnerAnswerResult{Status: OwnerAnswerQueued, Record: rec, Receipt: receipt}
	if !rec.InTurn && h.Brokers().brokerTurnInFlight(source.Launch) {
		return queued
	}
	receipt.DeliveryState = "journaled"
	if err := h.saveOwnerQuestion(ctx, rec); err != nil {
		return fail(err)
	}
	var err error
	if rec.InTurn {
		err = h.answerProvider(ctx, rec)
	} else {
		err = h.Brokers().DeliverBrokerTurn(ctx, source.Launch, source.Owner, source.Provider, source.Session, chattransport.Turn{ID: receipt.ReceiptID, Text: h.ownerAnswerText(rec), Owner: true})
	}
	if errors.Is(err, chattransport.ErrTurnBusy) {
		receipt.DeliveryState = OwnerAnswerQueued
		if err := h.saveOwnerQuestion(context.WithoutCancel(ctx), rec); err != nil {
			return fail(err)
		}
		return queued
	}
	if err != nil {
		switch {
		case errors.Is(err, errQuestionOver):
			rec.Status = OwnerQuestionStatusSuperseded
			err = errors.Join(err, h.saveOwnerQuestion(context.WithoutCancel(ctx), rec))
		case errors.Is(err, chattransport.ErrRefused):
			// Nothing was sent, so the question can be answered again.
			rec.RequestReceipt, receipt = nil, nil
			err = errors.Join(err, h.saveOwnerQuestion(context.WithoutCancel(ctx), rec))
		}
		h.hub.Publish("owner-question", rec.Revision)
		return fail(err)
	}
	now := time.Now().UTC()
	receipt.AdmittedAt, receipt.DeliveryState = &now, "admitted"
	raw, err := json.Marshal(receipt)
	if err != nil {
		return fail(err)
	}
	// Retain acknowledgement separately so an interrupted final record write
	// can be reconciled without sending the answer a second time.
	durable := context.WithoutCancel(ctx)
	if err := h.runtime.store.RecordMarshalProposalMarker(durable, rec.Project, markerOwnerQuestionAdmissionPrefix+receipt.ReceiptID, string(raw), "admitted"); err != nil {
		return fail(err)
	}
	rec.Status, rec.AnsweredAt = OwnerQuestionStatusAnswered, &now
	if err := h.saveOwnerQuestion(durable, rec); err != nil {
		return fail(err)
	}
	if err := h.recordOwnerAnswerDigest(durable, rec); err != nil {
		return fail(err)
	}
	h.hub.Publish("owner-question", rec.Revision)
	return OwnerAnswerResult{Status: "answered", Record: rec, Receipt: receipt}
}

// ownerAnswerText is the chosen label. A conversation that may not remember the
// question gets it too.
func (h *ExecutionHost) ownerAnswerText(rec OwnerQuestion) string {
	label := rec.RequestReceipt.Label
	if rec.Source.Launch == rec.Launch {
		return label
	}
	if session, live := h.Brokers().BrokerTransportSession(rec.Source.Launch, rec.Source.Owner, rec.Source.Provider); live && session != "" && session == rec.AskedSession {
		return label
	}
	return "You asked earlier: " + rec.Question + "\nMy answer: " + label
}

// background runs work that ends with the host.
func (h *ExecutionHost) background(work func(context.Context)) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	id := "background-" + uuid.NewString()
	ctx, cancel := context.WithCancel(context.Background())
	if h.queuedOwnerAnswerCancels == nil {
		h.queuedOwnerAnswerCancels = make(map[string]context.CancelFunc)
	}
	h.queuedOwnerAnswerCancels[id] = cancel
	h.wg.Add(1)
	h.mu.Unlock()
	go func() {
		defer h.wg.Done()
		defer func() {
			cancel()
			h.mu.Lock()
			delete(h.queuedOwnerAnswerCancels, id)
			h.mu.Unlock()
		}()
		work(ctx)
	}()
}

// openChatForOwnerAnswer opens the conversation that was open last. When that
// fails the answer was not sent, so the question can be answered again.
func (h *ExecutionHost) openChatForOwnerAnswer(saved OwnerQuestion) {
	h.mu.Lock()
	open := h.chatOpener
	h.mu.Unlock()
	h.background(func(ctx context.Context) {
		if _, err := open(ctx, "", true); err == nil || ctx.Err() != nil {
			return
		}
		if h.lockOwnerQuestion(ctx) != nil {
			return
		}
		defer h.unlockOwnerQuestion()
		rec, err := h.OwnerQuestion(ctx, saved.ID)
		if err != nil || rec.Source != saved.Source || !rec.RequestReceipt.IsQueued() {
			return
		}
		rec.RequestReceipt = nil
		if h.saveOwnerQuestion(ctx, rec) == nil {
			h.hub.Publish("owner-question", rec.Revision)
		}
	})
}

// AdoptOwnerQuestion makes the conversation that was just started the receiver
// of the question that is still open. The question keeps its identity, so every
// card that shows it stays valid. An answer that never left the host is sent
// now; one that may have arrived is not sent again, and the owner is asked anew.
func (h *ExecutionHost) AdoptOwnerQuestion(launch, owner, provider string) {
	h.background(func(ctx context.Context) {
		if h.lockOwnerQuestion(ctx) != nil {
			return
		}
		defer h.unlockOwnerQuestion()
		rec, err := h.CurrentOwnerQuestion(ctx)
		if err != nil || rec.Source.Launch == launch {
			return
		}
		if _, live := h.Brokers().BrokerTransportSession(launch, owner, provider); !live {
			return
		}
		if rec.AskedSession == "" {
			rec.AskedSession = rec.Source.Session
		}
		rec.Source = OwnerQuestionSource{Launch: launch, Owner: owner, Provider: provider}
		answered := false
		if receipt := rec.RequestReceipt; receipt != nil && !receipt.IsQueued() {
			raw, found, err := h.runtime.store.MarshalProposalMarker(ctx, rec.Project, markerOwnerQuestionAdmissionPrefix+receipt.ReceiptID)
			if err != nil {
				return
			}
			var admitted OwnerAnswerReceipt
			if answered = found && json.Unmarshal([]byte(raw), &admitted) == nil && admitted.ReceiptID == receipt.ReceiptID && admitted.DeliveryState == "admitted"; answered {
				rec.RequestReceipt, rec.AnsweredAt, rec.Status = &admitted, admitted.AdmittedAt, OwnerQuestionStatusAnswered
			} else {
				rec.RequestReceipt = nil
			}
		}
		if h.saveOwnerQuestion(ctx, rec) != nil {
			return
		}
		if answered {
			_ = h.recordOwnerAnswerDigest(ctx, rec)
		}
		h.hub.Publish("owner-question", rec.Revision)
		if rec.RequestReceipt.IsQueued() {
			h.startQueuedOwnerAnswer(rec)
		}
	})
}

func authorizedOwnerAnswerActor(actor string) bool {
	a := strings.ToLower(strings.TrimSpace(actor))
	if a == "owner" || a == "operator" {
		return true
	}
	if strings.HasPrefix(a, "owner:") || strings.HasPrefix(a, "operator:") {
		return strings.TrimSpace(a[strings.IndexByte(a, ':')+1:]) != ""
	}
	return false
}

var errAskChoices = errors.New("invalid ask choices")

// ParseOwnerQuestionChoices reads the proposal's choices array: 2 to 4 objects with
// exactly the string keys "key" and "label". The first key is "enter"; every
// other key is one lowercase ASCII letter, unique and not "q". Each label is
// trimmed non-empty, at most 40 bytes, and unique across the choices.
func ParseOwnerQuestionChoices(s string) ([]OwnerQuestionChoice, error) {
	// Each refusal names the field and the rule it broke, so the Marshal
	// can send the question again corrected instead of guessing.
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{errAskChoices}, args...)...)
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	var raw []struct {
		Key   string `json:"key"`
		Label string `json:"label"`
	}
	if err := dec.Decode(&raw); err != nil {
		return nil, bad("choices must be a JSON array of objects with only \"key\" and \"label\"")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, bad("choices must hold one JSON array and nothing after it")
	}
	if len(raw) < 2 || len(raw) > 4 {
		return nil, bad("choices has %d entries; it needs 2 to 4", len(raw))
	}
	keys := map[string]bool{}
	labels := map[string]bool{}
	out := make([]OwnerQuestionChoice, 0, len(raw))
	for i, c := range raw {
		if i == 0 {
			if c.Key != "enter" {
				return nil, bad("choice 1 key is %q; the first choice (your recommendation) has key \"enter\"", c.Key)
			}
		} else {
			if len(c.Key) != 1 || c.Key[0] < 'a' || c.Key[0] > 'z' || c.Key == "q" {
				return nil, bad("choice %d key is %q; it must be one lowercase letter other than q", i+1, c.Key)
			}
		}
		if keys[c.Key] {
			return nil, bad("choice %d key %q is used twice", i+1, c.Key)
		}
		keys[c.Key] = true
		if strings.TrimSpace(c.Label) == "" {
			return nil, bad("choice %d label is empty", i+1)
		}
		if len(c.Label) > OwnerQuestionLabelMax {
			return nil, bad("choice %d label %q is %d bytes; the limit is %d", i+1, c.Label, len(c.Label), OwnerQuestionLabelMax)
		}
		if labels[c.Label] {
			return nil, bad("choice %d label %q is used twice", i+1, c.Label)
		}
		labels[c.Label] = true
		out = append(out, OwnerQuestionChoice{Key: c.Key, Label: c.Label})
	}
	return out, nil
}

// OwnerQuestionLabelMax is the longest choice label, in bytes: it fits the
// Board's ask card on one row.
const OwnerQuestionLabelMax = 40

// SupersedeOwnerQuestion closes only the exact current hosted card. Replacing a
// card cannot retract a queued answer or one already admitted by its receiver.
func (h *ExecutionHost) SupersedeOwnerQuestion(ctx context.Context, req OwnerAnswerBinding) error {
	principal, ok := auth.LocalFromContext(ctx)
	if !ok || ctx.Value(localControlKey{}) != h.runtime || principal.ProjectID() != h.runtime.ProjectIdentity() {
		return authz.ErrDenied
	}
	if err := h.lockOwnerQuestion(ctx); err != nil {
		return err
	}
	defer h.unlockOwnerQuestion()
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return os.ErrClosed
	}
	rec, err := h.CurrentOwnerQuestion(ctx)
	if err != nil {
		return err
	}
	if req.Project != rec.Project || req.ID != rec.ID || req.Launch != rec.Launch || req.Revision != rec.Revision {
		return model.ErrConflict
	}
	if rec.RequestReceipt.IsQueued() {
		return nil
	}
	rec.Status = OwnerQuestionStatusSuperseded
	if err := h.saveOwnerQuestion(ctx, rec); err != nil {
		return err
	}
	h.hub.Publish("owner-question", rec.Revision)
	return nil
}

func (h *ExecutionHost) recordOwnerAnswerDigest(ctx context.Context, rec OwnerQuestion) error {
	return h.runtime.store.RecordMarshalProposalMarker(ctx, rec.Project, "card:ask-answered:"+rec.Digest, "", "answered")
}
