//go:build !governed

package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestWorkerReasonMasksQuotedFlagValue(t *testing.T) {
	h := marshal.HandIn{Claims: []string{`I could not run tool --token "alpha\"bravo"`}}
	for name, got := range map[string]string{"reason": workerReason(h), "blocker": workerScopeBlocker(marshal.HandIn{Claims: []string{`Permission denied: tool --token "alpha\"bravo"`}})} {
		if !strings.Contains(got, "--token [redacted]") || strings.Contains(got, "bravo") {
			t.Errorf("%s = %q", name, got)
		}
	}
}
