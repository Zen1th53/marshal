package opencodecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AuthCommand runs an OpenCode credential transfer command with private I/O.
type AuthCommand func(ctx context.Context, dir string, args, env []string, stdin []byte) (stdout, stderr []byte, err error)

// WorkerEnvironment gives a fresh task process its own session database and
// runtime state. Standalone workers import only the selected provider's sign-in.
func WorkerEnvironment(ctx context.Context, env, args []string, model string, runAuth AuthCommand) ([]string, func(), error) {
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
		case "OPENCODE_DB", "OPENCODE_PTY_SOCKET_DIR", "XDG_STATE_HOME":
			continue
		case "XDG_DATA_HOME":
			if standalone {
				continue
			}
		}
		out = append(out, entry)
	}
	out = append(out, "OPENCODE_DB="+filepath.Join(dir, "opencode.db"), "OPENCODE_PTY_SOCKET_DIR="+dir, "XDG_STATE_HOME="+dir)
	if standalone {
		// A fresh 2.x database otherwise imports every legacy entry from the
		// owner's data directory before the selected integration is imported.
		out = append(out, "XDG_DATA_HOME="+filepath.Join(dir, "data"))
		if provider, _, ok := strings.Cut(model, "/"); ok && provider != "" {
			if err := seedWorkerAuth(ctx, dir, provider, env, out, runAuth); err != nil {
				cleanup()
				return nil, nil, err
			}
		}
	}
	return out, cleanup, nil
}

func seedWorkerAuth(ctx context.Context, dir, provider string, source, target []string, run AuthCommand) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	authEnv := func(env []string) []string {
		return append(append([]string(nil), env...),
			"OPENCODE_CONFIG_CONTENT={}", "OPENCODE_DISABLE_PROJECT_CONFIG=1",
			"OPENCODE_DISABLE_MODELS_FETCH=1", "OPENCODE_DISABLE_AUTOUPDATE=1")
	}
	exportEnv := append(authEnv(source), "OPENCODE_PTY_SOCKET_DIR="+dir, "XDG_STATE_HOME="+dir)
	exported, stderr, err := run(ctx, dir, []string{"auth", "export", "--standalone", "--", provider}, exportEnv, nil)
	if err != nil {
		// Custom or environment-only providers need no stored integration.
		if strings.TrimSpace(string(stderr)) == "Integration not found: "+provider {
			return nil
		}
		return errors.Join(errors.New("OpenCode auth export failed"), ctx.Err())
	}
	defer clear(exported)
	var credentials []json.RawMessage
	if err := json.Unmarshal(bytes.TrimSpace(exported), &credentials); err != nil {
		return errors.New("OpenCode auth export returned invalid credentials")
	}
	if len(credentials) == 0 {
		return nil
	}
	if _, _, err = run(ctx, dir, []string{"auth", "import", "--standalone"}, authEnv(target), exported); err != nil {
		return errors.Join(errors.New("OpenCode auth import failed"), ctx.Err())
	}
	return nil
}
