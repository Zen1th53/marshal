package session

import (
	"encoding/json"
	"slices"
	"strconv"

	"github.com/Zen1th53/marshal/internal/engines/session/form"
	"github.com/Zen1th53/marshal/internal/engines/session/wire"
)

// ask is a request the engine waits for: for a permission, or for answers when it
// has a form. Session.mu guards it.
type ask struct {
	id      json.RawMessage
	choices []Choice
	replies []any // what goes back for each choice; nil goes on to the next question
	no      []bool

	form   *form.Form
	chosen []int
}

type outcome struct {
	Outcome struct {
		Kind   string `json:"outcome"`
		Option string `json:"optionId,omitempty"`
	} `json:"outcome"`
}

func selected(option string) (o outcome) {
	o.Outcome.Kind, o.Outcome.Option = "selected", option
	return o
}

func cancelled() (o outcome) { o.Outcome.Kind = "cancelled"; return o }

// formReply is the answer to a form.
type formReply struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

// withdrawn is the answer when nobody will choose any more.
func (a *ask) withdrawn() any {
	if a.form != nil {
		return formReply{Action: "cancel"}
	}
	return cancelled()
}

// Request takes a request of the engine. It runs on the reading goroutine.
func (s *Session) Request(id json.RawMessage, method string, params json.RawMessage) *wire.Error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := &ask{id: slices.Clone(id)}
	var about struct {
		Session string     `json:"sessionId"`
		Call    toolUpdate `json:"toolCall"`
		Options []struct {
			ID   string `json:"optionId"`
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"options"`
	}
	unreadable := &wire.Error{Code: wire.InvalidParams, Message: "unreadable request"}
	if json.Unmarshal(params, &about) != nil {
		return unreadable
	}
	switch method {
	case "session/request_permission":
		if about.Call.ID == "" {
			return unreadable
		}
	case "elicitation/create":
		var err error
		if a.form, err = form.Read(params, s.kind.ownWords, s.kind.asks); err != nil {
			return unreadable
		}
	default:
		return &wire.Error{Code: wire.MethodNotFound, Message: "unsupported method"}
	}
	t := s.turn
	if t == nil || t.stopped || about.Session != "" && about.Session != s.id {
		s.client.Answer(a.id, a.withdrawn(), nil) // nobody is there to ask
		return nil
	}
	if a.form != nil {
		s.show(t)
		s.next(t, a)
		return nil
	}
	one := s.used(t, about.Call, true)
	s.show(t)
	// An answer that the engine would remember is left out where there is one for
	// this time only.
	offers := func(kind string) bool {
		for _, o := range about.Options {
			if o.Kind == kind {
				return true
			}
		}
		return false
	}
	if one.asRoot() {
		no := any(cancelled())
		for _, o := range about.Options {
			if o.Kind == "reject_once" || o.Kind == "reject_always" && !offers("reject_once") {
				no = selected(o.ID)
				break
			}
		}
		s.refuse(t, a, one, no)
		return nil
	}
	refusable := false
	for _, o := range about.Options {
		if o.Kind == "allow_always" && offers("allow_once") || o.Kind == "reject_always" && offers("reject_once") {
			continue
		}
		no := o.Kind == "reject_once" || o.Kind == "reject_always"
		refusable = refusable || no
		a.add(first(plain(o.Name, 120), map[bool]string{true: "No", false: "Yes"}[no]), selected(o.ID), no)
	}
	if !refusable {
		a.add("No", cancelled(), true)
	}
	s.put(t, a, one.request(s.kind.title, s.order.Folder))
	return nil
}

func (a *ask) add(name string, reply any, no bool) {
	a.choices = append(a.choices, Choice{ID: strconv.Itoa(len(a.choices) + 1), Name: name})
	a.replies, a.no = append(a.replies, reply), append(a.no, no)
}

// next asks the next question of a form.
func (s *Session) next(t *turn, a *ask) {
	q := a.form.Questions[len(a.chosen)]
	a.choices, a.replies, a.no = nil, nil, nil
	for _, name := range q.Choices {
		a.add(oneLine(name, 300), nil, false)
	}
	skip := "Skip this question"
	if len(q.Choices) == 0 {
		skip = "I will answer in my next message" // one click cannot give words
	}
	a.add(skip, formReply{Action: "decline"}, true)
	s.put(t, a, visible(q.Text))
}

func (s *Session) put(t *turn, a *ask, question string) {
	s.thought(t, false, "")
	s.asked++
	id := "question-" + strconv.Itoa(s.asked)
	s.asks[id] = a
	t.apart = true
	t.tell(Event{Kind: Question, ID: id, Text: question, Choices: slices.Clone(a.choices)})
}

// withdraw answers the open requests that match, because nobody will choose.
func (s *Session) withdraw(match func(*ask) bool) {
	for id, a := range s.asks {
		if match(a) {
			delete(s.asks, id)
			s.client.Answer(a.id, a.withdrawn(), nil)
		}
	}
}

// Answer gives the user's choice to the engine. The error is a *Problem.
func (s *Session) Answer(question, choice string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, t := s.asks[question], s.turn
	if a == nil || t == nil {
		return &Problem{Text: "This question is no longer open."}
	}
	i := slices.IndexFunc(a.choices, func(c Choice) bool { return c.ID == choice })
	if i < 0 {
		return &Problem{Text: "This is not one of the answers to the question."}
	}
	delete(s.asks, question)
	reply := a.replies[i]
	if a.form != nil && !a.no[i] {
		if a.chosen = append(a.chosen, i); len(a.chosen) < len(a.form.Questions) {
			s.next(t, a)
			return nil
		}
		reply = formReply{Action: "accept", Content: a.form.Answer(a.chosen)}
	}
	t.refused, t.byMarshal = a.no[i], false
	if !s.client.Answer(a.id, reply, nil) {
		return &Problem{Text: s.kind.title + " does not take the answer any more."}
	}
	return nil
}
