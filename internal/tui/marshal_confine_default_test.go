//go:build !governed

package tui

import (
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestDefaultCodexMarshalChatUsesReadOnlySandbox(t *testing.T) {
	for _, resume := range []bool{false, true} {
		var base []string
		if resume {
			base = marshalResumeArgs("codex", "session-id")
		}
		root := t.TempDir()
		args, _, dir, err := prepareMarshalLaunch("codex", root, base, "MARSHAL PROTOCOL", resume, marshal.RightsReadOnly)
		if err != nil {
			t.Fatal(err)
		}
		defer dir.remove()
		i := slices.Index(args, "-s")
		if i < 0 || i+1 >= len(args) || args[i+1] != "read-only" ||
			codexConfigOverrides(args, "sandbox_mode") || codexConfigOverrides(args, "default_permissions") {
			t.Fatalf("unexpected Codex chat sandbox options: %q", args)
		}
		argv := append([]string{"/usr/bin/codex"}, args...)
		got, err := confineMarshalCommand(t.Context(), "codex", root, marshal.RightsReadOnly, argv)
		if err != nil || !slices.Equal(got, argv) {
			t.Fatalf("unexpected outer chat sandbox: %q, %v", got, err)
		}
	}
}
