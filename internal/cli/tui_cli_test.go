package cli

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestExecutionHostPollingIsOptIn(t *testing.T) {
	if parseWorkspaceArgs(nil).executionHost {
		t.Fatal("in-process execution host must be explicitly enabled")
	}
	if !parseWorkspaceArgs([]string{"--execution-host"}).executionHost {
		t.Fatal("host composition must be enabled by the startup flag")
	}
}

func TestNativeCodexArgumentsPassThrough(t *testing.T) {
	want := []string{"resume", "--last", "-i", "picture with spaces.png", "--model", "chosen-model"}
	options := parseWorkspaceArgs(append([]string{"--codex"}, want...))
	if !reflect.DeepEqual(options.nativeCodex, want) {
		t.Fatalf("native args changed: %q", options.nativeCodex)
	}
	if parseWorkspaceArgs([]string{"--codex"}).nativeCodex == nil {
		t.Fatal("empty native launch lost")
	}
}

func TestNativeClaudeArgumentsPassThrough(t *testing.T) {
	want := []string{"--resume", "session name", "--model", "chosen-model"}
	options := parseWorkspaceArgs(append([]string{"--claude"}, want...))
	if !reflect.DeepEqual(options.nativeClaude, want) {
		t.Fatalf("native args changed: %q", options.nativeClaude)
	}
	if parseWorkspaceArgs([]string{"--claude"}).nativeClaude == nil {
		t.Fatal("empty native launch lost")
	}
}

func TestNativeOpenCodeArgumentsPassThrough(t *testing.T) {
	want := []string{"--session", "session name", "--model", "openai/gpt-5"}
	options := parseWorkspaceArgs(append([]string{"--opencode"}, want...))
	if !reflect.DeepEqual(options.nativeOpenCode, want) {
		t.Fatalf("native args changed: %q", options.nativeOpenCode)
	}
	if parseWorkspaceArgs([]string{"--opencode"}).nativeOpenCode == nil {
		t.Fatal("empty native launch lost")
	}
}

func TestTUICLIInvocation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	repo := cliRepo(t)
	var stdout, stderr bytes.Buffer

	// 1. Initialize project so runtime exists
	code := Execute(ctx, repo.Path(), []string{"init"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("init failed: %s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()

	// 2. Invoke `tui` subcommand with /quit
	in := strings.NewReader("/quit\n")
	code = Execute(ctx, repo.Path(), []string{"tui"}, in, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("tui subcommand returned non-zero code %d: %s", code, stderr.String())
	}
	outStr := stdout.String()
	// The workspace identifies itself in a compact header; project, mode and
	// runtime state live in the statusline rather than being repeated here.
	if !strings.Contains(outStr, "MARSHAL") {
		t.Fatalf("expected the MARSHAL header in tui output:\n%s", outStr)
	}
	expectedStatus := "MANUAL"
	if cloud.ExecutionOnAtStartup {
		expectedStatus = "[ULTRA ACTIVE]"
		if strings.Contains(outStr, "approval authority") {
			t.Fatalf("the shipped status line shows the approval authority subtitle:\n%s", outStr)
		}
		if !strings.Contains(outStr, "[ULTRA ACTIVE]") {
			t.Fatalf("expected active Marshal execution in tui output:\n%s", outStr)
		}
	}
	if !strings.Contains(outStr, expectedStatus) {
		t.Fatalf("expected %q in the statusline:\n%s", expectedStatus, outStr)
	}
	if !strings.Contains(outStr, "Exiting MARSHAL terminal workspace") {
		t.Fatalf("expected exit in tui output:\n%s", outStr)
	}

	// 3. Invoke empty args with initialized project - opens TUI directly!
	stdout.Reset()
	stderr.Reset()
	in = strings.NewReader("/quit\n")
	code = Execute(ctx, repo.Path(), []string{}, in, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("empty-arg invocation returned non-zero code %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "MARSHAL") {
		t.Fatalf("expected empty args to open TUI in initialized project:\n%s", stdout.String())
	}
}

// Once app.Open has admitted a project, workspace control must use that
// runtime's root. A later Git lookup can fail under load and must not silently
// drop the mutation authority from an otherwise running terminal.
func TestRunWorkspaceBindsOpenedRuntimeWithoutRediscoveringRoot(t *testing.T) {
	t.Setenv("MARSHAL_NO_UPDATE_CHECK", "1")
	repo := cliRepo(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.Open(t.Context(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()

	folder := t.TempDir()
	var stdout bytes.Buffer
	cmd := &command{
		root:   t.TempDir(), // Git discovery here cannot find the admitted repo.
		stdin:  strings.NewReader("/permission read allow " + folder + "\n/quit\n"),
		stdout: &stdout,
		stderr: &bytes.Buffer{},
	}
	if err := cmd.runWorkspace(t.Context(), runtime, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "Read decision recorded: "+folder) {
		t.Fatalf("the admitted runtime was not attached to workspace control:\n%s", stdout.String())
	}
}

func TestRunWorkspaceRefusesBindingChangedAfterRuntimeAdmission(t *testing.T) {
	t.Setenv("MARSHAL_NO_UPDATE_CHECK", "1")
	repo := cliRepo(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.Open(t.Context(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	binding, found := projectid.LoadBinding(statepath.Path(repo.Path()))
	if !found {
		t.Fatal("opened project has no identity binding")
	}
	binding.Evidence.CreatedNonce += "-replacement"
	binding.ID, err = projectid.Derive(binding.Evidence)
	if err != nil {
		t.Fatal(err)
	}
	if err := projectid.SaveBinding(statepath.Path(repo.Path()), binding); err != nil {
		t.Fatal(err)
	}

	folder := t.TempDir()
	var stdout bytes.Buffer
	cmd := &command{
		root:   repo.Path(),
		stdin:  strings.NewReader("/permission read allow " + folder + "\n/quit\n"),
		stdout: &stdout,
		stderr: &bytes.Buffer{},
	}
	if err := cmd.runWorkspace(t.Context(), runtime, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "/permission didn't work: your project data isn't loaded.") {
		t.Fatalf("workspace accepted a binding changed after admission:\n%s", stdout.String())
	}
}

func TestExecutionHostStartupOption(t *testing.T) {
	if parseWorkspaceArgs(nil).executionHost {
		t.Fatal("in-process execution host must be explicitly enabled")
	}
	if !parseWorkspaceArgs([]string{"--execution-host"}).executionHost {
		t.Fatal("host option was ignored")
	}
}

func TestLegacyWorkspaceRuntimeRetainsOwnership(t *testing.T) {
	root := initProject(t)
	runtime, err := openWorkspaceRuntime(t.Context(), root, []string{"--legacy-in-tui"})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if !runtime.IsLifecycleOwner() {
		t.Fatal("legacy workspace must own its runtime")
	}
}

func TestServeHostWorkspaceOption(t *testing.T) {
	if !parseWorkspaceArgs([]string{"--serve-host"}).serveHost {
		t.Fatal("detached host option ignored")
	}
	if parseWorkspaceArgs([]string{"--serve-host", "--legacy-in-tui"}).serveHost {
		t.Fatal("legacy override ignored")
	}
	if !parseWorkspaceArgs([]string{"--legacy-in-tui", "--serve-host"}).serveHost {
		t.Fatal("host override ignored")
	}
}

func TestWorkspaceAttachesToExistingLifecycleOwner(t *testing.T) {
	root := initProject(t)
	owner, err := app.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	client, err := openWorkspaceRuntime(t.Context(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if client.IsLifecycleOwner() {
		t.Fatal("terminal acquired host lifecycle")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if !owner.IsLifecycleOwner() {
		t.Fatal("closing terminal released host ownership")
	}
}

func TestServeAndTUIHelpDocumentAvailableOptions(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{name: "serve description", args: []string{"serve", "--help"}, want: []string{"Usage: marshal serve", "Start a detached host for the current project."}},
		{name: "tui serve host flag", args: []string{"tui", "--help"}, want: []string{"Usage: marshal tui", "--serve-host"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runCLI(t, t.TempDir(), tc.args...)
			if code != 0 {
				t.Fatalf("help failed, code=%d stderr=%q", code, stderr)
			}
			for _, want := range tc.want {
				if !strings.Contains(stdout, want) {
					t.Fatalf("help %v does not contain %q: %q", tc.args, want, stdout)
				}
			}
		})
	}
}
