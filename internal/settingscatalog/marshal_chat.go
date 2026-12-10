package settingscatalog

import (
	"fmt"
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
	maxModelNameLen    = 80
	modelNameRule      = "1 to 80 characters: letters, digits, dot (.), dash (-), underscore (_), slash (/), or colon (:), not starting with -"
	settingEffortNames = "minimal, low, medium, high, xhigh, max, ultra"
)

var settingEfforts = strings.Split(settingEffortNames, ", ")

func validSettingEffort(value string) bool {
	return slices.Contains(settingEfforts, strings.ToLower(value))
}

// validSettingModel reports whether value matches the model name syntax rule:
// 1 to 80 characters using letters, digits, dot, dash, underscore, slash, or
// colon, and not starting with a dash so a provider CLI never reads it as a
// flag.
func validSettingModel(value string) bool {
	if len(value) == 0 || len(value) > maxModelNameLen || value[0] == '-' {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '-', r == '_', r == '/', r == ':':
		default:
			return false
		}
	}
	return true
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
					return fmt.Errorf("%s needs a model name (%s), or default", key, modelNameRule)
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
