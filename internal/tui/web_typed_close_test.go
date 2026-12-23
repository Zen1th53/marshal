//go:build linux

package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// /marshal check and /marshal close typed on the page are Marshal's to answer,
// also when no button offers the step: the agent never gets them, and the owner
// reads why nothing started.
func TestStepsTypedOnThePageWithoutAButton(t *testing.T) {
	for _, mode := range []marshal.WorkMode{marshal.WorkModeManual, marshal.WorkModeAuto} {
		for _, text := range []string{"/marshal close", "/marshal check"} {
			t.Run(string(mode)+text, func(t *testing.T) {
				w, _ := realControlWorkspace(t, "SESSION-typed-step", false)
				setWorkModeQuietly(t, w, mode)
				res, request, handled := w.webSentence(text)
				if !handled || request != "" || res.Status != "refused" || strings.TrimSpace(res.Text) == "" {
					t.Fatalf("%+v, request %q, handled %v", res, request, handled)
				}
				if auto := strings.Contains(res.Text, "needs Manual work mode"); auto != (mode == marshal.WorkModeAuto) {
					t.Errorf("says %q", res.Text)
				}
			})
		}
	}
}
