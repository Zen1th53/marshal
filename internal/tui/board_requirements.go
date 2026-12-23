package tui

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// Requirements cards show the a–g requirements and optional deadline (h)
// that the Marshal fills from code and memory, with each line's source. The Marshal
// writes a "requirements" proposal; the Board shows it as the first inbox
// entry; the owner presses Enter (or y) to confirm all or s to type a correction. A
// card never records the requirements of record (the Marshal writes those to
// REQUIREMENTS.md in the plan pack); its only effect is the owner's words in
// the chat, sent through the same say path as a typed line (board_say.go).

// reqLabels is the fixed English caption of each line a–h, in order.
var reqLabels = [8]string{"scope", "don't touch", "branches", "done when", "must still pass", "may change", "deps · network", "deadline"}

const requiredReqLines = 7

// reqLine is one line of the card: its letter a–h, the filled text (empty for
// a blank), and where the text came from (empty for a blank).
type reqLine struct {
	Line, Text, Source string
}

// reqCard is the open requirements card.
type reqCard struct {
	Lines [8]reqLine
	At    time.Time
	// ProposedAt is the source time when a watcher delivers the card late.
	ProposedAt time.Time
	// edits counts the owner's line edits sent from this card: each one
	// moves the card's revision, so an edit made against an older view is
	// refused.
	edits int
}

// errReqCard is what every parseRequirementsCard error wraps: the proposal is
// refused as invalid, like any other malformed Marshal proposal. The wrapped
// message names the line and the rule it broke, so the Marshal can correct
// that line and send the whole card again (a card is always sent whole: it is
// how a line already shown is updated).
var errReqCard = errors.New("invalid requirements card")

func reqCardError(format string, args ...any) error {
	return fmt.Errorf("%w: "+format+"; fix it and send the whole card again", append([]any{errReqCard}, args...)...)
}

// parseRequirementsCard reads eight ordered objects with string keys line, text
// and source. The deadline object can instead have line "h" and omit true.
// Text is at most 200 bytes and source at most 80, with no control characters.
// A blank line has an empty text and then an empty
// source; a filled line has a non-empty source.
func parseRequirementsCard(s string) ([8]reqLine, error) {
	var out [8]reqLine
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	var raw []struct {
		Line   string `json:"line"`
		Text   string `json:"text"`
		Source string `json:"source"`
		Omit   bool   `json:"omit"`
	}
	if err := dec.Decode(&raw); err != nil {
		return out, reqCardError("card must be a JSON array, sent as a string, of objects with line, text and source, or line h with omit true")
	}
	if _, err := dec.Token(); err != io.EOF {
		return out, reqCardError("card has data after its array")
	}
	if len(raw) != len(out) {
		return out, reqCardError("card has %d lines, it needs all 8 (a to h)", len(raw))
	}
	for i, c := range raw {
		want := string(rune('a' + i))
		if c.Line != want {
			return out, reqCardError("line %d is %q, want %q (lines a to h in order)", i+1, c.Line, want)
		}
		if c.Omit {
			if i != requiredReqLines || c.Text != "" || c.Source != "" {
				return out, reqCardError("only line h can be omitted, with empty text and source")
			}
			continue
		}
		if len(c.Text) > 200 {
			return out, reqCardError("line %s text is %d bytes, at most 200", want, len(c.Text))
		}
		if len(c.Source) > 80 {
			return out, reqCardError("line %s source is %d bytes, at most 80", want, len(c.Source))
		}
		if strings.ContainsFunc(c.Text, unicode.IsControl) || strings.ContainsFunc(c.Source, unicode.IsControl) {
			return out, reqCardError("line %s has a control character", want)
		}
		if c.Text == "" {
			if c.Source != "" {
				return out, reqCardError("line %s is blank but has a source; a blank line has text and source both empty", want)
			}
		} else if c.Source == "" {
			return out, reqCardError("line %s has text but no source", want)
		}
		out[i] = reqLine{Line: c.Line, Text: c.Text, Source: c.Source}
	}
	return out, nil
}

// total counts the included lines. An omitted deadline has a zero-value slot
// in the fixed-size array used in saved cards and confirmations.
func (c reqCard) total() int {
	if c.Lines[requiredReqLines].Line == "" {
		return requiredReqLines
	}
	return len(c.Lines)
}

// filled counts the included lines with answers.
func (c reqCard) filled() int {
	n := 0
	for _, l := range c.Lines[:c.total()] {
		if l.Text != "" {
			n++
		}
	}
	return n
}

func (c reqCard) complete() bool {
	return c.filled() == c.total()
}

// openRequirements shows the card, replacing any card still open and closing
// an unanswered ask card. It records the update in Activity and resolves the stored
// proposal as applied, like intake. No popup.
func (w *Workspace) openRequirements(p marshalProposal) {
	lines, err := parseRequirementsCard(p.card)
	if err != nil {
		return
	}
	card := &reqCard{Lines: lines, At: time.Now(), ProposedAt: p.proposedAt}
	texts := reqTexts(lines)
	complete := card.complete()
	confirmedBefore := complete && w.requirementsConfirmedInStore(texts)
	w.req.mu.Lock()
	again := complete && ((w.req.confirmed != nil && *w.req.confirmed == texts) || confirmedBefore)
	if again && w.req.confirmed == nil {
		c := texts
		w.req.confirmed = &c
	}
	if !again {
		w.req.card = card
		w.saveReqCard(card)
	}
	w.req.mu.Unlock()
	if again {
		// The Marshal sent back the card the owner already confirmed,
		// with its sources updated: it is recorded, and no card opens to
		// take a later Enter.
		w.RecordActivity("Marshal recorded the requirements you confirmed.")
		if w.store != nil {
			_ = w.store.ResolveMarshalProposal(context.Background(), w.projectID, p.occurrence, "applied")
		}
		w.requestRepaint()
		return
	}
	// A requirements card after a closed run is the next goal's: from now
	// on that run is history. A saved answer can still be waiting on its chat.
	w.noteNextGoal(card.At)
	if !w.currentAsk().answerPending() {
		w.clearAsk()
	}
	w.RecordActivity(fmt.Sprintf("Marshal: requirements card updated (%d of %d filled).", card.filled(), card.total()))
	if w.store != nil {
		_ = w.store.ResolveMarshalProposal(context.Background(), w.projectID, p.occurrence, "applied")
	}
	w.recordProposalCardLatest("requirements")
	w.requestRepaint()
}

// reqTexts is each line's text, spaces collapsed, the way two cards are
// compared: the same requirements with other sources are the same card.
func reqTexts(lines [8]reqLine) [8]string {
	var out [8]string
	for i, l := range lines {
		out[i] = strings.Join(strings.Fields(l.Text), " ")
	}
	return out
}

// reqTextsDigest hashes the normalized requirement texts so a confirmation
// survives control-centre restarts.
func reqTextsDigest(texts [8]string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(texts[:], "\x00"))))
}

// currentReq is a copy of the open card, nil for none: a paint or a key
// reads it without holding w.req.mu while the card changes.
func (w *Workspace) currentReq() *reqCard {
	w.restoreReqCard()
	w.req.mu.Lock()
	defer w.req.mu.Unlock()
	if w.req.card == nil {
		return nil
	}
	c := *w.req.card
	return &c
}

// clearReq closes the open card.
func (w *Workspace) clearReq() {
	w.req.mu.Lock()
	w.req.card = nil
	w.forgetReqCard()
	w.req.mu.Unlock()
	w.requestRepaint()
}

// reqCardFile keeps the open requirements card across a restart: its
// proposal is resolved when the card opens, so the proposal files and the
// store do not bring it back, and a Marshal restarted while the owner was
// still to confirm would lose the only place that asks for it.
const reqCardFile = "requirements-card.json"

type reqCardSaved struct {
	Lines      [8]reqLine `json:"lines"`
	At         time.Time  `json:"at"`
	ProposedAt time.Time  `json:"proposed_at,omitzero"`
}

func (w *Workspace) reqCardPath() string {
	if w == nil || w.runtime == nil || w.runtime.ProjectRoot() == "" {
		return ""
	}
	return filepath.Join(w.runtime.ProjectRoot(), statepath.DirName, reqCardFile)
}

// saveReqCard writes the open card (temp file, then rename); a failure
// only loses it across a restart, so it is logged.
func (w *Workspace) saveReqCard(card *reqCard) {
	path := w.reqCardPath()
	if path == "" || card == nil {
		return
	}
	w.req.restored.Store(true)
	data, _ := json.Marshal(reqCardSaved{Lines: card.Lines, At: card.At.UTC(), ProposedAt: card.ProposedAt.UTC()})
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.logTUIError("save the requirements card", err)
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		w.logTUIError("save the requirements card", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		w.logTUIError("save the requirements card", err)
	}
}

func (w *Workspace) forgetReqCard() {
	if path := w.reqCardPath(); path != "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			w.logTUIError("remove the requirements card", err)
		}
	}
}

func readReqCard(path string) (saved reqCardSaved, ok bool) {
	data, err := os.ReadFile(path)
	return saved, err == nil && json.Unmarshal(data, &saved) == nil
}

// restoreReqCard brings back, once after a restart, the card the owner had
// not confirmed yet; a card confirmed meanwhile (recorded in the store) or
// one a run already took over from is dropped.
func (w *Workspace) restoreReqCard() {
	if w == nil || !w.req.restored.CompareAndSwap(false, true) {
		return
	}
	path := w.reqCardPath()
	if path == "" {
		return
	}
	saved, ok := readReqCard(path)
	if !ok {
		return
	}
	card := &reqCard{Lines: saved.Lines, At: saved.At, ProposedAt: saved.ProposedAt}
	if card.complete() && w.requirementsConfirmedInStore(reqTexts(card.Lines)) {
		w.forgetReqCard()
		return
	}
	w.req.mu.Lock()
	if w.req.card == nil {
		w.req.card = card
	}
	w.req.mu.Unlock()
}

// handleRequirementsKey is the card's keys on the Board, taken after the ask
// card's keys and before the gate keys while a card is open and no body view
// or inspector covers the Board. Enter or y confirms all (or refuses while
// blanks remain) in one press; s opens the line to the Marshal to type a
// correction. There are no key chords. Every other key falls through to keep
// its meaning.
func (w *Workspace) handleRequirementsKey(event KeyEvent) bool {
	card := w.currentReq()
	if card == nil || w.anyBodyView() {
		return false
	}
	switch event.Type {
	case KeyEnter:
		if w.boardStopWaiting() {
			// A stopped run leads the inbox: Enter is its key.
			return false
		}
		w.confirmRequirements()
		return true
	case KeyRune:
		switch event.Rune {
		case 's':
			w.openSay()
			return true
		case 'y':
			// y confirms on the card as it does on the home screen, so
			// the one key the Board names works wherever the card is.
			w.confirmRequirements()
			return true
		}
	}
	return false
}

func (w *Workspace) confirmRequirementsCard(d v2Decision) error {
	if d.requirements == nil || !d.requirements.complete() {
		return errors.New("Answer the blank lines first; the Marshal asks them one at a time.")
	}
	if w.attachedWindow() {
		return w.confirmRequirementsInHost(d.requirements)
	}
	if !w.confirmShownRequirements(d.requirements) {
		w.requestRepaint()
		return errors.New("Requirements changed. Review the updated card.")
	}
	return nil
}

// confirmRequirements sends the owner's words "confirm all" when every line is
// filled, and refuses with a one-line note while any blank remains. It never
// confirms on the Marshal's behalf: it only sends the owner's own message.
func (w *Workspace) confirmRequirements() {
	card := w.currentReq()
	if card == nil {
		return
	}
	if !card.complete() {
		w.setOutput("Answer the blank lines first; the Marshal asks them one at a time.", true)
		return
	}
	w.confirmShownRequirements(card)
}

func (w *Workspace) confirmShownRequirements(card *reqCard) bool {
	if w.attachedWindow() {
		err := w.confirmRequirementsInHost(card)
		if err != nil {
			w.sayHostPressFailed(err)
		}
		return err == nil
	}
	if !w.settleRequirements(card) {
		return false
	}
	w.sayToMarshal(w.workers.context(), "confirm all")
	w.RecordActivity("You confirmed the requirements.")
	w.offerDeferredArchitecture()
	return true
}

// settleRequirements records the owner's confirmation and closes that exact
// card. A chat turn and a card action can arrive together.
func (w *Workspace) settleRequirements(card *reqCard) bool {
	w.req.mu.Lock()
	current := w.req.card
	if current == nil || !current.At.Equal(card.At) || current.edits != card.edits {
		w.req.mu.Unlock()
		return false
	}
	texts := reqTexts(current.Lines)
	w.req.confirmed = &texts
	w.recordRequirementsConfirmed(texts)
	w.recordProposalCardLatest("requirements")
	w.req.card = nil
	w.forgetReqCard()
	w.req.mu.Unlock()
	w.requestRepaint()
	return true
}

func (w *Workspace) noteRequirementsConfirmedInChat(tr importer.SessionTranscript) {
	for _, m := range tr.Messages {
		if m.Role == "user" && (m.Kind == "" || m.Kind == importer.MessageKindText) &&
			w.confirmRequirementsFromChat(m.Content, m.Timestamp) {
			return
		}
	}
}

// confirmRequirementsFromChat handles the owner's own turn, including chat
// sent directly from the Board. Chat already has the reply, so send nothing.
func (w *Workspace) confirmRequirementsFromChat(text string, at time.Time) bool {
	if !saysConfirmAll(text) {
		return false
	}
	card := w.currentReq()
	if card == nil || !card.complete() {
		return false
	}
	proposedAt := card.ProposedAt
	if proposedAt.IsZero() {
		proposedAt = card.At
	}
	if !at.After(proposedAt) || !w.settleRequirements(card) {
		return false
	}
	w.RecordActivity("You confirmed the requirements in the chat.")
	w.offerDeferredArchitecture()
	return true
}

// saysConfirmAll reports whether an owner turn is the confirmation the
// requirements card asks for: the words "confirm all" and nothing else.
func saysConfirmAll(text string) bool {
	text = strings.ToLower(strings.Join(strings.Fields(text), " "))
	return strings.TrimRight(text, ".! ") == "confirm all"
}

// beginRequirementsEdit prefills the composer with the chosen line's current
// text and opens it, leaving the card open; the existing say path sends the
// owner's edit on Enter.
func (w *Workspace) beginRequirementsEdit(letter byte) {
	card := w.currentReq()
	if card == nil || letter < 'a' || int(letter-'a') >= card.total() {
		return
	}
	text := card.Lines[letter-'a'].Text
	w.focusNativeChat(false)
	w.composer.SetText(fmt.Sprintf("edit %c: %s", letter, text))
	w.openSay()
}

// clickRequirements is a click on a card region: the Enter button confirms
// all, the correction button opens the line to the Marshal, and a line row
// puts that line's text in the composer to correct it.
func (w *Workspace) clickRequirements(id string) {
	switch id {
	case "enter":
		w.confirmRequirements()
	case "edit":
		w.openSay()
	default:
		if len(id) == 1 && id[0] >= 'a' && id[0] <= 'h' {
			w.beginRequirementsEdit(id[0])
		}
	}
}

// reqCount is 1 while a card is open, for the inbox's counts.
func (v boardVisual) reqCount() int {
	if v.req != nil {
		return 1
	}
	return 0
}
