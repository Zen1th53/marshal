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
