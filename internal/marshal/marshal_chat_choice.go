package marshal

import "strings"

// marshalChatChoice is the owner's choice of the Marshal's own model and
// effort: what the Marshal chat (the planner) is started with. It is not the
// workers' model. The choice is made for one provider and applies only while
// that provider is the Marshal; for any other provider it reads as no choice.
type marshalChatChoice struct {
	MarshalModel         string `json:"marshal_model,omitempty"`
	MarshalEffort        string `json:"marshal_effort,omitempty"`
	MarshalModelProvider string `json:"marshal_model_provider,omitempty"`
}

// MarshalChatChoice is the owner's model and effort for the Marshal chat on
// provider; both are "" when the owner chose none for that provider.
func (s Settings) MarshalChatChoice(provider string) (model, effort string) {
	id := CanonicalProviderID(provider)
	if id == "" || id != s.MarshalModelProvider {
		return "", ""
	}
	return s.MarshalModel, s.MarshalEffort
}

// BindMarshalChatChoice makes provider the one the choice is for. A choice
// made for another provider is dropped: its model and effort are not this
// provider's.
func (s *Settings) BindMarshalChatChoice(provider string) {
	id := CanonicalProviderID(provider)
	if id == s.MarshalModelProvider {
		return
	}
	s.MarshalModel, s.MarshalEffort, s.MarshalModelProvider = "", "", id
}

// ValidMarshalChatValue reports whether v can be passed to a provider CLI as
// a model or effort value: one short word that is never read as a flag. Which
// models and efforts exist is the installed CLI's answer, checked where the
// owner sets the value.
func ValidMarshalChatValue(v string) bool {
	if v == "" || len(v) > 128 {
		return false
	}
	for i, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case i > 0 && strings.ContainsRune("._:/-[]", r):
		default:
			return false
		}
	}
	return true
}
