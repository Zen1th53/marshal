package tui

import (
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/redaction"
)

func containsMarshalProtocol(input string) bool { return constitution.ContainsMarshalProtocol(input) }

func hideMarshalProtocol(input string) string { return constitution.HideMarshalProtocol(input) }

// RedactContent scrubs sensitive content with the shared project helper.
func RedactContent(input string, knownSecrets []string) string {
	return redaction.RedactContent(hideMarshalProtocol(input), knownSecrets)
}

// providerDiagnostic applies the workspace's secrets as well as the
// shared provider scrub before a failure is displayed or saved.
func providerDiagnostic(text string, knownSecrets []string) string {
	return redaction.Private(RedactContent(redaction.StripDiagnosticControls(text), knownSecrets))
}

func redactRetainedEvidence(input string) string {
	return redaction.Private(constitution.RedactMarshalProtocolExcerpts(input))
}

// redactChatText is what persisted chat text keeps: the shared content
// scrub, then every value a secret detector recognizes replaced by
// redaction.Marker. A key typed in the chat is never written verbatim to the
// stream or the chat tail.
func redactChatText(input string, knownSecrets []string) string {
	return redaction.RedactAll(RedactContent(input, knownSecrets))
}
