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
	reservedModelName  = "invalid"
	settingEffortNames = "minimal, low, medium, high, xhigh, max, ultra"
)

var settingEfforts = strings.Split(settingEffortNames, ", ")

func validSettingEffort(value string) bool {
	return slices.Contains(settingEfforts, strings.ToLower(value))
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
		if key == MarshalEffortKey {
			d.Values = settingEfforts
		}
		d.get = func(s marshal.Settings) string { return *ptr(&s) }
		d.set = func(s *marshal.Settings, raw string) error {
			v := strings.TrimSpace(raw)
			if v == "" || strings.EqualFold(v, "default") || v == marshalChatDefault {
				*ptr(s) = ""
				return nil
			}
			switch {
			case key == MarshalEffortKey:
				if !validSettingEffort(v) {
					return fmt.Errorf("%s needs one of %s, or default", key, settingEffortNames)
				}
			case strings.EqualFold(v, reservedModelName):
				return fmt.Errorf("%s: %q is a reserved model name", key, v)
			case !marshal.ValidMarshalChatValue(v):
				return fmt.Errorf("%s needs one model name (up to 128 characters using letters, digits and . _ : / - [ ]), or default", key)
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
