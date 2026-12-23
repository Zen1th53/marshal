package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// A provider can ask the owner by itself, in one of two ways: a request that
// holds its turn until it is answered, or a question written into the turn that
// is answered with an ordinary message while the turn goes on waiting. In the
// Marshal's conversation both become the card that Marshal's own questions have.

// providerQuestion is what the provider of a conversation asks the owner. A
// newer one replaces it.
type providerQuestion struct {
	id        string
	turn      string
	decision  string // the request that holds the turn, or empty
	questions []chattransport.Question
	answers   []string            // of the first questions
	source    OwnerQuestionSource // no Launch: there is no card, only typed answers
	turnOver  bool                // its turn has ended well; it can still be answered
}

// card names the card of the question that is asked now.
func (q *providerQuestion) card() string { return fmt.Sprintf("%s-%d", q.id, len(q.answers)) }

// providerChoiceKeys has one key for each answer that a card can show.
var providerChoiceKeys = []string{"enter", "b", "c", "d", "e", "f", "g", "h", "i"}

// fitsCard reports whether one press answers each question.
func fitsCard(questions []chattransport.Question) bool {
	return len(questions) > 0 && !slices.ContainsFunc(questions, func(q chattransport.Question) bool {
		return q.Secret || q.Multiple || strings.TrimSpace(q.Text+q.Header) == "" || len(q.Options) == 0 || len(q.Options) > len(providerChoiceKeys)
	})
}

// hostedConversation is a view of a conversation, as each surface wraps it.
type hostedConversation interface{ Conversation() *HostSession }

// conversationSource is the launch whose transport is this conversation.
func (b *HostBrokers) conversationSource(c *HostSession) (OwnerQuestionSource, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for launch, t := range b.transports {
		if chat, ok := t.transport.(hostedConversation); ok && chat.Conversation() == c && !b.closed {
			return OwnerQuestionSource{Launch: launch, Owner: t.owner, Provider: t.provider, Session: t.transport.SessionID()}, true
		}
	}
	return OwnerQuestionSource{}, false
}

func (b *HostBrokers) conversation(launch string) *HostSession {
	b.mu.Lock()
	defer b.mu.Unlock()
	if chat, ok := b.transports[launch].transport.(hostedConversation); ok {
		return chat.Conversation()
	}
	return nil
}

// asked keeps a question of the provider and puts it on a card. It reports
// whether there is one. It is called while the provider's stream is read, so
// the card is opened beside it.
func (c *HostSession) asked(seen chattransport.Observation, decision string) bool {
	if seen.Parent != "" {
		return false
	}
	source, ok := c.sessions.host.Brokers().conversationSource(c)
	card := ok && fitsCard(seen.Questions)
	if !card && decision != "" {
		return false
	}
	if !card {
		source = OwnerQuestionSource{}
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%s\x00%s\x00%v", c.id, seen.Generation, seen.Turn, decision, seen.Questions))
	q := &providerQuestion{id: "provider-question-" + hex.EncodeToString(sum[:12]), turn: string(seen.Turn), decision: decision, questions: seen.Questions, source: source}
	c.mu.Lock()
	c.question = q
	c.mu.Unlock()
	if card {
		c.sessions.host.background(func(ctx context.Context) { c.openQuestionCard(ctx, q) })
	}
	return card
}

// openQuestionCard shows the next question that has no answer yet.
func (c *HostSession) openQuestionCard(ctx context.Context, q *providerQuestion) {
	c.mu.Lock()
	id, now, current := q.card(), q.questions[min(len(q.answers), len(q.questions)-1)], c.question == q
	c.mu.Unlock()
	if !current {
		return
	}
	text := strings.TrimSpace(now.Text)
	if text == "" {
		text = now.Header
	}
	choices := make([]OwnerQuestionChoice, len(now.Options))
	for i, option := range now.Options {
		choices[i] = OwnerQuestionChoice{Key: providerChoiceKeys[i], Label: c.outbox.mask(chattransport.OneLine(option.Label, OwnerQuestionLabelMax))}
	}
	err := c.sessions.host.openQuestion(ctx, q.source, id, c.outbox.mask(text), choices, true)
	c.mu.Lock()
	current = c.question == q
	if err != nil && current {
		// The request comes to the owner in the way of every other one.
		c.question = nil
		if ask, waits := c.asks[q.decision]; waits {
			ask.onCard = false
			c.asks[q.decision] = ask
		}
	}
	c.mu.Unlock()
	switch {
	case err != nil:
		c.fail(fmt.Errorf("a question of the provider could not be shown as a card: %w", err))
		c.publish()
	case !current:
		c.sessions.host.closeQuestionCard(ctx, id)
	}
}

// dropQuestion ends the question that over names; nobody can answer it now.
func (c *HostSession) dropQuestion(over func(*providerQuestion) bool) *providerQuestion {
	c.mu.Lock()
	q := c.question
	if q == nil || !over(q) {
		c.mu.Unlock()
		return nil
	}
	c.question = nil
	id := q.card()
	c.mu.Unlock()
	if q.source.Launch != "" {
		c.sessions.host.background(func(ctx context.Context) { c.sessions.host.closeQuestionCard(ctx, id) })
	}
	return q
}

// questionTurnEnded: a question outlives the turn that ended well, as in the
// provider's own terminal. The end of any other turn takes it back.
func (c *HostSession) questionTurnEnded(turn string, failed bool) {
	c.dropQuestion(func(q *providerQuestion) bool {
		if q.turn != turn {
			return false
		}
		q.turnOver = true
		return failed || q.decision != ""
	})
}

// closeQuestionCard takes back a card that has no answer.
func (h *ExecutionHost) closeQuestionCard(ctx context.Context, id string) {
	if h.lockOwnerQuestion(ctx) != nil {
		return
	}
	defer h.unlockOwnerQuestion()
	rec, err := h.OwnerQuestion(ctx, id)
	if err != nil || rec.Status != OwnerQuestionStatusOpen || rec.RequestReceipt != nil {
		return
	}
	rec.Status = OwnerQuestionStatusSuperseded
	if h.saveOwnerQuestion(ctx, rec) == nil {
		h.hub.Publish("owner-question", rec.Revision)
	}
}

// errQuestionOver says that a question can no longer be answered.
var errQuestionOver = errors.New("this question can no longer be answered")

// answerProvider gives the owner's choice to the provider that asked. After a
// restart the question is only a part of the conversation, and the answer an
// ordinary message.
//
// The question changes only when the answer was taken. After an error that matches
// chattransport.ErrRefused it is as it was, and can be answered again.
func (h *ExecutionHost) answerProvider(ctx context.Context, rec OwnerQuestion) error {
	receipt, source := rec.RequestReceipt, rec.Source
	message := chattransport.Turn{ID: receipt.ReceiptID, Text: h.ownerAnswerText(rec), Owner: true}
	c := h.Brokers().conversation(source.Launch)
	if c == nil {
		return h.Brokers().DeliverBrokerTurn(ctx, source.Launch, source.Owner, source.Provider, source.Session, message)
	}
	c.mu.Lock()
	q := c.question
	if q == nil || q.card() != rec.ID {
		c.mu.Unlock()
		return h.Brokers().DeliverBrokerTurn(ctx, source.Launch, source.Owner, source.Provider, source.Session, message)
	}
	given := append(slices.Clone(q.answers), q.questions[len(q.answers)].Options[receipt.ChoiceIndex].Label)
	more := len(given) < len(q.questions)
	if more {
		q.answers = given
	}
	c.mu.Unlock()
	if more {
		h.background(func(ctx context.Context) { c.openQuestionCard(ctx, q) })
		return nil
	}
	if q.decision == "" {
		if _, err := c.Send(ctx, HostMessage{ID: message.ID, Text: q.reply(given)}); err != nil {
			return chattransport.Refuse(hostSessionError(err)) // it was not even saved
		}
		return nil
	}
	answers := make([]chattransport.Answer, len(q.questions))
	for i, asked := range q.questions {
		answers[i] = chattransport.Answer{Question: asked.ID, Values: []string{given[i]}}
	}
	err := c.Decide(ctx, HostAnswer{ID: q.decision, Allow: true, Answers: answers})
	c.mu.Lock()
	_, waits := c.asks[q.decision]
	if !waits && c.question == q {
		c.question = nil
	}
	c.mu.Unlock()
	switch {
	case err == nil:
		return nil
	case waits:
		return chattransport.Refuse(hostSessionError(err)) // the answer was not recorded, so it was not sent
	}
	// A request takes one answer: this one was recorded, or another one was, or the
	// provider no longer waits.
	return fmt.Errorf("%w: %w", errQuestionOver, err)
}

// reply is the owner's message that answers every question.
func (q *providerQuestion) reply(answers []string) string {
	if len(q.questions) == 1 {
		return answers[0]
	}
	lines := make([]string, len(q.questions))
	for i, asked := range q.questions {
		lines[i] = strings.TrimSpace(asked.Text) + " " + answers[i]
	}
	return strings.Join(lines, "\n")
}
