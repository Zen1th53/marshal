package opencodecli

import (
	"os"
	"path/filepath"
	"strings"
)

// WorkerEnvironment gives each worker private runtime state and a PTY socket.
// OpenCode 2.x stores sessions and credentials in one database. Standalone
// workers each start a new session and use the owner's database so OpenCode
// can persist credential refreshes. OpenCode 1.x keeps credentials separately.
func WorkerEnvironment(env, args []string) ([]string, func(), error) {
	parent := os.TempDir()
	// Leave room for the provider's socket name under the Unix socket path limit.
	if len(filepath.Join(parent, "marshal-oc-0123456789", "00000000-0000-0000-0000-000000000000.sock")) > 100 && filepath.IsAbs("/tmp") {
		parent = "/tmp"
	}
	dir, err := os.MkdirTemp(parent, "marshal-oc-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	standalone := hasArg(args, "--standalone")
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "OPENCODE_PTY_SOCKET_DIR", "XDG_STATE_HOME":
			continue
		case "OPENCODE_DB":
			if !standalone {
				continue
			}
		}
		out = append(out, entry)
	}
	if !standalone {
		out = append(out, "OPENCODE_DB="+filepath.Join(dir, "opencode.db"))
	}
	out = append(out, "OPENCODE_PTY_SOCKET_DIR="+dir, "XDG_STATE_HOME="+dir)
	return out, cleanup, nil
}
