package app

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
)

// providerAsks is the Marshal's conversation, with one turn running, bound as a
// launch of this host is.
func providerAsks(t *testing.T) *hostChat {
	t.Helper()
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	driver := newHostChatDriver(chattransport.Capabilities{Permissions: true, Steer: true, Questions: true})
	view, _, err := h.LaunchNativeChat(t.Context(), marshalTestLaunch(t, driver.factory()))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Brokers().BindBrokerTransport("launch", "chat", "codex", struct{ *HostChat }{view}); err != nil {
		t.Fatal(err)
	}
	chat := &hostChat{HostSession: view.Conversation(), t: t, host: h, driver: driver}
	chat.say("one")
	chat.received("one")
	return chat
}

func drinks(id string, options ...string) chattransport.Question {
	q := chattransport.Question{ID: id, Text: "Which " + id + "?", FreeText: true}
	for _, option := range options {
		q.Options = append(q.Options, chattransport.QuestionOption{Label: option})
	}
	return q
}

func (c *hostChat) writesQuestions(questions ...chattransport.Question) {
	c.see(chattransport.Observation{Generation: 1, Turn: "one", Questions: questions,
		Event: &chattransport.Event{Kind: chattransport.EventText, TurnID: "one", MessageID: "m", Text: "Which?"}})
}

func (c *hostChat) card(question string) OwnerQuestion {
	c.t.Helper()
	var rec OwnerQuestion
	c.until("the card "+question, func() bool {
		var err error
		rec, err = c.host.CurrentOwnerQuestion(c.t.Context())
		return err == nil && rec.Question == question
	})
	return rec
}

func (c *hostChat) noCard() {
	c.t.Helper()
	c.until("the card goes", func() bool {
		_, err := c.host.CurrentOwnerQuestion(c.t.Context())
		return errors.Is(err, model.ErrNotFound)
	})
}

func (c *hostChat) press(rec OwnerQuestion, choice int) {
	c.t.Helper()
	got := c.host.AnswerOwnerQuestion(c.host.owner, OwnerAnswerBinding{Project: rec.Project, ID: rec.ID, Launch: rec.Launch, Revision: rec.Revision, Actor: "owner", Choice: choice})
	if got.Status != "answered" || got.Err != nil {
		c.t.Fatalf("answer: %+v", got)
	}
}

func (c *hostChat) texts() (texts []string) {
	for _, turn := range c.driver.script.Received() {
		texts = append(texts, turn.Text)
	}
	return texts
}

// The turn waits for the answer, so the answer goes into the turn.
func TestAnswerToAProviderQuestionGoesIntoItsTurn(t *testing.T) {
	const long = "Warm water with a slice of lemon and honey"
	chat := providerAsks(t)
	chat.writesQuestions(drinks("drink", "tea", long), drinks("size", "a cup", "a pot"))
	first := chat.card("Which drink?")
	if utf8.RuneCountInString(first.Choices[1].Label) > OwnerQuestionLabelMax || first.Choices[1].Label == long {
		t.Errorf("the label does not fit the card: %q", first.Choices[1].Label)
	}
	chat.press(first, 1)
	chat.press(chat.card("Which size?"), 0)
	if got, want := chat.texts(), []string{"text of one", "Which drink? " + long + "\nWhich size? a cup"}; !slices.Equal(got, want) {
		t.Fatalf("the provider got %q, want %q", got, want)
	}
	if chat.State().Turn != "one" {
		t.Errorf("the turn that asked is %q", chat.State().Turn)
	}
	chat.noCard()
}

// Typed words answer as well, and the next message waits as always.
func TestTypedAnswerToAProviderQuestion(t *testing.T) {
	chat := providerAsks(t)
	chat.writesQuestions(drinks("drink", "tea", "coffee"))
	chat.card("Which drink?")
	chat.say("two")
	chat.noCard()
	chat.say("three")
	chat.receivedAre("one", "two")
}

// A question that holds the turn is answered by its request.
func TestCardAnswersARequestWithQuestions(t *testing.T) {
	chat := providerAsks(t)
	chat.see(chattransport.Observation{Generation: 1, Turn: "one", Call: "call", Questions: []chattransport.Question{drinks("drink", "tea", "coffee")},
		Ask: &chattransport.PermissionAsk{ID: "ask-q", Provider: "codex", ToolName: "request_user_input", Input: json.RawMessage(`{"q":1}`)}})
	chat.press(chat.card("Which drink?"), 1)
	chat.driver.mu.Lock()
	defer chat.driver.mu.Unlock()
	if len(chat.driver.answers) != 1 || chat.driver.answers[0][0].Question != "drink" || chat.driver.answers[0][0].Values[0] != "coffee" {
		t.Errorf("the provider got %+v", chat.driver.answers)
	}
	if len(chat.Asks()) != 0 {
		t.Errorf("the request still waits")
	}
}

// The question outlives a turn that ended well, not one that was cut off.
func TestProviderQuestionAfterItsTurn(t *testing.T) {
	for _, failed := range []bool{false, true} {
		chat := providerAsks(t)
		chat.writesQuestions(drinks("drink", "tea", "coffee"))
		rec := chat.card("Which drink?")
		chat.see(chattransport.Observation{Generation: 1, Turn: "one", Event: &chattransport.Event{Kind: chattransport.EventResult, TurnID: "one", IsError: failed, Text: "interrupted"}})
		if failed {
			chat.noCard()
			continue
		}
		chat.press(chat.card("Which drink?"), 0)
		if rec.Status != OwnerQuestionStatusOpen {
			t.Errorf("the card was %s", rec.Status)
		}
	}
}

// The provider asked, its turn ended well and the background Marshal ends. The
// next one takes the card over, and the answer reaches the conversation once. It
// is the label alone: the same conversation remembers its question.
func TestProviderQuestionIsTakenOverByTheNextHost(t *testing.T) {
	old := providerAsks(t)
	root := old.host.runtime.ProjectRoot()
	old.writesQuestions(drinks("drink", "tea", "coffee"))
	asked := old.card("Which drink?")
	old.see(chattransport.Observation{Generation: 1, Turn: "one", Event: &chattransport.Event{Kind: chattransport.EventResult, TurnID: "one"}})
	old.idle()
	old.host.end()

	h := serveTestHost(t, root)
	driver := newHostChatDriver(chattransport.Capabilities{Permissions: true, Steer: true, Questions: true})
	view, _, err := h.LaunchNativeChat(t.Context(), marshalTestLaunch(t, driver.factory()))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Brokers().BindBrokerTransport("next", "chat", "codex", struct{ *HostChat }{view}); err != nil {
		t.Fatal(err)
	}
	h.AdoptOwnerQuestion("next", "chat", "codex")
	chat := &hostChat{HostSession: view.Conversation(), t: t, host: h, driver: driver}
	var rec OwnerQuestion
	chat.until("the new conversation has the card", func() bool { rec = chat.card("Which drink?"); return rec.Source.Launch == "next" })
	if rec.ID != asked.ID || rec.Status != OwnerQuestionStatusOpen || len(rec.Choices) != 2 {
		t.Fatalf("taken over as %+v, asked as %+v", rec, asked)
	}
	chat.press(rec, 1)
	chat.noCard()
	chat.until("the answer", func() bool { return len(chat.texts()) == 1 })
	if got := chat.texts(); !slices.Equal(got, []string{"coffee"}) {
		t.Errorf("the provider got %q", got)
	}
}
