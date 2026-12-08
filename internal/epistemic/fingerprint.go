package epistemic

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

var (
	timestampRegex  = regexp.MustCompile(`\d{4}-\d{2}-\d{2}[T\s]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?`)
	hexAddressRegex = regexp.MustCompile(`0x[0-9a-fA-F]+`)
)

// FingerprintOf returns the fingerprint and normalized text of a failure. It
// is a pure function of the failure text, so a fingerprint can be recomputed
// from any durably recorded failure reason.
func FingerprintOf(rawError string) (string, string) {
	norm := normalizeError(rawError)
	h := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(h[:16]), norm
}

func normalizeError(raw string) string {
	s := strings.TrimSpace(raw)
	s = timestampRegex.ReplaceAllString(s, "[TIMESTAMP]")
	s = hexAddressRegex.ReplaceAllString(s, "[ADDR]")
	// Collapse multiple spaces/newlines
	lines := strings.Split(s, "\n")
	var cleaned []string
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	return strings.Join(cleaned, "\n")
}
