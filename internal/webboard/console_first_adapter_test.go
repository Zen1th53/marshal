package webboard

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// TestConsoleFirstAdapter runs the first-use adapter in Node against this live
// server. Each step the page asks for changes the Board the server projects;
// the page then reads the real frame with its own request code from app.js.
func TestConsoleFirstAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	engine := func(provider string, state vm.LimitState) vm.ProviderLimits {
		return vm.ProviderLimits{Provider: provider, Dispatch: true, State: state,
			Account: "private-account", Reason: "private-diagnostic"}
	}
	fresh := func(project string, limits ...vm.ProviderLimits) vm.Board {
		b := vm.Board{Screen: vm.ScreenReady, Limits: limits}
		b.Top.Project = project
		return b
	}
	onlyOpenCode := []vm.ProviderLimits{engine("claude", vm.LimitNotInstalled), engine("codex", vm.LimitNotInstalled),
		engine("agy", vm.LimitNotSignedIn), engine("opencode", vm.LimitUsable)}
	installed := []vm.ProviderLimits{engine("claude", vm.LimitUsable), engine("codex", vm.LimitNotInstalled),
		engine("agy", vm.LimitNotSignedIn), engine("opencode", vm.LimitUsable)}
	running := fresh("demo", installed...)
	running.Screen, running.Top.Run = vm.ScreenRunning, "RUN-1"
	finished := fresh("demo", installed...)
	finished.LastRun = true
	boards := map[string]vm.Board{
		"no-data":       fresh("demo"),
		"only-opencode": fresh("demo", onlyOpenCode...),
		"installed":     fresh("demo", installed...),
		"running":       running,
		"finished":      finished,
		"other-project": fresh("other", installed...),
		"all-ready":     fresh("demo", engine("claude", vm.LimitUsable), engine("codex", vm.LimitUsable)),
		"checking":      fresh("demo", engine("claude", vm.LimitNotChecked), engine("codex", vm.LimitNotChecked)),
	}

	var current atomic.Pointer[vm.Board]
	current.Store(new(vm.Board))
	s, err := Start(func() vm.Board { return *current.Load() }, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/console-first-adapter.cjs")
	cmd.Env = append(os.Environ(), "MARSHAL_WEB_OPEN=0", "MARSHAL_CLOUD_ENDPOINT=off")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// The host has no verified install command yet, so live frames carry
	// none. The same projection with a verified one covers that part.
	hello, err := json.Marshal(map[string]any{"base": "http://" + s.Addr(), "token": s.token,
		"verified": firstUseFrame(installed, firstUseSetup{})})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(stdin, "%s\n", hello)
	scan := bufio.NewScanner(stdout)
	for scan.Scan() {
		var msg struct{ Step string }
		b, known := vm.Board{}, false
		if json.Unmarshal(scan.Bytes(), &msg) == nil {
			b, known = boards[msg.Step]
		}
		if !known {
			t.Fatalf("unexpected page output %q", scan.Text())
		}
		current.Store(&b)
		s.invalidateFrame()
		fmt.Fprintln(stdin, "ok")
	}
	stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
}
