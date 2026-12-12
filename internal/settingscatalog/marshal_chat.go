package settingscatalog

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The Marshal's own model and effort: what the Marshal chat (the planner) is
// started with. They are not the workers' model.
const (
	MarshalModelKey  = "marshal-model"
	MarshalEffortKey = "marshal-effort"
	// marshalChatDefault is the value shown, and accepted, for no choice.
	marshalChatDefault = "provider default"
	modelNamePattern   = `^[A-Za-z0-9._/:][A-Za-z0-9._/:-]{0,79}$`
	modelNameRule      = "1 to 80 characters: letters, digits, dot (.), dash (-), underscore (_), slash (/), or colon (:), not starting with -"
	marshalModelError  = MarshalModelKey + " needs a model name (" + modelNameRule + "), or default"
	settingEffortNames = "minimal, low, medium, high, xhigh, max, ultra"
)

// MarshalChoiceKey is the Web Board's one row for the Marshal's own model and
// effort. It is not a catalogue row: its value is "<model> <effort>", each
// half a name or default, and one change saves both or neither.
const MarshalChoiceKey = "marshal-choice"

// ParseMarshalChoice splits a MarshalChoiceKey value. A half that is
// default returns "" (back to the provider's own).
func ParseMarshalChoice(value string) (model, effort string, err error) {
	parts := strings.Fields(value)
	if len(parts) != 2 {
		return "", "", fmt.Errorf("the Marshal's choice is one model and one effort, each a name or default")
	}
	model, effort = parts[0], strings.ToLower(parts[1])
	if strings.EqualFold(model, "default") {
		model = ""
	} else if !validSettingModel(model) {
		return "", "", fmt.Errorf("the model needs a model name (%s), or default", modelNameRule)
	}
	if effort == "default" {
		effort = ""
	} else if !validSettingEffort(effort) {
		return "", "", fmt.Errorf("the effort needs one of %s, or default", settingEffortNames)
	}
	return model, effort, nil
}

var settingEfforts = strings.Split(settingEffortNames, ", ")
var settingModelPattern = regexp.MustCompile(modelNamePattern)

// ModelInputRule describes the Marshal model syntax and its default alias.
type ModelInputRule struct {
	Pattern      string `json:"pattern"`
	Message      string `json:"message"`
	DefaultAlias string `json:"defaultAlias"`
}

// MarshalModelInputRule gives clients the catalogue's Marshal model rule.
func MarshalModelInputRule() ModelInputRule {
	return ModelInputRule{Pattern: modelNamePattern, Message: marshalModelError, DefaultAlias: marshalChatDefault}
}

func validSettingEffort(value string) bool {
	return slices.Contains(settingEfforts, strings.ToLower(value))
}

// validSettingModel reports whether value matches the model name syntax rule:
// 1 to 80 characters using letters, digits, dot, dash, underscore, slash, or
// colon, and not starting with a dash so a provider CLI never reads it as a
// flag.
func validSettingModel(value string) bool {
	return settingModelPattern.MatchString(value)
}

// marshalChatFields checks model syntax and known effort names. The Board
// checks which choices the installed provider offers before it saves.
func marshalChatFields() []Descriptor {
	field := func(key, what string, ptr func(*marshal.Settings) *string) Descriptor {
		d := Descriptor{
			Key:      key,
			Label:    key,
			Kind:     "text",
			Default:  marshalChatDefault,
			Editions: []string{"default", "governed"},
			Scope:    "project",
			Applies:  "next Marshal chat start",
			Help:     "The " + what + " the Marshal chat (the planner) is started with, for the provider that is the Marshal; not the workers' " + what + ". Set it on the Board (/marshal settings " + key + " <value>, or m), where it is checked against what that provider offers; default returns to the provider's own. A running chat keeps what it started with.",
		}
		d.get = func(s marshal.Settings) string { return *ptr(&s) }
		d.set = func(s *marshal.Settings, raw string) error {
			v := strings.TrimSpace(raw)
			if v == "" || strings.EqualFold(v, "default") || v == marshalChatDefault {
				*ptr(s) = ""
				return nil
			}
			switch key {
			case MarshalEffortKey:
				if !validSettingEffort(v) {
					return fmt.Errorf("%s needs one of %s, or default", key, settingEffortNames)
				}
			default:
				if !validSettingModel(v) {
					return errors.New(marshalModelError)
				}
			}
			*ptr(s) = v
			return nil
		}
		return d
	}
	return []Descriptor{
		field(MarshalModelKey, "model", func(s *marshal.Settings) *string { return &s.MarshalModel }),
		field(MarshalEffortKey, "effort", func(s *marshal.Settings) *string { return &s.MarshalEffort }),
	}
}

// marshalChatEffective is the value shown for one of the two keys: the
// owner's choice, or that the provider's default applies.
func marshalChatEffective(s marshal.Settings, key string) (string, bool) {
	switch key {
	case MarshalModelKey:
		if s.MarshalModel != "" {
			return s.MarshalModel, true
		}
	case MarshalEffortKey:
		if s.MarshalEffort != "" {
			return s.MarshalEffort, true
		}
	default:
		return "", false
	}
	return marshalChatDefault, true
}
