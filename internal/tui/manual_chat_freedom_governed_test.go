//go:build governed

package tui

import (
	"context"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The governed edition keeps its Manual gates: the chat is never freed, the
// launch stays confined and the plan-only guard still watches.
func TestGovernedManualChatStaysConfined(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "SESSION-governed-manual")
	ctx := t.Context()
	setWorkModeQuietly(t, w, marshal.WorkModeManual)
	if w.manualChatFree(ctx) || w.marshalChatPolicy(ctx).ManualFree {
		t.Fatal("governed Manual freed the Marshal chat")
	}
	args, err := w.confineWorkspaceMarshalChat(ctx, "claude", t.TempDir(), []string{"Hello."})
	if err != nil {
		t.Fatal(err)
	}
	if !mfPair(args, "--permission-mode", "manual") {
		t.Fatalf("governed Manual Claude chat lost its confinement: %q", args)
	}
	for _, surface := range []marshalBoundarySurface{surfaceWorkspaceNativeLaunch, surfacePermissionAdapter} {
		d := evaluateMarshalConfinement(marshalConfinementRequest{Surface: surface, Provider: "claude", Rights: marshal.RightsReadOnly, ManualFree: true, ExplicitOperatorGrant: true, ToolName: "Bash", Command: "git commit -am x"})
		if d.Mechanism == confinementManualOwn {
			t.Fatalf("governed %s honoured ManualFree: %+v", surface, d)
		}
	}
	w.chat.mu.Lock()
	w.chat.tr = &governedNoopTransport{}
	w.chat.mu.Unlock()
	t.Cleanup(func() {
		w.chat.mu.Lock()
		w.chat.tr = nil
		w.chat.mu.Unlock()
	})
	files := map[string]guardEntry{}
	w.guardSource = func(context.Context) (guardSnapshot, error) {
		snap := guardSnapshot{top: "/p", files: map[string]guardEntry{}}
		for k, v := range files {
			snap.files[k] = v
		}
		return snap, nil
	}
	var told []string
	w.guardTell = func(text string) { told = append(told, text) }
	w.guardLook(ctx)
	files["main.go"] = guardEntry{status: " M", stamp: "1"}
	w.guardLook(ctx)
	if w.guardAlertNow() == nil || len(told) != 1 {
		t.Fatalf("governed Manual guard stood down: alert %v, told %q", w.guardAlertNow(), told)
	}
}

type governedNoopTransport struct{ chattransport.Transport }

func (governedNoopTransport) Close() error { return nil }
