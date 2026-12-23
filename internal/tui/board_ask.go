package tui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// Ask cards: a question the Marshal asks the owner, with one key or one
// click per answer. Each ask is persisted durably with its project, ID,
// launch, revision and lifecycle status (open, answered or superseded).
// Answers require the exact current ID, launch, revision and an authorized
// owner actor. Answers are journaled before delivery, marked answered only
// after the assigned receiver durably admits them, replay idempotently by ID
// for the same action, and refuse different actions on stale or superseded
// cards.

// askStatus is the persisted lifecycle status of an ask record.
type askStatus = app.OwnerQuestionStatus

const (
	askStatusOpen            askStatus = "open"
	askStatusAnswered        askStatus = "answered"
	askStatusSuperseded      askStatus = "superseded"
	markerAskRecordPrefix              = "card:ask:record:"
	markerAskCurrentKey                = "card:ask:current"
	markerAskLegacyPrefix              = "card:ask:legacy:"
	markerAskAdmissionPrefix           = "card:ask:admission:"
)

type askChoice = app.OwnerQuestionChoice
type askRequestReceipt = app.OwnerAnswerReceipt
type askRecord = app.OwnerQuestion
type askCurrentPointer struct {
	Project  string `json:"project"`
	ID       string `json:"id"`
	Launch   string `json:"launch"`
	Revision int64  `json:"revision"`
}
type askAnswerBinding = app.OwnerAnswerBinding
type askAnswerResult = app.OwnerAnswerResult

// askLedgerState holds per-workspace durable ask state and delivery seams.
type askLedgerState struct {
	answerMu       sync.Mutex
	mu             sync.Mutex
	rev            int64
	currentID      string
	records        map[string]*askRecord
	legacyAdopted  map[string]string
	loaded         bool
	deliverHook    func(ctx context.Context, rec askRecord, label string) error
	launchOverride string
}

// askCard is the question the Marshal is waiting on, with its choices.
type askCard struct {
	Project        string
	ID             string
	Launch         string
	Revision       int64
	Status         askStatus
	Question       string
	Choices        []askChoice
	At             time.Time
	AnsweredAt     *time.Time
	RequestReceipt *askRequestReceipt
	// digest identifies this question and its choices so an already-answered
	// ask proposal is not shown again after a control-centre restart.
	digest string
	// guard is the changed-files alert this question decides, nil when it
	// is about something else (askAboutGuard): answering one resolves or
	// updates the other.
	guard *guardAlert
}

// Earlier versions typed an answer into the chat's own window. Their records
// name that receiver, and "pasted" is an answer typed there that was never
// seen sent.
const (
	oldAskAnswerPasted   = "pasted"
	oldAskReceiverPrefix = "tmux-chat:"
)

const askAnswerWaiting = "Answer saved. Waiting for delivery to the Marshal chat."

func (c *askCard) answerPending() bool {
	return c != nil && askReceiptPending(c.RequestReceipt)
}

func askReceiptPending(r *askRequestReceipt) bool {
	return r.IsQueued()
}

// settleOldAskReceipt gives an answer an earlier version left open a state
// that is still true: a pasted one may have arrived and is never sent again,
// a queued one was never typed and its window is gone.
func settleOldAskReceipt(rec *askRecord) {
	r := rec.RequestReceipt
	if r == nil {
		return
	}
	switch {
	case r.DeliveryState == oldAskAnswerPasted:
		r.DeliveryState = "journaled"
	case r.IsQueued() && strings.HasPrefix(r.Receiver, oldAskReceiverPrefix):
		r.DeliveryState = "failed"
	}
}

func (w *Workspace) askLedger() *askLedgerState {
	w.permissions.mu.Lock()
	defer w.permissions.mu.Unlock()
	if w.permissions.askLedger == nil {
		w.permissions.askLedger = &askLedgerState{
			records:       map[string]*askRecord{},
			legacyAdopted: map[string]string{},
		}
	}
	return w.permissions.askLedger
}

func (w *Workspace) askProjectID() string {
	if w.projectID != "" {
		return w.projectID
	}
	return w.providerRoot()
}

func (w *Workspace) currentAskLaunchID(p marshalProposal) string {
	ledger := w.askLedger()
	ledger.mu.Lock()
	override := ledger.launchOverride
	ledger.mu.Unlock()
	if override != "" {
		return override
	}
	w.chat.mu.Lock()
	tr := w.chat.tr
	chatProvider := w.chat.provider
	chatLaunch := w.chat.launch
	w.chat.mu.Unlock()
	if tr != nil {
		sid := chatLaunch
		if sid == "" {
			sid = strings.TrimSpace(tr.SessionID())
		}
		if sid == "" {
			sid = "active"
		}
		if chatProvider == "" {
			chatProvider = "native"
		}
		return "native:" + canonicalNeutralProvider(chatProvider) + ":" + sid
	}
	if p.sourceSession != "" {
		return "session:" + p.sourceSession
	}
	return "workspace:" + w.workspaceInstanceID()
}

func cloneAskRecord(rec *askRecord) askRecord {
	if rec == nil {
		return askRecord{}
	}
	cp := *rec
	cp.Choices = append([]askChoice(nil), rec.Choices...)
	if rec.AnsweredAt != nil {
		t := *rec.AnsweredAt
		cp.AnsweredAt = &t
	}
	if rec.RequestReceipt != nil {
		r := *rec.RequestReceipt
		if r.AdmittedAt != nil {
			t := *r.AdmittedAt
			r.AdmittedAt = &t
		}
		cp.RequestReceipt = &r
	}
	return cp
}

func (w *Workspace) persistAskRecordLocked(rec *askRecord) error {
	if rec == nil || w.store == nil || w.projectID == "" {
		return nil
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return w.store.RecordMarshalProposalMarker(context.Background(), w.projectID, markerAskRecordPrefix+rec.ID, string(data), string(rec.Status))
}

func (w *Workspace) persistAskCurrentLocked(ptr askCurrentPointer) error {
	if w.store == nil || w.projectID == "" {
		return nil
	}
	data, err := json.Marshal(ptr)
	if err != nil {
		return err
	}
	return w.store.RecordMarshalProposalMarker(context.Background(), w.projectID, markerAskCurrentKey, string(data), "current")
}

func (w *Workspace) loadAskRecordFromStore(id string) (*askRecord, bool) {
	if id == "" || w.store == nil || w.projectID == "" {
		return nil, false
	}
	raw, ok, err := w.store.MarshalProposalMarker(context.Background(), w.projectID, markerAskRecordPrefix+id)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return nil, false
	}
	var rec askRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return nil, false
	}
	settleOldAskReceipt(&rec)
	return &rec, true
}

func (w *Workspace) ensureAskLedgerLoadedLocked(ledger *askLedgerState) {
	if ledger.loaded {
		return
	}
	ledger.loaded = true
	if w.store == nil || w.projectID == "" {
		return
	}
	raw, ok, err := w.store.MarshalProposalMarker(context.Background(), w.projectID, markerAskCurrentKey)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return
	}
	var ptr askCurrentPointer
	if json.Unmarshal([]byte(raw), &ptr) != nil {
		return
	}
	if ptr.Revision > ledger.rev {
		ledger.rev = ptr.Revision
	}
	if ptr.ID != "" {
		if rec, found := w.loadAskRecordFromStore(ptr.ID); found {
			ledger.records[rec.ID] = rec
			if rec.Revision > ledger.rev {
				ledger.rev = rec.Revision
			}
			if rec.Status == askStatusOpen {
				ledger.currentID = rec.ID
			}
		}
	}
}

// askRecordByID returns a copy of the persisted ask record for id, loading
// from durable storage if needed.
func (w *Workspace) askRecordByID(id string) (askRecord, bool) {
	ledger := w.askLedger()
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	w.ensureAskLedgerLoadedLocked(ledger)
	if rec, ok := ledger.records[id]; ok {
		return cloneAskRecord(rec), true
	}
	if rec, ok := w.loadAskRecordFromStore(id); ok {
		ledger.records[rec.ID] = rec
		return cloneAskRecord(rec), true
	}
	return askRecord{}, false
}

// recoverOpenAsk restores an open persisted ask card after a workspace restart.
func (w *Workspace) recoverOpenAsk() *askCard {
	ledger := w.askLedger()
	ledger.mu.Lock()
	w.ensureAskLedgerLoadedLocked(ledger)
	var rec *askRecord
	if ledger.currentID != "" {
		if cur, ok := ledger.records[ledger.currentID]; ok && cur.Status == askStatusOpen {
			cp := cloneAskRecord(cur)
			rec = &cp
		}
	}
	ledger.mu.Unlock()
	if rec == nil {
		return nil
	}
	card := askCardFromRecord(*rec, nil)
	w.ask.mu.Lock()
	restored := w.ask.card == nil
	if restored {
		w.ask.card = card
	} else {
		card = w.ask.card
	}
	w.ask.mu.Unlock()
	if restored && rec.Source.Launch == "" && card.RequestReceipt != nil && card.RequestReceipt.DeliveryState == app.OwnerAnswerQueued {
		w.startQueuedLocalAsk(askAnswerBinding{
			Project: card.Project, ID: card.ID, Launch: card.Launch, Revision: card.Revision,
			Actor: card.RequestReceipt.Actor, Choice: card.RequestReceipt.ChoiceIndex,
		}, w.chatBinding.markMode(), "Marshal was started again")
	}
	return card
}

func askCardFromRecord(rec askRecord, guard *guardAlert) *askCard {
	cp := cloneAskRecord(&rec)
	return &askCard{
		Project:        cp.Project,
		ID:             cp.ID,
		Launch:         cp.Launch,
		Revision:       cp.Revision,
		Status:         cp.Status,
		Question:       cp.Question,
		Choices:        cp.Choices,
		At:             cp.OpenedAt,
		AnsweredAt:     cp.AnsweredAt,
		RequestReceipt: cp.RequestReceipt,
		digest:         cp.Digest,
		guard:          guard,
	}
}

// legacyFileAskID derives a stable identifier for a legacy proposal file ask
// independent of file modification timestamps.
func legacyFileAskID(name, question, choicesRaw string) string {
	digest := strings.TrimSpace(question) + "\x00" + strings.TrimSpace(choicesRaw)
	if choices, err := parseAskChoices(choicesRaw); err == nil {
		digest = askCardDigest(strings.TrimSpace(question), choices)
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(name) + "\x00" + digest))
	return "legacy-ask:" + hex.EncodeToString(sum[:12])
}

// adoptLegacyFileAsk adopts a legacy file ask at most once by its stable ID.
// It returns true only on the first adoption for this project.
func (w *Workspace) adoptLegacyFileAsk(stableID string) bool {
	if strings.TrimSpace(stableID) == "" {
		return false
	}
	ledger := w.askLedger()
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if _, exists := ledger.legacyAdopted[stableID]; exists {
		return false
	}
	if w.store != nil && w.projectID != "" {
		if _, ok, err := w.store.MarshalProposalMarker(context.Background(), w.projectID, markerAskLegacyPrefix+stableID); err == nil && ok {
			ledger.legacyAdopted[stableID] = stableID
			return false
		}
		if err := w.store.RecordMarshalProposalMarker(context.Background(), w.projectID, markerAskLegacyPrefix+stableID, stableID, "adopted"); err != nil {
			return false
		}
	}
	ledger.legacyAdopted[stableID] = stableID
	return true
}

// askCardDigest hashes the normalized question and choices of an ask card.
func askCardDigest(question string, choices []askChoice) string {
	var b strings.Builder
	b.WriteString(strings.Join(strings.Fields(question), " "))
	for _, c := range choices {
		b.WriteByte('\x00')
		b.WriteString(c.Key)
		b.WriteByte('=')
		b.WriteString(strings.TrimSpace(c.Label))
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(b.String())))
}

// errAskChoices is the one error parseAskChoices returns: the proposal is
// refused as invalid, like any other malformed Marshal proposal.
var errAskChoices = errors.New("invalid ask choices")

func parseAskChoices(s string) ([]askChoice, error) {
	choices, err := app.ParseOwnerQuestionChoices(s)
	if err != nil {
		// Keep the field and rule the app named.
		_, detail, _ := strings.Cut(err.Error(), ": ")
		if detail == "" {
			return nil, errAskChoices
		}
		return nil, fmt.Errorf("%w: %s", errAskChoices, detail)
	}
	return choices, nil
}

// openAsk shows the latest question, superseding any earlier unanswered card.
// It persists the ask record with project, ID, launch,
// revision and status before showing the card, records the question in
// Activity and resolves the stored proposal as applied. No popup.
func (w *Workspace) openAsk(p marshalProposal) {
	choices, err := parseAskChoices(p.choices)
	if err != nil {
		return
	}
	question := strings.TrimSpace(p.question)
	digest := askCardDigest(question, choices)
	launch := w.currentAskLaunchID(p)
	project := w.askProjectID()
	now := time.Now().UTC()

	ledger := w.askLedger()
	ledger.answerMu.Lock()
	defer ledger.answerMu.Unlock()
	ledger.mu.Lock()
	w.ensureAskLedgerLoadedLocked(ledger)

	id := strings.TrimSpace(p.occurrence)
	if id == "" {
		id = strings.TrimSpace(p.id)
	}
	if id == "" {
		id = fmt.Sprintf("ask:%s:%d", digest[:12], ledger.rev+1)
	}
	if existing, ok := ledger.records[id]; !ok {
		if loaded, found := w.loadAskRecordFromStore(id); found {
			ledger.records[id] = loaded
			existing = loaded
			ok = true
		}
		if ok && existing.Status != askStatusOpen {
			ledger.mu.Unlock()
			return
		}
	} else if existing.Status != askStatusOpen {
		ledger.mu.Unlock()
		return
	}

	if existing := ledger.records[id]; existing != nil {
		if existing.Launch != launch || existing.Digest != digest || ledger.currentID != id {
			ledger.mu.Unlock()
			return
		}
		card := askCardFromRecord(cloneAskRecord(existing), nil)
		ledger.mu.Unlock()
		w.ask.mu.Lock()
		w.ask.card = card
		w.ask.mu.Unlock()
		w.requestRepaint()
		return
	}

	if ledger.currentID != "" && ledger.currentID != id {
		if prev, ok := ledger.records[ledger.currentID]; ok && prev.Status == askStatusOpen && !askReceiptPending(prev.RequestReceipt) {
			prev.Status = askStatusSuperseded
			if err := w.persistAskRecordLocked(prev); err != nil {
				ledger.mu.Unlock()
				return
			}
		}
	}

	ledger.rev++
	rec := &askRecord{
		Project:  project,
		ID:       id,
		Launch:   launch,
		Revision: ledger.rev,
		Status:   askStatusOpen,
		Question: question,
		Choices:  choices,
		Digest:   digest,
		OpenedAt: now,
	}
	ledger.records[id] = rec
	ledger.currentID = id
	if err := w.persistAskRecordLocked(rec); err != nil {
		ledger.mu.Unlock()
		return
	}
	if err := w.persistAskCurrentLocked(askCurrentPointer{
		Project:  rec.Project,
		ID:       rec.ID,
		Launch:   rec.Launch,
		Revision: rec.Revision,
	}); err != nil {
		ledger.mu.Unlock()
		return
	}
	recCopy := cloneAskRecord(rec)
	ledger.mu.Unlock()

	var guard *guardAlert
	if a := w.guardAlertNow(); a != nil && askAboutGuard(recCopy.Question, choices) {
		guard = a
	}
	card := askCardFromRecord(recCopy, guard)
	w.ask.mu.Lock()
	w.ask.card = card
	w.ask.mu.Unlock()
	w.RecordActivity("Marshal asks: " + p.question)
	if w.store != nil && p.occurrence != "" {
		_ = w.store.ResolveMarshalProposal(context.Background(), w.projectID, p.occurrence, "applied")
	}
	w.recordProposalCardLatest("ask")
	w.requestRepaint()
}

// currentAsk is the open card, nil for none.
func (w *Workspace) currentAsk() *askCard {
	if w.executionHost != nil {
		rec, err := w.executionHost.CurrentOwnerQuestion(context.Background())
		if rec.Source.Launch != "" {
			if err == nil {
				var guard *guardAlert
				if a := w.guardAlertNow(); a != nil && askAboutGuard(rec.Question, rec.Choices) {
					guard = a
				}
				return askCardFromRecord(rec, guard)
			}
			return nil
		}
	}

	w.ask.mu.Lock()
	defer w.ask.mu.Unlock()
	return w.ask.card
}

// clearAsk retires an unanswered card. A saved answer keeps its card until
// delivery or until a newer question takes its place.
func (w *Workspace) clearAsk() {
	if w.executionHost != nil {
		if rec, err := w.executionHost.CurrentOwnerQuestion(context.Background()); err == nil {
			if control := w.controlSource(); control != nil {
				if a, _ := control.Authority.(*runtimeControlAuthority); a != nil && a.localControl != nil {
					_ = w.executionHost.SupersedeOwnerQuestion(a.localControl.Context(context.Background()), askAnswerBinding{Project: rec.Project, ID: rec.ID, Launch: rec.Launch, Revision: rec.Revision})
				}
			}
		}
	}

	ledger := w.askLedger()
	ledger.answerMu.Lock()
	defer ledger.answerMu.Unlock()
	ledger.mu.Lock()
	w.ask.mu.Lock()
	prev := w.ask.card
	if prev != nil {
		if rec := ledger.records[prev.ID]; rec != nil && askReceiptPending(rec.RequestReceipt) {
			w.ask.mu.Unlock()
			ledger.mu.Unlock()
			return
		}
	}
	w.ask.card = nil
	w.ask.mu.Unlock()
	if prev != nil && prev.ID != "" {
		if rec, ok := ledger.records[prev.ID]; ok && rec.Status == askStatusOpen {
			rec.Status = askStatusSuperseded
			_ = w.persistAskRecordLocked(rec)
			if ledger.currentID == rec.ID {
				ledger.currentID = ""
			}
		}
	}
	ledger.mu.Unlock()
	w.requestRepaint()
}

func askChoiceDigit(i int) rune { return '1' + rune(i) }

// handleAskKey picks a numbered answer on the focused question.
// Enter also picks the first answer when a stopped run does not claim it.
func (w *Workspace) handleAskKey(event KeyEvent) bool {
	card := w.currentAsk()
	if card == nil || card.answerPending() || w.anyBodyView() {
		return false
	}
	if event.Type == KeyEnter {
		if w.boardStopWaiting() {
			// A stopped run leads the inbox: Enter is its key, never a
			// card's below it.
			return false
		}
		w.answerAskChoice(card, 0)
		return true
	}
	if event.Type != KeyRune {
		return false
	}
	for i := range card.Choices {
		if event.Rune == askChoiceDigit(i) {
			// Wait for a single deliberate key and keep the question it was pressed on.
			w.settleKey(event, func() {
				w.answerAskChoice(card, i)
			})
			return true
		}
	}
	return false
}

func isAuthorizedAskActor(actor string) bool {
	a := strings.ToLower(strings.TrimSpace(actor))
	if a == "" {
		return false
	}
	switch a {
	case "owner", "operator", "owner:tui", "owner:web", "operator:tui", "operator:web":
		return true
	}
	if strings.HasPrefix(a, "owner:") || strings.HasPrefix(a, "operator:") {
		return strings.TrimSpace(a[strings.IndexByte(a, ':')+1:]) != ""
	}
	return false
}

func askReceiptID(id, launch string, rev int64, choice int, actor string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%s", id, launch, rev, choice, actor)))
	return "ask-rcpt-" + hex.EncodeToString(sum[:12])
}

func (w *Workspace) assignedAskReceiver(expectedLaunch string) (string, bool) {
	ledger := w.askLedger()
	ledger.mu.Lock()
	hasHook := ledger.deliverHook != nil
	override := ledger.launchOverride
	ledger.mu.Unlock()
	if override != "" && expectedLaunch != override {
		return "", false
	}
	if hasHook {
		return "hook:" + expectedLaunch, true
	}
	if w.nativeChatShown() {
		w.chat.mu.Lock()
		tr := w.chat.tr
		provider := w.chat.provider
		w.chat.mu.Unlock()
		if tr != nil {
			liveLaunch := w.currentAskLaunchID(marshalProposal{})
			if expectedLaunch != liveLaunch {
				return "", false
			}
			return "native-chat:" + canonicalNeutralProvider(provider), true
		}
	}
	return "", false
}

// A provider pipe can accept bytes before its acknowledgement is retained.
// Such an interrupted delivery is uncertain and must never be blindly resent.
var errAskAdmissionUncertain = errors.New("answer admission is uncertain")

func (w *Workspace) persistAskAdmission(rec askRecord) error {
	if w.store == nil || w.projectID == "" {
		return nil
	}
	if rec.RequestReceipt == nil {
		return errors.New("missing answer receipt")
	}
	now := time.Now().UTC()
	rec.RequestReceipt.AdmittedAt = &now
	rec.RequestReceipt.DeliveryState = "admitted"
	data, err := json.Marshal(rec.RequestReceipt)
	if err != nil {
		return err
	}
	return w.store.RecordMarshalProposalMarker(context.Background(), w.projectID, markerAskAdmissionPrefix+rec.RequestReceipt.ReceiptID, string(data), "admitted")
}

// deliverAskAnswer delivers the answer to the assigned receiver and returns
// nil only after the receiver durably admits the turn.
func (w *Workspace) deliverAskAnswer(ctx context.Context, rec askRecord, label string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ledger := w.askLedger()
	ledger.mu.Lock()
	hook := ledger.deliverHook
	ledger.mu.Unlock()
	if hook != nil {
		if err := hook(ctx, rec, label); err != nil {
			return err
		}
		return w.persistAskAdmission(rec)
	}
	if w.chatBinding.modeChanging() {
		// The chat is about to close; the answer waits for the next one.
		return chattransport.ErrTurnBusy
	}
	tr := w.chatNow()
	if tr == nil {
		return errors.New("no Marshal chat is open")
	}
	if w.marshalAnswering(tr) {
		return chattransport.ErrTurnBusy
	}
	now := time.Now()
	receipt := w.sendMarshalChat(ctx, tr, chattransport.Turn{ID: rec.RequestReceipt.ReceiptID, Text: label})
	switch {
	case receipt.State == app.ChatUncertain:
		w.memoryAnswer("It is not known whether your answer reached the Marshal: "+w.sayReason(receipt.Err), true)
		return fmt.Errorf("%w: %v", errAskAdmissionUncertain, receipt.Err)
	case receipt.State == app.ChatRefused:
		return receipt.Err
	}
	w.chat.mu.Lock()
	w.chat.view.ScrollEnd()
	w.chat.view.Append(chat.Entry{Role: chat.You, At: now, Text: label})
	w.chat.mu.Unlock()
	w.markMarshalAnswered()
	if err := w.persistAskAdmission(rec); err != nil {
		return fmt.Errorf("%w: %v", errAskAdmissionUncertain, err)
	}
	w.say.mu.Lock()
	w.say.next++
	echoID := w.say.next
	w.say.mu.Unlock()
	w.sayNote(sayEcho{id: echoID, At: now, Text: label, State: saySent})
	return nil
}

// answerAskBound answers an ask card with strict project, ID, launch,
// revision and actor binding. It journals the request receipt before delivery,
// marks the ask answered only after the assigned receiver durably admits it,
// replays idempotently by ID for the exact same action, and refuses different
// actions on stale or superseded cards.
func (w *Workspace) answerAskBound(ctx context.Context, req askAnswerBinding) askAnswerResult {
	if w.attachedWindow() {
		return w.answerAskInHost(req)
	}
	if w.executionHost != nil {
		if rec, err := w.executionHost.OwnerQuestion(ctx, req.ID); err == nil && rec.Source.Launch != "" {
			control := w.controlSource()
			if control == nil {
				return askAnswerResult{Status: "refused", Err: errNoRuntime}
			}
			a, _ := control.Authority.(*runtimeControlAuthority)
			if a == nil || a.localControl == nil {
				return askAnswerResult{Status: "refused", Err: errNoRuntime}
			}
			result := w.executionHost.AnswerOwnerQuestion(a.localControl.Context(ctx), req)
			switch result.Status {
			case "answered":
				w.noteHostedAskAnswer(rec, result.Receipt.Label, true)
			case app.OwnerAnswerQueued:
				w.watchHostedAskAnswer(result.Record)
			}
			w.requestRepaint()
			return result
		}
	}

	return w.answerLocalAsk(ctx, req, false)
}

func (w *Workspace) noteHostedAskAnswer(rec askRecord, label string, thinking bool) {
	w.chat.mu.Lock()
	w.chat.view.Append(chat.Entry{Role: chat.You, At: time.Now(), Text: label})
	if thinking {
		w.chat.view.SetThinking(true)
	}
	w.chat.mu.Unlock()
	w.markMarshalAnswered()
	w.RecordActivity("You answered: " + label)
	if a := w.guardAlertNow(); a != nil && askAboutGuard(rec.Question, rec.Choices) {
		if askChoiceKeeps(label) {
			w.guardKeepAlert(a)
		} else if askChoiceUndoes(label) {
			w.guardAnswered(a, label)
		}
	}
}

func (w *Workspace) watchHostedAskAnswer(saved askRecord) {
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		tick := time.NewTicker(sayPoll)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			rec, err := w.executionHost.OwnerQuestion(ctx, saved.ID)
			if err != nil {
				continue
			}
			if rec.Status == askStatusAnswered {
				w.noteHostedAskAnswer(rec, saved.RequestReceipt.Label, false)
			} else if rec.Status == askStatusOpen && rec.RequestReceipt != nil &&
				(rec.RequestReceipt.DeliveryState == app.OwnerAnswerQueued || rec.RequestReceipt.DeliveryState == "journaled") {
				continue
			}
			w.requestRepaint()
			return
		}
	})
}

func (w *Workspace) answerLocalAsk(ctx context.Context, req askAnswerBinding, retry bool) askAnswerResult {
	serial := w.askLedger()
	serial.answerMu.Lock()
	defer serial.answerMu.Unlock()
	if !isAuthorizedAskActor(req.Actor) {
		return askAnswerResult{
			Status: "refused",
			Err:    errors.New("ask answer requires an authorized owner actor"),
		}
	}
	if strings.TrimSpace(req.ID) == "" || strings.TrimSpace(req.Launch) == "" || req.Revision <= 0 {
		return askAnswerResult{
			Status: "stale",
			Err:    errors.New("ask answer requires exact current ID, launch and revision"),
		}
	}
	if req.Project != w.askProjectID() {
		return askAnswerResult{
			Status: "stale",
			Err:    errors.New("ask belongs to a different project"),
		}
	}

	ledger := w.askLedger()
	ledger.mu.Lock()
	w.ensureAskLedgerLoadedLocked(ledger)
	rec, ok := ledger.records[req.ID]
	if !ok {
		if loaded, found := w.loadAskRecordFromStore(req.ID); found {
			ledger.records[loaded.ID] = loaded
			rec, ok = loaded, true
		}
	}
	if !ok {
		ledger.mu.Unlock()
		return askAnswerResult{
			Status: "stale",
			Err:    errors.New("ask is unknown or no longer open"),
		}
	}
	if rec.Launch != req.Launch || rec.Revision != req.Revision {
		cp := cloneAskRecord(rec)
		ledger.mu.Unlock()
		return askAnswerResult{
			Status: "stale",
			Record: cp,
			Err:    errors.New("ask launch or revision does not match the current question"),
		}
	}

	choiceIdx := req.Choice
	if req.Key != "" {
		matched := -1
		for i, c := range rec.Choices {
			if c.Key == req.Key {
				matched = i
				break
			}
		}
		if matched < 0 {
			cp := cloneAskRecord(rec)
			ledger.mu.Unlock()
			return askAnswerResult{
				Status: "refused",
				Record: cp,
				Err:    errors.New("ask choice key does not match this question"),
			}
		}
		choiceIdx = matched
	}
	if choiceIdx < 0 || choiceIdx >= len(rec.Choices) {
		cp := cloneAskRecord(rec)
		ledger.mu.Unlock()
		return askAnswerResult{
			Status: "refused",
			Record: cp,
			Err:    errors.New("ask choice out of range"),
		}
	}

	switch rec.Status {
	case askStatusSuperseded:
		cp := cloneAskRecord(rec)
		ledger.mu.Unlock()
		return askAnswerResult{
			Status: "stale",
			Record: cp,
			Err:    errors.New("ask was superseded by a newer question"),
		}
	case askStatusAnswered:
		cp := cloneAskRecord(rec)
		ledger.mu.Unlock()
		if cp.RequestReceipt != nil && cp.RequestReceipt.ChoiceIndex == choiceIdx && cp.RequestReceipt.Actor == req.Actor {
			return askAnswerResult{
				Status:  "replayed",
				Record:  cp,
				Receipt: cp.RequestReceipt,
			}
		}
		return askAnswerResult{
			Status: "stale",
			Record: cp,
			Err:    errors.New("stale ask card: different action refused"),
		}
	}

	// A receipt belongs to this question even when another card is current.
	if rec.RequestReceipt != nil {
		if rec.RequestReceipt.ChoiceIndex != choiceIdx || rec.RequestReceipt.Actor != req.Actor {
			cp := cloneAskRecord(rec)
			ledger.mu.Unlock()
			return askAnswerResult{
				Status: "stale",
				Record: cp,
				Err:    errors.New("ask answer already journaled with a different action"),
			}
		}
		state := rec.RequestReceipt.DeliveryState
		if !retry && state == app.OwnerAnswerQueued {
			cp := cloneAskRecord(rec)
			ledger.mu.Unlock()
			return askAnswerResult{Status: app.OwnerAnswerQueued, Record: cp, Receipt: cp.RequestReceipt}
		}
		if state == "journaled" {
			if w.store != nil && w.projectID != "" {
				raw, found, err := w.store.MarshalProposalMarker(context.Background(), w.projectID, markerAskAdmissionPrefix+rec.RequestReceipt.ReceiptID)
				var admitted askRequestReceipt
				if err == nil && found && json.Unmarshal([]byte(raw), &admitted) == nil && admitted.ReceiptID == rec.RequestReceipt.ReceiptID && admitted.DeliveryState == "admitted" {
					rec.RequestReceipt = &admitted
					rec.Status = askStatusAnswered
					rec.AnsweredAt = admitted.AdmittedAt
					err = w.persistAskRecordLocked(rec)
					cp := cloneAskRecord(rec)
					if ledger.currentID == cp.ID {
						ledger.currentID = ""
					}
					ledger.mu.Unlock()
					w.ask.mu.Lock()
					if w.ask.card != nil && w.ask.card.ID == cp.ID {
						w.ask.card = nil
					}
					w.ask.mu.Unlock()
					if err != nil {
						return askAnswerResult{Status: "refused", Record: cp, Err: err}
					}
					return askAnswerResult{Status: "replayed", Record: cp, Receipt: cp.RequestReceipt}
				}
			}
			cp := cloneAskRecord(rec)
			ledger.mu.Unlock()
			return askAnswerResult{Status: "refused", Record: cp, Err: errors.New("answer delivery awaits acknowledgement; it will not be sent twice")}
		}
	}
	if retry && !rec.RequestReceipt.IsQueued() {
		ledger.mu.Unlock()
		return askAnswerResult{Status: "stale", Err: errors.New("the answer is no longer queued")}
	}
	if !retry {
		w.ask.mu.Lock()
		card := w.ask.card
		w.ask.mu.Unlock()
		if ledger.currentID != rec.ID || (card != nil && (card.ID != rec.ID || card.Launch != rec.Launch || card.Revision != rec.Revision)) {
			cp := cloneAskRecord(rec)
			ledger.mu.Unlock()
			return askAnswerResult{Status: "stale", Record: cp, Err: errors.New("ask is no longer the current open question")}
		}
	}
	ledger.mu.Unlock()

	mode := w.chatBinding.markMode()
	receiver, ok := w.assignedAskReceiver(rec.Launch)
	if retry && (!ok || receiver != rec.RequestReceipt.Receiver) {
		cp := cloneAskRecord(rec)
		return askAnswerResult{Status: app.OwnerAnswerQueued, Record: cp, Receipt: cp.RequestReceipt}
	}
	if !ok {
		w.setOutput("No Marshal chat is open; the answer was not sent.", true)
		return askAnswerResult{
			Status: "refused",
			Err:    errors.New("no Marshal chat is open; the answer was not sent"),
		}
	}

	choice := rec.Choices[choiceIdx]
	label := choice.Label
	now := time.Now().UTC()

	// Journal receipt durably BEFORE delivering to the assigned receiver.
	ledger.mu.Lock()
	receipt := &askRequestReceipt{
		ReceiptID:     askReceiptID(rec.ID, rec.Launch, rec.Revision, choiceIdx, req.Actor),
		Action:        choice.Key,
		ChoiceIndex:   choiceIdx,
		Label:         label,
		Actor:         req.Actor,
		Receiver:      receiver,
		JournaledAt:   now,
		DeliveryState: "journaled",
	}
	previous := rec.RequestReceipt
	if retry {
		*receipt = *previous
		receipt.DeliveryState = "journaled"
	}
	rec.RequestReceipt = receipt
	if err := w.persistAskRecordLocked(rec); err != nil {
		rec.RequestReceipt = previous
		cp := cloneAskRecord(rec)
		ledger.mu.Unlock()
		return askAnswerResult{
			Status: "refused",
			Record: cp,
			Err:    fmt.Errorf("journal ask answer: %w", err),
		}
	}
	recForDelivery := cloneAskRecord(rec)
	ledger.mu.Unlock()

	// Deliver to the assigned receiver and wait for durable admission.
	if err := w.deliverAskAnswer(ctx, recForDelivery, label); err != nil {
		ledger.mu.Lock()
		state := "failed"
		switch {
		case errors.Is(err, errChatBusy), errors.Is(err, chattransport.ErrTurnBusy):
			state = app.OwnerAnswerQueued
		case errors.Is(err, errAskAdmissionUncertain):
			state = "journaled"
		}
		rec.RequestReceipt.DeliveryState = state
		saveErr := w.persistAskRecordLocked(rec)
		if saveErr != nil {
			rec.RequestReceipt.DeliveryState = "journaled"
		}
		cp := cloneAskRecord(rec)
		ledger.mu.Unlock()
		w.ask.mu.Lock()
		if w.ask.card != nil && w.ask.card.ID == cp.ID && w.ask.card.Revision == cp.Revision {
			w.ask.card = askCardFromRecord(cp, w.ask.card.guard)
		}
		w.ask.mu.Unlock()
		w.requestRepaint()
		if saveErr != nil {
			return askAnswerResult{Status: "refused", Record: cp, Err: saveErr}
		}
		if state == app.OwnerAnswerQueued {
			if !retry {
				req.Choice, req.Key = choiceIdx, ""
				w.startQueuedLocalAsk(req, mode, "")
			}
			// The receipt was accepted. The error describes the delivery
			// attempt, so callers that require admission can distinguish it.
			return askAnswerResult{Status: app.OwnerAnswerQueued, Record: cp, Receipt: cp.RequestReceipt, Err: err}
		}
		return askAnswerResult{
			Status:  "refused",
			Record:  cp,
			Receipt: cp.RequestReceipt,
			Err:     err,
		}
	}

	return w.admitAskAnswered(ledger, rec, label)
}

// startQueuedLocalAsk sends a queued answer once the Marshal is free. The
// receipt stays bound to the chat it was given in. Only when a change of the
// work mode replaced that chat meanwhile, or replaced says that something else
// did, does the answer go to the new one. mode is from before the first attempt:
// the change may be over before the first look.
func (w *Workspace) startQueuedLocalAsk(req askAnswerBinding, mode modeMark, replaced string) {
	w.startBackground(w.workers.context(), func(ctx context.Context) {
		tick := time.NewTicker(sayPoll)
		defer tick.Stop()
		var refusedBy chattransport.Transport
		for {
			if w.chatBinding.modeChangedSince(mode) {
				replaced = "the work mode changed"
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			tr := w.chatNow()
			if _, attached := tr.(*clientChat); attached {
				return // the host has the same answer and sends it
			}
			if w.chatBinding.modeChanging() || w.marshalAnswering(tr) {
				continue
			}
			if replaced != "" && tr != nil {
				if _, same := w.assignedAskReceiver(req.Launch); !same {
					if tr == refusedBy {
						continue
					}
					switch err := w.answerNextChat(ctx, tr, req, replaced); {
					case err == nil:
						return
					case !errors.Is(err, chattransport.ErrTurnBusy) && !errors.Is(err, errChatClosed) && ctx.Err() == nil:
						refusedBy = tr
						w.memoryAnswer("Your answer did not reach the Marshal: "+w.sayReason(err)+". It stays saved and goes to the next Marshal chat.", true)
					}
					continue
				}
			}
			if w.answerLocalAsk(ctx, req, true).Status != app.OwnerAnswerQueued {
				return
			}
		}
	})
}

// answerNextChat gives a queued answer to tr, the chat that is now in the place
// of the one that asked, because of what replaced says. The new chat does not know
// the question, so it comes along. The message is a note of Marshal: the question
// is not the owner's words and gives no authority. An error means that tr did not
// take it and the answer still waits. When nobody knows whether it arrived, it is
// not sent again.
func (w *Workspace) answerNextChat(ctx context.Context, tr chattransport.Transport, req askAnswerBinding, replaced string) error {
	ledger := w.askLedger()
	ledger.answerMu.Lock()
	defer ledger.answerMu.Unlock()
	// state saves how far the delivery is, and shows it on the card.
	state := func(rec *askRecord, to string) error {
		ledger.mu.Lock()
		before := rec.RequestReceipt.DeliveryState
		rec.RequestReceipt.DeliveryState = to
		err := w.persistAskRecordLocked(rec)
		if err != nil {
			rec.RequestReceipt.DeliveryState = before
		}
		cp := cloneAskRecord(rec)
		ledger.mu.Unlock()
		w.ask.mu.Lock()
		if w.ask.card != nil && w.ask.card.ID == cp.ID && w.ask.card.Revision == cp.Revision {
			w.ask.card = askCardFromRecord(cp, w.ask.card.guard)
		}
		w.ask.mu.Unlock()
		w.requestRepaint()
		return err
	}
	ledger.mu.Lock()
	rec := ledger.records[req.ID]
	if rec == nil || rec.Status != askStatusOpen || !rec.RequestReceipt.IsQueued() {
		ledger.mu.Unlock()
		return nil
	}
	question, label := rec.Question, rec.RequestReceipt.Label
	ledger.mu.Unlock()
	// Saved before it is sent: after a crash in between it is not known
	// whether the answer arrived.
	if err := state(rec, "journaled"); err != nil {
		return err
	}
	text := fmt.Sprintf("Before %s, the owner was asked %q and answered %q.", replaced, question, label)
	// The first chat may know the receipt's own ID with the bare answer.
	receipt := w.sendMarshalChat(ctx, tr, chattransport.Turn{ID: rec.RequestReceipt.ReceiptID + "-next", Text: text})
	switch receipt.State {
	case app.ChatRefused:
		if err := state(rec, app.OwnerAnswerQueued); err != nil {
			w.RecordActivity("Save the waiting answer: " + err.Error())
		}
		return receipt.Err
	case app.ChatUncertain:
		w.memoryAnswer("It is not known whether your answer reached the Marshal: "+w.sayReason(receipt.Err), true)
		return nil
	}
	w.noticeActivity(text)
	ledger.mu.Lock()
	admitted := cloneAskRecord(rec)
	ledger.mu.Unlock()
	if err := w.persistAskAdmission(admitted); err != nil {
		w.RecordActivity("Save the delivered answer: " + err.Error())
	}
	w.admitAskAnswered(ledger, rec, label)
	return nil
}

// admitAskAnswered marks rec answered once the receiver durably admitted
// the turn and closes its card.
func (w *Workspace) admitAskAnswered(ledger *askLedgerState, rec *askRecord, label string) askAnswerResult {
	admittedAt := time.Now().UTC()
	ledger.mu.Lock()
	rec.Status = askStatusAnswered
	rec.AnsweredAt = &admittedAt
	if rec.RequestReceipt != nil {
		rec.RequestReceipt.AdmittedAt = &admittedAt
		rec.RequestReceipt.DeliveryState = "admitted"
	}
	if err := w.persistAskRecordLocked(rec); err != nil {
		cp := cloneAskRecord(rec)
		ledger.mu.Unlock()
		return askAnswerResult{Status: "refused", Record: cp, Err: fmt.Errorf("record admitted answer: %w", err)}
	}
	if ledger.currentID == rec.ID {
		ledger.currentID = ""
	}
	finalRec := cloneAskRecord(rec)
	ledger.mu.Unlock()

	var guard *guardAlert
	w.ask.mu.Lock()
	if w.ask.card != nil && w.ask.card.ID == rec.ID && w.ask.card.Revision == rec.Revision {
		guard = w.ask.card.guard
		w.ask.card = nil
	}
	w.ask.mu.Unlock()
	w.requestRepaint()

	w.recordAskAnswered(finalRec.Digest)
	w.RecordActivity("You answered: " + label)
	// A question about the changed files answers their card too: keep
	// keeps them; an undo choice leaves the card open, since nothing is
	// undone yet, and the card says what was answered.
	if guard != nil {
		switch {
		case askChoiceKeeps(label):
			w.guardKeepAlert(guard)
		case askChoiceUndoes(label):
			w.guardAnswered(guard, label)
		}
	}
	return askAnswerResult{
		Status:  "answered",
		Record:  finalRec,
		Receipt: finalRec.RequestReceipt,
	}
}

// answerAsk sends choice i's label to the Marshal chat as the owner's own
// message and closes the card once admitted. With no chat open the card stays
// and nothing is sent.
func (w *Workspace) answerAsk(i int) {
	card := w.currentAsk()
	w.answerAskChoice(card, i)
}

func (w *Workspace) answerAskChoice(card *askCard, i int) {
	if card == nil || i < 0 || i >= len(card.Choices) {
		return
	}
	ctx := w.workers.context()
	if ctx == nil {
		ctx = context.Background()
	}
	seq := w.outputSeq.Load()
	r := w.answerAskBound(ctx, askAnswerBinding{
		Project:  card.Project,
		ID:       card.ID,
		Launch:   card.Launch,
		Revision: card.Revision,
		Actor:    "owner:tui",
		Choice:   i,
	})
	if w.sayStillInHost(r.Err) {
		return
	}
	if r.Status != app.OwnerAnswerQueued && r.Err != nil && w.outputSeq.Load() == seq {
		// Never leave the owner at a card that did nothing.
		w.setOutput("The answer was not sent: "+r.Err.Error(), true)
	}
}

// askAboutGuard reports whether a question decides the changed-files alert
// open when it was asked: it is about changes or files, and one of its
// choices keeps or undoes them.
func askAboutGuard(question string, choices []askChoice) bool {
	q := strings.ToLower(question)
	if !strings.Contains(q, "change") && !strings.Contains(q, "file") {
		return false
	}
	for _, c := range choices {
		if askChoiceKeeps(c.Label) || askChoiceUndoes(c.Label) {
			return true
		}
	}
	return false
}

// askChoiceKeeps and askChoiceUndoes read a choice's label as keeping or
// undoing the changed files.
func askChoiceKeeps(label string) bool {
	l := strings.ToLower(label)
	return strings.Contains(l, "keep") && !askChoiceUndoes(label)
}

func askChoiceUndoes(label string) bool {
	l := strings.ToLower(label)
	return strings.Contains(l, "undo") || strings.Contains(l, "revert") || strings.Contains(l, "discard")
}

// askForGuard is the open question about alert a and its choice that keeps
// the files (-1 for none), or nil.
func (w *Workspace) askForGuard(a *guardAlert) (*askCard, int) {
	card := w.currentAsk()
	if card == nil || a == nil || card.guard != a {
		return nil, -1
	}
	for i, c := range card.Choices {
		if askChoiceKeeps(c.Label) {
			return card, i
		}
	}
	return card, -1
}

// askCount is 1 while a card is open, for the inbox's counts.
func (v boardVisual) askCount() int {
	if v.ask != nil {
		return 1
	}
	return 0
}
