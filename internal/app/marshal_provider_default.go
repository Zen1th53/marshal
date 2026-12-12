//go:build governed

package app

func marshalStructuredResultPrompt(_, prompt, _ string) string { return prompt }

func MarshalProviders() []string { return []string{"codex", "claude", "agy"} }
