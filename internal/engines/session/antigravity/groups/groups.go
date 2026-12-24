package groups

import "strings"

// Usual are the groups that every account has as far as is known.
var Usual = []string{"Gemini", "Claude and GPT"}

// Of is the group of a model by its ID, and "" for a model that is not known. An account
// can have no limit of its own for Argon; its models then use that of Gemini.
func Of(model string) string {
	model = strings.ToLower(model)
	switch {
	case strings.HasPrefix(model, "gemini-4-argon"):
		return "Gemini 4 Argon"
	case strings.HasPrefix(model, "gemini"):
		return Usual[0]
	case strings.HasPrefix(model, "claude"), strings.HasPrefix(model, "gpt"):
		return Usual[1]
	}
	return ""
}
