package providers

import (
	"slices"
	"strings"
	"unicode"
)

// StrongModelRejection is empty for a model eligible for automatic work.
// Catalog tier takes precedence. The fallback recognizes known model
// families and rejects unclassified models until their strength is known.
func StrongModelRejection(m Model) string {
	switch m.Tier {
	case TierStrong:
		return ""
	case TierWeak:
		return "the provider catalog marks it as a weak or free model"
	}
	words := func(name string) []string {
		return strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		})
	}
	for _, word := range words(m.ID + " " + m.Name) {
		if slices.Contains([]string{"free", "flash", "mini", "lite", "light", "nano", "haiku", "small", "micro", "fast", "hydrogen", "economy", "turbo", "air", "instant", "compact", "distill", "previewfree"}, word) {
			return word + " tier is for advice only"
		}
	}
	_, id, qualified := strings.Cut(strings.ToLower(m.ID), "/")
	if !qualified {
		id = strings.ToLower(m.ID)
	}
	switch {
	case slices.Contains([]string{"opus", "sonnet", "fable", "o1", "o3"}, id),
		strings.HasPrefix(id, "claude-opus-"), strings.HasPrefix(id, "claude-sonnet-"), strings.HasPrefix(id, "claude-fable-"),
		strings.HasPrefix(id, "gpt-5"), strings.HasPrefix(id, "gpt-6"),
		strings.HasPrefix(id, "deepseek-v3"), strings.HasPrefix(id, "deepseek-v4"), strings.HasPrefix(id, "deepseek-r1"),
		strings.HasPrefix(id, "kimi-k2"), strings.HasPrefix(id, "glm-5"), strings.HasPrefix(id, "qwen3-max"),
		strings.HasPrefix(id, "gemini-") && slices.ContainsFunc(words(id), func(word string) bool {
			return slices.Contains([]string{"pro", "neon", "argon", "carbon"}, word)
		}):
		return ""
	}
	return "its strength could not be confirmed"
}

type ModelTier string

const (
	TierStrong ModelTier = "strong"
	TierWeak   ModelTier = "weak"
)

// describedModelTier reads explicit tier wording when the catalog provides it.
func describedModelTier(description string) ModelTier {
	description = strings.ToLower(description)
	for _, label := range []string{"free model", "smaller model", "lightweight model", "small model"} {
		if strings.Contains(description, label) {
			return TierWeak
		}
	}
	for _, label := range []string{"flagship model", "most capable model"} {
		if strings.Contains(description, label) {
			return TierStrong
		}
	}
	return ""
}
