package session

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/session/form"
	"github.com/Zen1th53/marshal/internal/engines/session/wire"
)

// ask is a request the engine waits for: for a permission, or for answers when it
// has a form. Session.mu guards it.
type ask struct {
	id      json.RawMessage
	about   *tool // what a permission is for
	reason  string
	plan    string // what it asks a yes for, as Markdown
	choices []Choice
	replies []any // what goes back for each choice; nil goes on to the next question
	no      []bool

	after  bool // it is Marshal's own, after the engine's turn; see asksForPlan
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

// option is an answer that the engine offers for a permission.
type option struct {
	ID   string `json:"optionId"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

func (o option) no() bool { return o.Kind == "reject_once" || o.Kind == "reject_always" }

// useful leaves out an answer that the engine would remember where there is one
// for this time only, and a no that ends the engine's turn where there is one
// after which it goes on.
func (k kind) useful(all []option) (left []option) {
	offers := func(match func(option) bool) bool { return slices.ContainsFunc(all, match) }
	goesOn := offers(func(o option) bool { return o.Kind == "reject_once" && o.ID != k.abort })
	for _, o := range all {
		switch {
		case o.Kind == "allow_always" && offers(func(other option) bool { return other.Kind == "allow_once" }):
		case o.Kind == "reject_always" && offers(func(other option) bool { return other.Kind == "reject_once" }):
		case k.abort != "" && o.ID == k.abort && goesOn:
		default:
			left = append(left, o)
		}
	}
	return left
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
		Options []option   `json:"options"`
		Meta    struct {
			Server    bool `json:"is_mcp_tool_approval"` // Codex: for a tool of a server
			JetBrains struct {
				Air struct {
					Permission struct {
						Why string `json:"description"`
					} `json:"permission"`
				} `json:"air"`
			} `json:"jetbrains"` // where the adapters of Claude Code and Codex put the reason, see tool.reason
		} `json:"_meta"`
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
		s.release(t)
		s.show(t)
		s.next(t, a)
		return nil
	}
	one := s.used(t, about.Call, true)
	s.showTo(t, one)
	a.about, one.asked = one, true
	options := about.Options
	if s.kind.planTool == "" || one.name != s.kind.planTool {
		options = s.kind.useful(options)
	}
	// Never one that the engine would remember, or that comes with more.
	yes := slices.IndexFunc(options, func(o option) bool { return o.Kind == "allow_once" })
	one.approval = about.Meta.Server
	own := slices.ContainsFunc(s.order.Servers, func(server Server) bool { return s.kind.own(server.Name, one) })
	if own && yes >= 0 {
		s.allow(t, a, options[yes])
		return nil
	}
	for _, o := range options {
		name := first(plain(o.Name, 120), map[bool]string{true: "No", false: "Yes"}[o.no()])
		if s.kind.abort != "" && o.ID == s.kind.abort {
			name = "No" // Marshal lets the engine go on, whatever its own words promise
		}
		a.add(name, selected(o.ID), o.no())
	}
	if !slices.ContainsFunc(options, option.no) {
		a.add("No", cancelled(), true)
	}
	a.reason = one.reason(about.Meta.JetBrains.Air.Permission.Why)
	if s.kind.planTool != "" && one.name == s.kind.planTool {
		a.plan = one.plan(about.Call.Content)
		s.put(t, a, planRequest(s.kind.title, a.plan))
		return nil
	}
	s.put(t, a, one.request(s.kind.title, s.order.Folder, s.titled(one, false), s.kind.plain))
	return nil
}

// allow says yes to a request for one of Marshal's own tools.
func (s *Session) allow(t *turn, a *ask, yes option) {
	a.about.runs = time.Now()
	s.client.Answer(a.id, selected(yes.ID), nil)
}

func (a *ask) add(name string, reply any, no bool) {
	a.choices = append(a.choices, Choice{ID: strconv.Itoa(len(a.choices) + 1), Name: name, No: no})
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
	t.tell(Event{Kind: Question, ID: id, Text: question, Reason: a.reason, Plan: a.plan, Choices: slices.Clone(a.choices)})
}

// withdraw answers the open requests that match, because nobody will choose.
func (s *Session) withdraw(match func(*ask) bool) {
	for id, a := range s.asks {
		if match(a) {
			delete(s.asks, id)
			if !a.after {
				s.client.Answer(a.id, a.withdrawn(), nil)
			}
		}
	}
}

// Answer gives the user's choice to the engine, and words that the user adds to it, if
// there are any. The error is a *Problem.
func (s *Session) Answer(question, choice, words string) error {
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
	if s.order.Advises && !a.no[i] && a.form == nil {
		return &Problem{Text: s.kind.title + " only advises here, so it gets no yes."}
	}
	delete(s.asks, question)
	if words = strings.TrimSpace(words); a.after {
		s.approved(t, a.no[i], words)
		return nil
	}
	if words != "" { // the protocol has no place for them in an answer
		about := ""
		if a.about != nil {
			about = s.words(a.about)
		} else {
			about = oneLine(a.form.Questions[len(a.chosen)].Text, 200)
		}
		t.words = true
		defer func() { t.noes = append(t.noes, "The user says about \""+about+"\": "+words) }()
	}
	reply := a.replies[i]
	if a.form != nil && !a.no[i] {
		if a.chosen = append(a.chosen, i); len(a.chosen) < len(a.form.Questions) {
			s.next(t, a)
			return nil
		}
		reply = formReply{Action: "accept", Content: a.form.Answer(a.chosen)}
	}
	t.waits = false
	if t.refused = a.no[i]; t.refused {
		switch {
		case a.about != nil:
			a.about.refused = true
			t.left = true
			t.noes = append(t.noes, "The user said no to this for now: "+s.words(a.about)+
				". It was not done. The user can change their mind: when they want it later, ask for it again.")
		case len(a.form.Questions[len(a.chosen)].Choices) == 0 && words != "":
		case len(a.form.Questions[len(a.chosen)].Choices) == 0:
			t.waits = true
		default:
			t.left = true
			t.noes = append(t.noes, "The user skipped your question.")
		}
	}
	if a.about != nil && !t.refused {
		a.about.runs = time.Now()
	}
	if !s.client.Answer(a.id, reply, nil) {
		return &Problem{Text: s.kind.title + " does not take the answer any more."}
	}
	s.await(t)
	return nil
}
