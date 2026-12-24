package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/proposalmcp"
)

// The answers of the planner, the reviewers, the final checker and the
// architecture roles have a fixed form. Over the ACP adapter the form goes into
// the prompt, and the answer is text. This file finds the answer in the text and
// holds it against the same schema.

// answerPrompt is a prompt with the form of its answer. The form comes last.
func answerPrompt(prompt, schema string) string {
	return prompt + "\n\nYour final reply is read by a program. It must be exactly one bare JSON object that matches the JSON schema below: each field with its exact spelling, all required fields, no other fields, no Markdown fences, no comment before or after it. Do not write files. Schema:\n" + schema
}

// answerIn returns the one JSON object in the text that fits the schema. Words
// around it do no harm; two different objects that fit leave open which one is
// meant.
func answerIn(text, schema string) (json.RawMessage, error) {
	var form map[string]any
	if err := json.Unmarshal([]byte(schema), &form); err != nil {
		return nil, fmt.Errorf("unreadable schema: %w", err)
	}
	var found json.RawMessage
	var wrong error // of the largest object that does not fit
	size := 0
	for at := 0; at < len(text); {
		next := strings.IndexByte(text[at:], '{')
		if next < 0 {
			break
		}
		at += next
		var raw json.RawMessage
		if json.NewDecoder(strings.NewReader(text[at:])).Decode(&raw) != nil {
			at++
			continue
		}
		err := fitsForm(raw, form)
		switch {
		case err == nil && found != nil && !sameJSON(string(found), raw):
			return nil, errors.New("the answer holds two different JSON objects that match the schema")
		case err == nil:
			found = raw
		case len(raw) > size:
			wrong, size = err, len(raw)
		}
		at += len(raw)
	}
	switch {
	case found != nil:
		return found, nil
	case wrong != nil:
		return nil, wrong
	case strings.TrimSpace(text) == "":
		return nil, errors.New("the answer is empty")
	}
	return nil, errors.New("the answer holds no complete JSON object")
}

func fitsForm(raw []byte, form map[string]any) error {
	var value any
	if err := proposalmcp.DecodeStrict(raw, &value); err != nil {
		return err // also a field that is there twice
	}
	return fits("the answer", value, form)
}

// formWords are the words of a JSON schema that fits knows.
var formWords = []string{"type", "properties", "required", "additionalProperties", "items", "enum", "anyOf", "minimum", "maxLength", "description"}

// fits holds a value against a schema. A word it does not know is an error, so
// that no rule is passed over.
func fits(at string, value any, form map[string]any) error {
	for word := range form {
		if !slices.Contains(formWords, word) {
			return fmt.Errorf("the schema of %s uses %q, which Marshal cannot check", at, word)
		}
	}
	if options, ok := form["anyOf"].([]any); ok {
		var errs []error
		for _, option := range options {
			o, _ := option.(map[string]any)
			err := fits(at, value, o)
			if err == nil {
				return nil
			}
			errs = append(errs, err)
		}
		if len(errs) == 0 {
			return fmt.Errorf("%s fits no form", at)
		}
		return fmt.Errorf("%s fits none of its %d forms; the first: %w", at, len(errs), errs[0])
	}
	if kind, _ := form["type"].(string); kind != "" && !isKind(value, kind) {
		return fmt.Errorf("%s must be of the type %s", at, kind)
	}
	if allowed, ok := form["enum"].([]any); ok && !slices.ContainsFunc(allowed, func(a any) bool { return a == value }) {
		var names []string
		for _, a := range allowed {
			names = append(names, fmt.Sprint(a))
		}
		return fmt.Errorf("%s must be one of: %s", at, boundedRedacted(strings.Join(names, ", "), 400))
	}
	switch v := value.(type) {
	case string:
		if most, ok := form["maxLength"].(float64); ok && utf8.RuneCountInString(v) > int(most) {
			return fmt.Errorf("%s is longer than %d characters", at, int(most))
		}
	case float64, json.Number:
		if least, ok := form["minimum"].(float64); ok && number(v) < least {
			return fmt.Errorf("%s is smaller than %v", at, least)
		}
	case []any:
		if item, ok := form["items"].(map[string]any); ok {
			for i, element := range v {
				if err := fits(fmt.Sprintf("%s[%d]", at, i), element, item); err != nil {
					return err
				}
			}
		}
	case map[string]any:
		return fitsFields(at, v, form)
	}
	return nil
}

func fitsFields(at string, object, form map[string]any) error {
	fields, _ := form["properties"].(map[string]any)
	required, _ := form["required"].([]any)
	for _, name := range required {
		if field, _ := name.(string); field != "" {
			if _, there := object[field]; !there {
				return fmt.Errorf("%s lacks the required field %q", at, field)
			}
		}
	}
	names := make([]string, 0, len(object))
	for name := range object {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		field, known := fields[name].(map[string]any)
		if !known {
			if form["additionalProperties"] == false {
				return fmt.Errorf("%s has the field %q, which the schema does not know", at, boundedRedacted(name, 80))
			}
			continue
		}
		if err := fits(at+"."+name, object[name], field); err != nil {
			return err
		}
	}
	return nil
}

func isKind(value any, kind string) bool {
	switch v := value.(type) {
	case string:
		return kind == "string"
	case bool:
		return kind == "boolean"
	case nil:
		return kind == "null"
	case []any:
		return kind == "array"
	case map[string]any:
		return kind == "object"
	case float64, json.Number:
		return kind == "number" || kind == "integer" && number(v) == math.Trunc(number(v))
	}
	return false
}

func number(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case json.Number:
		f, _ := v.Float64()
		return f
	}
	return math.NaN()
}
