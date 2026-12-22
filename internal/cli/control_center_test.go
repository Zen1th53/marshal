package cli

import (
	"bytes"
	"context"
	"fmt"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/startup"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
	"github.com/Zen1th53/marshal/internal/tui"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// These tests exercise the Process 01 entry point through the real CLI, in
// real directories, because the defect being fixed was a behaviour of the
// binary rather than of a function.

func runCLI(t *testing.T, root string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code = Execute(context.Background(), root, args, strings.NewReader(""), &out, &errBuf)
	return out.String(), errBuf.String(), code
}

// plainDirectory is a directory with no repository and no project.
func plainDirectory(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

// gitDirectory is a repository with a commit but no MARSHAL project.
func gitDirectory(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(name string, args ...string) {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git unavailable in this environment: %v: %s", err, out)
		}
	}
	run("git", "init", "-q", ".")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("git", "add", "-A")
	run("git", "commit", "-qm", "chore: init")
	return dir
}

// Opening Marshal in an existing Git project it was never set up in sets
// the project up once accepted (here by MARSHAL_ACCEPT_SETUP=1; see
// setup_consent_test.go), as `marshal init` would, and says in one line what
// it committed; `marshal doctor` stays read-only (TestDoctorBeforeInitIsPlain).
func TestTUISetsUpProjectNotSetUpYet(t *testing.T) {
	for _, partial := range []bool{false, true} {
		for _, args := range [][]string{nil, {"tui"}} {
			t.Run(fmt.Sprintf("partial=%t/args=%v", partial, args), func(t *testing.T) {
				dir := gitDirectory(t)
				if partial {
					for _, name := range []string{"claude_session", "codex_appserver"} {
						if err := os.MkdirAll(statepath.Path(dir, name), 0700); err != nil {
							t.Fatal(err)
						}
					}
				}
				t.Setenv("TMUX", "")
				stubLiveCentre(t)
				t.Setenv("MARSHAL_TEST_FORCE_TMUX_LAUNCH", "1")
				t.Setenv(acceptSetupEnv, "1")
				// tmux fails, so the launch stops right after setup.
				fake := filepath.Join(t.TempDir(), "tmux")
				if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
					t.Fatal(err)
				}
				tmux.SetBinaryPath(fake)
				defer tmux.ResetBinaryPath()
				_, stderr, _ := runCLI(t, dir, args...)
				want := `Set up Marshal in this project. Committed CAPABILITIES.yaml, PACK-VERSION.yaml and RUNTIME-VERSION.yaml to your repository (commit "Initialize MARSHAL project").`
				if !strings.Contains(stderr, want) || strings.Contains(stderr, "isn't set up") {
					t.Fatalf("no setup line in %q", stderr)
				}
				if _, err := os.Stat(statepath.Path(dir, "state.db")); err != nil {
					t.Fatalf("project was not set up: %v", err)
				}
				out, err := exec.Command("git", "-C", dir, "log", "-1", "--format=%s", "--name-only").Output()
				if err != nil || !strings.Contains(string(out), "Initialize MARSHAL project") || !strings.Contains(string(out), "CAPABILITIES.yaml") {
					t.Fatalf("init commit missing: %s %v", out, err)
				}
				// Opening again sets nothing up a second time.
				_, stderr, _ = runCLI(t, dir, args...)
				if strings.Contains(stderr, "Set up Marshal") {
					t.Fatalf("second open set up again: %q", stderr)
				}
			})
		}
	}
}

// A project whose canonical state exists but lost one of Marshal's files is
// not set up again on opening (init would put a default in its place): the
// launch stops before tmux and writes nothing.
func TestTUIRejectsDamagedProjectWithoutWrites(t *testing.T) {
	dir := gitDirectory(t)
	if _, stderr, code := runCLI(t, dir, "init"); code != 0 {
		t.Fatal(stderr)
	}
	if err := os.Remove(filepath.Join(dir, "CAPABILITIES.yaml")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX", "")
	stubLiveCentre(t)
	t.Setenv("MARSHAL_TEST_FORCE_TMUX_LAUNCH", "1")
	marker := filepath.Join(t.TempDir(), "called")
	fake := filepath.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(fake, []byte(fmt.Sprintf("#!/bin/sh\ntouch %q\nexit 1\n", marker)), 0700); err != nil {
		t.Fatal(err)
	}
	tmux.SetBinaryPath(fake)
	defer tmux.ResetBinaryPath()
	stdout, stderr, code := runCLI(t, dir)
	if code == 0 || stdout != "" || !strings.Contains(stderr, "Run `marshal init` here.") || strings.Contains(stderr, "Set up Marshal") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, path := range []string{marker, filepath.Join(dir, "CAPABILITIES.yaml")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("startup wrote %s: %v", path, err)
		}
	}
}

// Outside any repository the control centre opens the folder Board: it
// says the folder needs Git, starts no repository and creates nothing.
func TestTUIOutsideRepositoryOpensWithNotice(t *testing.T) {
	for _, args := range [][]string{nil, {"tui"}} {
		dir := plainDirectory(t)
		fakeHome(t, false)
		stdout, stderr, code := runCLI(t, dir, args...)
		if code != 0 || stdout != "" || !strings.Contains(stderr, tui.NonGitFolderNotice) {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
			t.Fatalf("a repository was started: %v", err)
		}
		assertNoInternalLeak(t, stderr)
		if _, err := os.Stat(statepath.Path(dir)); !os.IsNotExist(err) {
			t.Fatalf("startup created state: %v", err)
		}
	}
}

// Setup assesses and never mutates: running it in a plain directory must not
// create a repository, a project directory or a database.
func TestSetupNeverMutatesTheDirectory(t *testing.T) {
	dir := plainDirectory(t)
	before := listDir(t, dir)

	stdout, _, code := runCLI(t, dir, "setup")
	if code != 0 {
		t.Fatalf("setup exited %d", code)
	}
	if !strings.Contains(stdout, "Readiness:") {
		t.Fatalf("setup did not report readiness:\n%s", stdout)
	}

	after := listDir(t, dir)
	if len(before) != len(after) {
		t.Fatalf("setup changed the directory: before=%v after=%v", before, after)
	}
	for _, forbidden := range []string{".git", statepath.DirName, "CAPABILITIES.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, forbidden)); err == nil {
			t.Fatalf("setup created %s without being asked", forbidden)
		}
	}
}

// Entering the control center must likewise create nothing.
func TestControlCenterEntryNeverMutates(t *testing.T) {
	// A folder that is not a Git project gets the folder Board, which
	// writes nothing, whatever Git knows about the person.
	fakeHome(t, true)
	dir := plainDirectory(t)
	if _, _, code := runCLI(t, dir); code != 0 {
		t.Fatalf("control center exited %d", code)
	}
	for _, forbidden := range []string{".git", statepath.DirName, "CAPABILITIES.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, forbidden)); err == nil {
			t.Fatalf("entering the control center created %s", forbidden)
		}
	}
}

// Doctor must remain available where it is needed most.
func TestDoctorRunsWithoutAProject(t *testing.T) {
	stdout, _, code := runCLI(t, plainDirectory(t), "doctor")
	// Doctor reports a non-zero verdict for an unusable directory, which is
	// correct; what matters is that it ran and produced a report.
	if code != 0 && code != 2 {
		t.Fatalf("doctor exited %d", code)
	}
	if !strings.Contains(strings.ToLower(stdout), "doctor") {
		t.Fatalf("doctor produced no report:\n%s", stdout)
	}
}

// The JSON form carries the same assessment, so a machine caller cannot get a
// different answer than a human.
func TestSetupJSONMatchesHumanAssessment(t *testing.T) {
	dir := plainDirectory(t)
	jsonOut, _, code := runCLI(t, dir, "--json", "setup")
	if code != 0 {
		t.Fatalf("setup --json exited %d", code)
	}
	for _, expected := range []string{`"phase"`, `"checks"`, `"capabilities"`} {
		if !strings.Contains(jsonOut, expected) {
			t.Fatalf("the JSON assessment omits %s:\n%s", expected, jsonOut)
		}
	}
	if !strings.Contains(jsonOut, "EXECUTION_BLOCKED") {
		t.Fatalf("the JSON assessment did not report the blocked phase:\n%s", jsonOut)
	}
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func assertNoInternalLeak(t *testing.T, output string) {
	t.Helper()
	lowered := strings.ToLower(output)
	for _, leak := range []string{
		"exit status", "goroutine", "panic:", "sqlite", "pragma",
		"rev-parse", "unable to open database",
	} {
		if strings.Contains(lowered, leak) {
			t.Fatalf("internal detail %q reached the user:\n%s", leak, output)
		}
	}
}

func TestPlannerReadinessDoesNotHideControlCenter(t *testing.T) {
	r := marshal.ComputeReadiness("codex", map[string]marshal.ProviderReadiness{"codex": {Installed: true}}, marshal.ReviewPolicy{})
	a := startup.Summarize([]startup.Check{{ID: "execution.readiness", Dimension: startup.DimensionExecution, Required: true, Status: startup.StatusNeedsAttention, Summary: r.Blocker}}, startup.SummaryOptions{})
	if a.ExecutionPermitted() || !canOpenWithExecutionBlocked(a) {
		t.Fatalf("%+v", a)
	}
	if got := renderAssessment(a); !strings.Contains(got, r.Blocker) || strings.Contains(got, "Readiness: READY") {
		t.Fatal(got)
	}
}

func TestControlCenterRequiresSeatbeltForBlockedWorkers(t *testing.T) {
	worker := startup.Check{ID: "env.sandbox", Required: true, Status: startup.StatusMissing, Reason: startup.ReasonSandboxUnavailable}
	probe := startup.Check{ID: "env.seatbelt", Required: true, Status: startup.StatusReady}
	readiness := startup.Check{ID: "execution.readiness", Required: true, Status: startup.StatusNeedsAttention}
	other := startup.Check{ID: "project.identity", Required: true, Status: startup.StatusBroken}
	failed := probe
	failed.Status = startup.StatusMissing
	for _, tc := range []struct {
		name   string
		checks []startup.Check
		open   bool
	}{
		{"missing bubblewrap", []startup.Check{worker}, false},
		{"failed Seatbelt", []startup.Check{worker, failed}, false},
		{"planning", []startup.Check{worker, probe}, true},
		{"provider setup", []startup.Check{worker, probe, readiness}, true},
		{"project blocked", []startup.Check{worker, probe, other}, false},
	} {
		a := startup.Summarize(tc.checks, startup.SummaryOptions{})
		if a.ExecutionPermitted() || canOpenWithExecutionBlocked(a) != tc.open {
			t.Errorf("%s: %+v", tc.name, a)
		}
	}
}
