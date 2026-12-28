package form

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

const maxFields = 32

// Form is what the engine asks. Its questions have the order of its fields.
type Form struct {
	Questions []Question
	fields    []field
}

// Question is one field. Without choices it wants words of the user's own, which
// one click cannot give.
type Question struct {
	Text    string
	Choices []string
}

type field struct {
	Type        string   `json:"type"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	OneOf       []option `json:"oneOf"`
	Enum        []string `json:"enum"`
	EnumNames   []string `json:"enumNames"` // an older way to name them
	Items       struct {
		AnyOf []option `json:"anyOf"`
		Enum  []string `json:"enum"`
	} `json:"items"`

	key    string
	values []any // in the order of the choices
}

type option struct {
	Value       string `json:"const"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// Read reads the form in the params of a request. own is the end of the name of
// a field that takes the user's own words beside the choice of another field.
// titles is the message over the forms in which the title is the question; in
// every other form that is the description.
func Read(params json.RawMessage, own, titles string) (*Form, error) {
	var in struct {
		Mode    string `json:"mode"`
		Message string `json:"message"`
		Schema  struct {
			Properties json.RawMessage `json:"properties"`
			Required   []string        `json:"required"`
		} `json:"requestedSchema"`
	}
	unreadable := errors.New("unreadable form")
	if json.Unmarshal(params, &in) != nil || in.Mode != "" && in.Mode != "form" {
		return nil, unreadable
	}
	d := json.NewDecoder(bytes.NewReader(in.Schema.Properties))
	if open, err := d.Token(); err != nil || open != json.Delim('{') {
		return nil, unreadable
	}
	var fields []field
	for d.More() {
		key, err := d.Token()
		var one field
		if err != nil || d.Decode(&one) != nil || len(fields) == maxFields {
			return nil, unreadable
		}
		one.key, _ = key.(string)
		fields = append(fields, one)
	}
	f := &Form{}
	hidden := false // a field for the user's own words is not shown
	for i := range fields {
		base, isOwn := strings.CutSuffix(fields[i].key, own)
		hidden = hidden || own != "" && isOwn && slices.ContainsFunc(fields, func(o field) bool { return o.key == base })
	}
	for _, one := range fields {
		choices := one.choices(hidden)
		if len(choices) == 0 && !slices.Contains(in.Schema.Required, one.key) {
			base, isOwn := strings.CutSuffix(one.key, own)
			if len(fields) > 1 && (!isOwn || slices.ContainsFunc(fields, func(o field) bool { return o.key == base })) {
				continue // it can stay empty
			}
		}
		f.fields = append(f.fields, one)
		f.Questions = append(f.Questions, Question{Choices: choices})
	}
	if len(f.fields) == 0 {
		return nil, unreadable
	}
	for i, one := range f.fields {
		text := one.Description
		switch {
		case in.Message == titles && titles != "":
			text = one.Title
		case len(f.fields) == 1 && text == "":
			text = in.Message
		case i == 0 && in.Message != "":
			text = in.Message + "\n" + first(text, one.Title)
		}
		f.Questions[i].Text = strings.TrimSpace(first(text, one.Title, in.Message, one.key))
	}
	return f, nil
}

func first(texts ...string) string {
	for _, text := range texts {
		if strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}

// choices names what can be chosen and fills in the values behind the names. The
// words beside a choice can point to a field that is hidden; then they are left
// out where they do.
func (f *field) choices(hidden bool) (labels []string) {
	options, enum := f.OneOf, f.Enum
	switch f.Type {
	case "boolean":
		f.values = []any{true, false}
		return []string{"Yes", "No"}
	case "array":
		options, enum = f.Items.AnyOf, f.Items.Enum
	}
	for i, value := range enum {
		o := option{Value: value}
		if len(f.EnumNames) == len(enum) {
			o.Title = f.EnumNames[i]
		}
		options = append(options, o)
	}
	for _, o := range options {
		label := first(o.Title, o.Value)
		if o.Description != "" && o.Description != label && !(hidden && strings.Contains(o.Description, "note field")) {
			label += " — " + o.Description
		}
		labels = append(labels, label)
		if f.Type == "array" {
			f.values = append(f.values, []any{o.Value}) // one click chooses one
		} else {
			f.values = append(f.values, o.Value)
		}
	}
	return labels
}

// Answer is the content of the reply when the choice with these numbers was made
// for each question. A skipped question has number -1.
func (f *Form) Answer(chosen []int) map[string]any {
	content := map[string]any{}
	for i, number := range chosen {
		if number != -1 {
			content[f.fields[i].key] = f.fields[i].values[number]
		}
	}
	return content
}
