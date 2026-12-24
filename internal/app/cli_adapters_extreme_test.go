//go:build !governed

package app

import (
	"context"
	"os"

	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest/cliagent"
)

// Many tests have a script in the place of Claude Code or Codex. They reach it
// over an adapter as everything does here: the test binary, which runs the script
// for each message.
func init() {
	cliagent.Main()
	SetOwnAdaptersForTest(scriptAdapters{})
}

type scriptAdapters struct{}

func (scriptAdapters) Wanted(string) bool { return true }

func (scriptAdapters) Adapter(_ context.Context, provider string, wish ACPAdapterWish) (*ACPAdapter, error) {
	self, err := os.Executable()
	return &ACPAdapter{Version: "1.0.0", Binary: self, Env: cliagent.Environment(provider, wish.CLI)}, err
}
