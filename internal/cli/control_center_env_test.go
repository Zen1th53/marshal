package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/update"
)

// The launcher's MARSHAL_CLOUD_ENDPOINT=off and MARSHAL_NO_UPDATE_CHECK reach
// the control centre in every way it starts: a new session, a new window in a
// session whose control centre is gone, and a respawn of a dead one. Without
// -e a tmux server already running starts the child with its own environment.
func TestControlCentreLaunchCarriesLauncherOptOuts(t *testing.T) {
	if strings.Join(tmux.LauncherEnvKeys, ",") != cloud.EnvEndpoint+","+update.DisableEnv {
		t.Fatalf("tmux.LauncherEnvKeys = %v, want the cloud endpoint and update-check opt-outs", tmux.LauncherEnvKeys)
	}
	for _, tc := range []struct {
		name, hasSession, windows, dead, verb string
	}{
		{"new session", "exit 1", "", "0 0", "new-session"},
		{"missing window", "exit 0", "", "0 0", "new-window"},
		{"dead window", "exit 0", "marshal", "1 1", "respawn-window"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			logFile := filepath.Join(dir, "tmux_argv.log")
			fake := filepath.Join(dir, "tmux")
			script := fmt.Sprintf(`#!/bin/sh
echo "$@" >> %q
case "$1" in
  has-session) %s ;;
  list-windows) [ -n %q ] && printf '%%s\n' %q; exit 0 ;;
  display-message) echo %q; exit 0 ;;
  *) exit 0 ;;
esac
`, logFile, tc.hasSession, tc.windows, tc.windows, tc.dead)
			if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			tmux.SetBinaryPath(fake)
			defer tmux.ResetBinaryPath()
			t.Setenv("TMUX", "")
			t.Setenv("MARSHAL_TEST_FORCE_TMUX_LAUNCH", "1")
			t.Setenv(cloud.EnvEndpoint, "off")
			t.Setenv(update.DisableEnv, "1")
			repo := cliRepo(t)
			var stdout, stderr bytes.Buffer
			if code := Execute(context.Background(), repo.Path(), []string{"init"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
				t.Fatalf("init: %s", stderr.String())
			}
			if code := Execute(context.Background(), repo.Path(), []string{"tui"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
				if strings.Contains(stderr.String(), "Sandbox isolation is not available") {
					// The governed edition opens only where its worker
					// sandbox exists (Linux); the launch never reaches tmux.
					t.Skip("governed launch needs worker sandbox isolation on this host")
				}
				t.Fatalf("tui: code=%d %s", code, stderr.String())
			}
			data, err := os.ReadFile(logFile)
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range strings.Split(string(data), "\n") {
				if strings.HasPrefix(line, tc.verb+" ") {
					if !strings.Contains(line, " -e MARSHAL_CLOUD_ENDPOINT=off -e MARSHAL_NO_UPDATE_CHECK=1 ") {
						t.Fatalf("%s did not carry the launcher's opt-outs:\n%s", tc.verb, line)
					}
					return
				}
			}
			t.Fatalf("no %s call:\n%s", tc.verb, data)
		})
	}
}
