package acp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

const maxFields = 64 // fields of one form

// formReply is the answer to a form.
type formReply struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

// form is a request for answers. Its fields and questions have the same order.
type form struct {
	questions []chattransport.Question
	fields    []field
}

// field is one property of the form's schema.
type field struct {
	Type        string       `json:"type"`
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Format      string       `json:"format"`
	OneOf       []formOption `json:"oneOf"`
	Enum        []string     `json:"enum"`
	Items       formItems    `json:"items"`
	MinItems    *int         `json:"minItems"`
	MaxItems    *int         `json:"maxItems"`
	MinLength   *int         `json:"minLength"`
	MaxLength   *int         `json:"maxLength"`
	Pattern     string       `json:"pattern"`
	Minimum     *float64     `json:"minimum"`
	Maximum     *float64     `json:"maximum"`

	key    string
	own    *field         // takes the owner's own words instead of a choice
	values map[string]any // by the label that the owner sees; nil without choices
}

type formItems struct {
	AnyOf []formOption `json:"anyOf"`
	Enum  []string     `json:"enum"`
}

type formOption struct {
	Value       string `json:"const"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// question serves a request for answers.
func (g *generation) question(id, params json.RawMessage) *rpcError {
	var in struct {
		Mode      string `json:"mode"`
		SessionID string `json:"sessionId"`
		Call      string `json:"toolCallId"`
		Message   string `json:"message"`
		Schema    struct {
			Properties json.RawMessage `json:"properties"`
		} `json:"requestedSchema"`
	}
	if json.Unmarshal(params, &in) != nil || in.Mode != "" && in.Mode != "form" {
		return &rpcError{Code: codeInvalidParams, Message: "only a form can be asked"}
	}
	if !g.ready || in.SessionID != g.id {
		return &rpcError{Code: codeInvalidParams, Message: "unknown session"}
	}
	f, err := readForm(in.Message, in.Schema.Properties, g.s.options.OwnAnswer)
	if err != nil {
		return &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	g.closeText(&g.own)
	summary := in.Message
	if strings.TrimSpace(summary) == "" {
		summary = f.questions[0].Text
	}
	return g.wait(pendingAsk{id: slices.Clone(id), form: f}, chattransport.Observation{Call: in.Call, Questions: f.questions}, chattransport.PermissionAsk{
		ToolName: "question", Input: slices.Clone(params), Summary: chattransport.OneLine(summary, 160),
	})
}

// readForm makes a question of each field, in the order of the form. A form
// that cannot be shown whole is refused, since the owner would answer only a
// part of it.
func readForm(message string, properties json.RawMessage, own string) (*form, error) {
	unreadable := errors.New("unreadable form")
	d := json.NewDecoder(bytes.NewReader(properties))
	if open, err := d.Token(); err != nil || open != json.Delim('{') {
		return nil, unreadable
	}
	f := &form{}
	for d.More() {
		key, err := d.Token()
		var one field
		if err != nil || d.Decode(&one) != nil {
			return nil, unreadable
		}
		one.key, _ = key.(string)
		if slices.ContainsFunc(f.fields, func(other field) bool { return other.key == one.key }) {
			return nil, unreadable
		}
		if i := f.choiceOf(one, own); i >= 0 {
			f.fields[i].own = &one
			f.questions[i].FreeText = true
			continue
		}
		if len(f.fields) >= maxFields {
			return nil, errors.New("the form has too many fields")
		}
		q, err := one.question(message)
		if err != nil {
			return nil, err
		}
		f.fields, f.questions = append(f.fields, one), append(f.questions, q)
	}
	if len(f.fields) == 0 {
		return nil, errors.New("the form has no field")
	}
	return f, nil
}

// choiceOf finds the choice whose own answer this field takes, or -1.
func (f *form) choiceOf(one field, own string) int {
	choice, ok := strings.CutSuffix(one.key, own)
	if own == "" || !ok || one.Type != "string" || one.OneOf != nil || one.Enum != nil {
		return -1
	}
	return slices.IndexFunc(f.fields, func(other field) bool {
		return other.key == choice && other.Type != "boolean" && other.values != nil && other.own == nil
	})
}

func (f *field) question(message string) (chattransport.Question, error) {
	q := chattransport.Question{ID: f.key, Header: f.Title, Text: f.Description, Secret: f.Format == "password"}
	for _, text := range []string{f.Title, message, f.key} {
		if strings.TrimSpace(q.Text) == "" {
			q.Text = text
		}
	}
	options, enum := f.OneOf, f.Enum
	switch f.Type {
	case "string":
	case "array":
		q.Multiple = true
		options, enum = f.Items.AnyOf, f.Items.Enum
		if len(options)+len(enum) == 0 {
			return q, errors.New("a list without choices cannot be asked")
		}
	case "boolean":
		f.values = map[string]any{"Yes": true, "No": false}
		q.Options = []chattransport.QuestionOption{{Label: "Yes"}, {Label: "No"}}
		return q, nil
	case "number", "integer":
		q.FreeText = true
		return q, nil
	default:
		return q, errors.New("unknown type of a field")
	}
	for _, value := range enum {
		options = append(options, formOption{Value: value})
	}
	if options == nil {
		q.FreeText = true
		return q, nil
	}
	f.values = map[string]any{}
	for _, o := range options {
		label := o.Title
		if strings.TrimSpace(label) == "" {
			label = o.Value
		}
		if _, taken := f.values[label]; taken {
			label += " (" + o.Value + ")"
		}
		if _, taken := f.values[label]; taken || strings.TrimSpace(label) == "" {
			return q, errors.New("the choices of a field cannot be told apart")
		}
		f.values[label] = o.Value
		q.Options = append(q.Options, chattransport.QuestionOption{Label: label, Description: o.Description})
	}
	return q, nil
}

// answer puts the owner's answers into the fields. It refuses what the form
// does not take, because the agent would drop the whole answer.
func (f *form) answer(answers []chattransport.Answer) (any, error) {
	if err := chattransport.CheckAnswers(f.questions, answers); err != nil {
		return nil, err
	}
	content := map[string]any{}
	for i := range f.fields {
		one := &f.fields[i]
		given := answers[slices.IndexFunc(answers, func(a chattransport.Answer) bool { return a.Question == one.key })]
		if err := one.fill(content, given.Values); err != nil {
			name := f.questions[i].Header
			if name == "" {
				name = one.key
			}
			return nil, fmt.Errorf("%w: %s: %w", chattransport.ErrBadAnswer, chattransport.OneLine(name, 80), err)
		}
	}
	return formReply{Action: "accept", Content: content}, nil
}

func (f *field) fill(content map[string]any, values []string) error {
	if f.values == nil {
		value, err := f.words(values[0])
		content[f.key] = value
		return err
	}
	chosen, own := []any{}, []string{}
	for _, v := range values {
		if value, ok := f.values[v]; !ok {
			own = append(own, strings.TrimSpace(v))
		} else if !slices.Contains(chosen, value) {
			chosen = append(chosen, value)
		}
	}
	if len(own) > 0 {
		words, err := f.own.words(strings.Join(own, ", "))
		if err != nil {
			return err
		}
		content[f.own.key] = words
	}
	switch {
	case f.Type != "array":
		if len(chosen) > 0 {
			content[f.key] = chosen[0]
		}
		return nil
	case f.MinItems != nil && len(chosen) < *f.MinItems:
		return fmt.Errorf("choose at least %d", *f.MinItems)
	case f.MaxItems != nil && len(chosen) > *f.MaxItems:
		return fmt.Errorf("choose at most %d", *f.MaxItems)
	}
	content[f.key] = chosen
	return nil
}

// words reads the owner's own words as the type of the field.
func (f *field) words(text string) (any, error) {
	if f.Type == "string" {
		length := utf8.RuneCountInString(text)
		switch {
		case f.MinLength != nil && length < *f.MinLength:
			return nil, fmt.Errorf("it needs at least %d characters", *f.MinLength)
		case f.MaxLength != nil && length > *f.MaxLength:
			return nil, fmt.Errorf("it takes at most %d characters", *f.MaxLength)
		}
		// A pattern that only the agent can read is left to the agent.
		if pattern, err := regexp.Compile(f.Pattern); err == nil && !pattern.MatchString(text) {
			return nil, fmt.Errorf("it has to match %s", chattransport.OneLine(f.Pattern, 80))
		}
		return text, inFormat(f.Format, text)
	}
	text = strings.TrimSpace(text)
	number, err := strconv.ParseFloat(text, 64)
	var value any = number
	if f.Type == "integer" {
		var whole int64
		whole, err = strconv.ParseInt(text, 10, 64)
		number, value = float64(whole), whole
	}
	switch {
	case err != nil && f.Type == "integer":
		return nil, errors.New("it needs a whole number")
	case err != nil || math.IsNaN(number) || math.IsInf(number, 0):
		return nil, errors.New("it needs a number")
	case f.Minimum != nil && number < *f.Minimum:
		return nil, fmt.Errorf("the smallest number is %v", *f.Minimum)
	case f.Maximum != nil && number > *f.Maximum:
		return nil, fmt.Errorf("the largest number is %v", *f.Maximum)
	}
	return value, nil
}

// inFormat checks the formats that the protocol names. Any other is left to the
// agent.
func inFormat(format, text string) error {
	switch format {
	case "email":
		if a, err := mail.ParseAddress(text); err != nil || a.Address != text {
			return errors.New("it needs an e-mail address")
		}
	case "uri":
		if u, err := url.Parse(text); err != nil || !u.IsAbs() {
			return errors.New("it needs a whole address, such as https://example.com")
		}
	case "date":
		if _, err := time.Parse(time.DateOnly, text); err != nil {
			return errors.New("it needs a date, such as 2026-01-31")
		}
	case "date-time":
		if _, err := time.Parse(time.RFC3339, text); err != nil {
			return errors.New("it needs a date and time, such as 2026-01-31T09:30:00Z")
		}
	}
	return nil
}

var _ chattransport.Answerer = (*Session)(nil)
