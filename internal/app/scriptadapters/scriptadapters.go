// Package scriptadapters lets the tests of other packages keep a script in the
// place of Claude Code or Codex: the script is reached over a stand-in adapter.
package scriptadapters

import (
	"context"
	"os"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest/cliagent"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// Use is the first call of TestMain. It ends the process as the adapter when the
// test binary was started as one. The governed edition has its own connection and
// keeps it.
func Use() {
	cliagent.Main()
	if settingscatalog.AdapterRequired {
		app.SetOwnAdaptersForTest(adapters{})
	}
}

type adapters struct{}

func (adapters) Wanted(string) bool { return true }

func (adapters) Adapter(_ context.Context, provider string, wish app.ACPAdapterWish) (*app.ACPAdapter, error) {
	self, err := os.Executable()
	return &app.ACPAdapter{Version: "1.0.0", Binary: self, Env: cliagent.Environment(provider, wish.CLI)}, err
}
