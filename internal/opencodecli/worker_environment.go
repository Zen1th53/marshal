package opencodecli

import (
	"os"
	"path/filepath"
	"strings"
)

// WorkerEnvironment gives a fresh task process its own session database and
// runtime state while retaining the owner's OpenCode preferences and sign-in.
// Task workers start new sessions and Marshal captures their output directly.
func WorkerEnvironment(env []string) ([]string, func(), error) {
	parent := os.TempDir()
	// Leave room for the provider's socket name under the Unix socket path limit.
	if len(filepath.Join(parent, "marshal-oc-0123456789", "00000000-0000-0000-0000-000000000000.sock")) > 100 && filepath.IsAbs("/tmp") {
		parent = "/tmp"
	}
	dir, err := os.MkdirTemp(parent, "marshal-oc-")
	if err != nil {
		return nil, nil, err
	}
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "OPENCODE_DB", "OPENCODE_PTY_SOCKET_DIR", "XDG_STATE_HOME":
			continue
		}
		out = append(out, entry)
	}
	return append(out, "OPENCODE_DB=:memory:", "OPENCODE_PTY_SOCKET_DIR="+dir, "XDG_STATE_HOME="+dir), func() {
		_ = os.RemoveAll(dir)
	}, nil
}
