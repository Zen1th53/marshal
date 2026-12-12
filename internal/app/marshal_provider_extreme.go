//go:build !governed

package app

func MarshalProviders() []string { return []string{"codex", "claude", "agy", "opencode"} }

// The native AGY CLI accepts --json-schema, but the model can still answer as
// Markdown with a different field convention. Send the exact contract in the
// model's prompt as well. Invalid results remain refused; this creates neither
// an execution grant nor a retry and never rewrites a received verdict.
func marshalStructuredResultPrompt(provider, prompt, schema string) string {
	if provider != "agy" {
		return prompt
	}
	return prompt + "\nReturn exactly one bare JSON object matching the following schema. Use each field's exact spelling and case; do not rename fields, use snake_case aliases, add Markdown fences, commentary, or extra objects. Schema:\n" + schema
}
