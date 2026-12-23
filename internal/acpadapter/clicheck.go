package acpadapter

import (
	"context"
	"path/filepath"
)

// findCLI returns the user's own provider program when the adapter works with
// its version. binary is the one Marshal uses already; without it the PATH
// decides.
func (m *Manager) findCLI(ctx context.Context, a Adapter, binary string) (string, error) {
	if !filepath.IsAbs(binary) {
		binary = m.lookPath(a.CLI)
	}
	if binary == "" {
		return "", &Problem{Reason: NoCLI, Adapter: a}
	}
	out, _ := m.ask(ctx, binary, "--version")
	if err := ctx.Err(); err != nil {
		return "", err
	}
	version := versionNumber.FindString(out)
	if version == "" {
		return "", &Problem{Reason: CLIUnreadable, Adapter: a}
	}
	if older(version, a.MinCLI) {
		return "", &Problem{Reason: CLITooOld, Adapter: a, Found: version}
	}
	return binary, nil
}
