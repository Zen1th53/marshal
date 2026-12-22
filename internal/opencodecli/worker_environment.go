package opencodecli

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/isolatedhome"
)

// WorkerEnvironment gives each worker private runtime state and a PTY socket.
// Both versions keep sessions in the configured database. OpenCode 2.x also
// uses it to persist credential refreshes.
func WorkerEnvironment(env []string) ([]string, func(), error) {
	parent := os.TempDir()
	// Leave room for the provider's socket name under the Unix socket path limit.
	if len(filepath.Join(parent, "marshal-oc-0123456789", "00000000-0000-0000-0000-000000000000.sock")) > 100 && filepath.IsAbs("/tmp") {
		short, err := isolatedhome.Prepare("/tmp")
		if err != nil {
			return nil, nil, err
		}
		parent = short
	}
	dir, err := os.MkdirTemp(parent, "marshal-oc-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if key == "OPENCODE_PTY_SOCKET_DIR" || key == "XDG_STATE_HOME" {
			continue
		}
		out = append(out, entry)
	}
	out = append(out, "OPENCODE_PTY_SOCKET_DIR="+dir, "XDG_STATE_HOME="+dir)
	return out, cleanup, nil
}
