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

// The launcher's MARSHAL_CLOUD_ENDPOINT=off, MARSHAL_NO_UPDATE_CHECK and
// MARSHAL_WEB_OPEN=0 (macOS trial: the browser wording said "opened") reach
// the control centre when it starts. Without -e a tmux server already
// running starts the child with its own environment.
func TestControlCentreLaunchCarriesLauncherOptOuts(t *testing.T) {
	if strings.Join(tmux.LauncherEnvKeys, ",") != cloud.EnvEndpoint+","+update.DisableEnv+","+tmux.WebOpenEnv+","+tmux.RoleTurnTimeoutEnv+",CODEX_HOME" {
		t.Fatalf("tmux.LauncherEnvKeys = %v, want the cloud endpoint, update-check and browser opt-outs, the role turn limit, and CODEX_HOME", tmux.LauncherEnvKeys)
	}
	stubLiveCentre(t)
	dir := t.TempDir()
	logFile := filepath.Join(dir, "tmux_argv.log")
	fake := filepath.Join(dir, "tmux")
	script := fmt.Sprintf(`#!/bin/sh
echo "$@" >> %q
case "$1" in
  has-session) exit 1 ;;
  *) exit 0 ;;
esac
`, logFile)
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(fake)
	defer tmux.ResetBinaryPath()
	t.Setenv("TMUX", "")
	t.Setenv("MARSHAL_TEST_FORCE_TMUX_LAUNCH", "1")
	t.Setenv(cloud.EnvEndpoint, "off")
	t.Setenv(update.DisableEnv, "1")
	t.Setenv(tmux.WebOpenEnv, "0")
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
		if strings.HasPrefix(line, "new-session"+" ") {
			if !strings.Contains(line, " -e MARSHAL_CLOUD_ENDPOINT=off -e MARSHAL_NO_UPDATE_CHECK=1 -e MARSHAL_WEB_OPEN=0 ") {
				t.Fatalf("%s did not carry the launcher's opt-outs:\n%s", "new-session", line)
			}
			return
		}
	}
	t.Fatalf("no %s call:\n%s", "new-session", data)
}
