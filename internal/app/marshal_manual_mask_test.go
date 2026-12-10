package app

import (
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// Parsers read worker text that Manual now stores masked: the verdicts of the
// existing fixtures must not change.
func TestProviderParsersAgreeOnMaskedFixtures(t *testing.T) {
	now := time.Now()
	texts := append([]string{"429 quota exhausted"}, workerAuthFixtures...)
	for _, name := range []string{"probe-verbose-json.json", "probe-stream-json.jsonl"} {
		texts = append(texts, string(claudeProbeFixture(t, name)))
	}
	for _, text := range texts {
		masked := redaction.Private(text)
		if isProviderAuthFailure(text) != isProviderAuthFailure(masked) {
			t.Errorf("auth verdict flipped for %.60q", text)
		}
		limited, _, delay := classifyProviderLimitAt(errors.New(text), marshal.HandIn{}, nil, now)
		maskedLimited, _, maskedDelay := classifyProviderLimitAt(errors.New(masked), marshal.HandIn{}, nil, now)
		if limited != maskedLimited || delay != maskedDelay {
			t.Errorf("limit verdict flipped for %.60q", text)
		}
	}
}
