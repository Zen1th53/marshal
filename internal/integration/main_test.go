package integration

import (
	"os"
	"testing"

	"github.com/Zen1th53/marshal/internal/app/scriptadapters"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
)

func TestMain(m *testing.M) {
	scriptadapters.Use()
	if os.Getenv("MARSHAL_NO_USAGE_PROBES") == "" {
		// A runtime that holds the owner lock starts the provider metadata
		// check, which runs every provider CLI on PATH (--version, codex
		// login status). The lifecycle fixtures put metadata-only provider
		// doubles on PATH and count any other call as a failure, and no
		// test here may run a real CLI on a developer's machine.
		_ = os.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	}
	os.Exit(tmuxshim.Main(m))
}
