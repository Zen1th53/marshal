package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/bugreport"
)

// reportProject is a project folder inside the temporary HOME.
func reportProject(t *testing.T) string {
	t.Helper()
	home, _ := reportHome(t)
	root := filepath.Join(home, "proj")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestReportableFailureGetsHintAndRecordButJSONDoesNot(t *testing.T) {
	root := reportProject(t)
	testGit(t, root, "init", "-q")
	var stdout, stderr bytes.Buffer
	code := Execute(context.Background(), root, []string{"tui"}, strings.NewReader(""), &stdout, &stderr)
	if code == 0 {
		t.Fatal("tui started without tmux")
	}
	ring, _ := bugRing()
	records, _ := ring.List()
	if len(records) != 1 || records[0].ErrorClass != "start.tmux_missing" || records[0].Kind != bugreport.KindStartFailed || records[0].Command != "tui" {
		t.Fatalf("%+v", records)
	}
	if !strings.Contains(stderr.String(), "Error "+records[0].ID+". To report it: marshal report") {
		t.Fatalf("hint missing: %s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	Execute(context.Background(), root, []string{"--json", "tui"}, strings.NewReader(""), &stdout, &stderr)
	if strings.Contains(stdout.String()+stderr.String(), "To report it") {
		t.Fatalf("hint on --json: %s %s", stdout.String(), stderr.String())
	}
	stderr.Reset()
	Execute(context.Background(), root, []string{"nonsense"}, strings.NewReader(""), &stdout, &stderr)
	if strings.Contains(stderr.String(), "To report it") {
		t.Fatal("usage error got a hint")
	}
}

func TestPanicIsRecordedWithHintUnlessMachineFacing(t *testing.T) {
	reportHome(t)
	var stderr bytes.Buffer
	c := &command{root: t.TempDir(), stderr: &stderr}
	func() {
		defer func() { _ = recover() }()
		defer func() {
			if r := recover(); r != nil {
				c.reportPanic([]string{"status"}, r)
				panic(r)
			}
		}()
		var m map[string]int
		m["x"] = 1
	}()
	ring, _ := bugRing()
	records, _ := ring.List()
	if len(records) != 1 || records[0].ErrorClass != "runtime.nil_map_write" || records[0].Source != bugreport.SourceRecover || records[0].Command != "status" {
		t.Fatalf("%+v", records)
	}
	if len(records[0].Stack) == 0 || !strings.Contains(records[0].Stack[0], "TestPanicIsRecordedWithHintUnlessMachineFacing") {
		t.Fatalf("stack %v", records[0].Stack)
	}
	if !strings.Contains(stderr.String(), "Marshal crashed. Error "+records[0].ID) {
		t.Fatalf("%s", stderr.String())
	}
	stderr.Reset()
	c.json = true
	c.reportPanic([]string{"status"}, "x")
	(&command{stderr: &stderr}).reportPanic([]string{"mcp", "serve"}, "y")
	if stderr.Len() != 0 {
		t.Fatalf("machine-facing hint: %s", stderr.String())
	}
}

func TestNextStartNoticeOncePerCrash(t *testing.T) {
	root := reportProject(t)
	trace := fmt.Sprintf("--- marshal-crash {\"kind\":\"serve\",\"root\":%q}\npanic: runtime error: index out of range [1] with length 1\n\ngoroutine 1 [running]:\ngithub.com/Zen1th53/marshal/internal/app.(*Host).serve(...)\n\t/x/host.go:1 +0x1\n", root)
	if err := os.WriteFile(filepath.Join(mustDir(t), "crash.log"), []byte(trace), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	Execute(context.Background(), root, []string{"run"}, strings.NewReader(""), &stdout, &stderr)
	if strings.Count(stderr.String(), "Marshal crashed last time (MR-") != 1 {
		t.Fatalf("%s", stderr.String())
	}
	stderr.Reset()
	Execute(context.Background(), root, []string{"run"}, strings.NewReader(""), &stdout, &stderr)
	if strings.Contains(stderr.String(), "crashed last time") {
		t.Fatal("notice repeated")
	}
	os.WriteFile(filepath.Join(mustDir(t), "crash.log"), []byte(trace+trace), 0o600)
	stderr.Reset()
	Execute(context.Background(), root, []string{"--json", "run"}, strings.NewReader(""), &stdout, &stderr)
	if strings.Contains(stdout.String()+stderr.String(), "crashed last time") {
		t.Fatal("notice on --json")
	}
}

func TestTUIChildKeepsThreeGenerationsAndReportsFailures(t *testing.T) {
	root := t.TempDir()
	reason, status := tuiChildPaths(root)
	for i := 0; i < 4; i++ {
		if _, err := prepareTUIChild(root, []string{"true"}, false); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(reason, []byte{byte('a' + i)}, 0o600)
		os.WriteFile(status, []byte("1\n"), 0o600)
	}
	for path, want := range map[string]string{reason: "d", reason + ".1": "c", reason + ".2": "b"} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q %v", path, got, err)
		}
	}
	if _, err := os.Stat(reason + ".3"); !os.IsNotExist(err) {
		t.Fatal("kept a fourth generation")
	}

	os.WriteFile(reason, []byte("panic: runtime error: invalid memory address or nil pointer dereference\n\ngoroutine 1 [running]:\ngithub.com/Zen1th53/marshal/internal/tui.(*Workspace).Run(0x1)\n\t/Users/someone/x.go:1 +0x1\n"), 0o600)
	os.WriteFile(status, []byte("2\n"), 0o600)
	failure, ok := bugreport.AsReportable(tuiChildResult(root, nil))
	if !ok || failure.Kind != bugreport.KindPanic || failure.ErrorClass != "runtime.nil_deref" || failure.ExitCode != 2 || len(failure.Stack) != 1 || failure.Source != bugreport.SourceTUIChild {
		t.Fatalf("%+v", failure)
	}
	os.WriteFile(reason, []byte("could not open database\n"), 0o600)
	os.WriteFile(status, []byte("1\n"), 0o600)
	failure, ok = bugreport.AsReportable(tuiChildResult(root, nil))
	if !ok || failure.Kind != bugreport.KindTUIExit || failure.ErrorClass != "exit_1.database_open" {
		t.Fatalf("%+v", failure)
	}
	os.WriteFile(status, []byte("130\n"), 0o600)
	if _, ok := bugreport.AsReportable(tuiChildResult(root, nil)); ok {
		t.Fatal("an interrupted child is not a failure to report")
	}
	os.WriteFile(status, []byte("0\n"), 0o600)
	if err := tuiChildResult(root, nil); err != nil {
		t.Fatal(err)
	}
}

func TestTUIChildLeavesFailureRecordToItsLauncher(t *testing.T) {
	reportHome(t)
	var stderr bytes.Buffer
	c := &command{root: t.TempDir(), stderr: &stderr, tuiChild: true}
	c.reportFailure([]string{"tui"}, bugreport.Reportable(bugreport.KindStartFailed, "start.runtime_open", os.ErrNotExist))
	ring, _ := bugRing()
	if records, _ := ring.List(); len(records) != 0 || stderr.Len() != 0 {
		t.Fatalf("child recorded %+v %s", records, stderr.String())
	}
}

func TestRelaunchRecordsDetachedTUIExitOnce(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	original := bugReportDir
	bugReportDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { bugReportDir = original })

	var stderr bytes.Buffer
	c := &command{root: root, stderr: &stderr}
	reason, status := tuiChildPaths(root)
	if _, err := c.prepareTUIChild(context.Background(), root, []string{"true"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(reason, []byte("fake reason from detached child"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(status, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ring, _ := bugRing()
	for i := 0; i < 2; i++ {
		if _, err := c.prepareTUIChild(context.Background(), root, []string{"true"}); err != nil {
			t.Fatal(err)
		}
	}
	records, err := ring.List()
	if err != nil || len(records) != 1 || records[0].Kind != bugreport.KindTUIExit || records[0].ExitCode != 1 {
		t.Fatalf("records = %+v, %v", records, err)
	}
	if strings.Count(stderr.String(), records[0].ID) != 1 {
		t.Fatalf("expected one report hint: %s", stderr.String())
	}
}

// A control centre killed by a signal leaves nothing on the pane: the shell
// around it prints no "Killed" or "Terminated" line of its own.
func TestTUIChildWrapperPrintsNothingWhenKilled(t *testing.T) {
	t.Setenv("MARSHAL_TEST_TUI_PROCESS", "1")
	root := t.TempDir()
	argv, err := prepareTUIChild(root, []string{"/bin/sh", "-c", "kill -KILL $$"}, false)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 137 {
		t.Fatalf("wrapper status: %v", err)
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("wrapper printed %q %q", stdout.String(), stderr.String())
	}
}

func TestTUIChildCauseIsFixedAndUsesOnlyFirstLine(t *testing.T) {
	seen := map[string]bool{}
	for line, want := range map[string]string{
		"runtime close: private-value\nterminal":            "runtime_close",
		"read terminal input: private-value\nruntime close": "terminal_read",
		"private-value\npermission denied":                  "other",
		"":                                                  "no_stderr",
	} {
		failure := reportableTUIChild(1, []byte(line), errors.New("failed"))
		if failure.ErrorClass != "exit_1."+want || !bugreport.ValidErrorClass(failure.ErrorClass) {
			t.Fatal(failure.ErrorClass)
		}
		sig := bugreport.Sig(failure.Kind, failure.ErrorClass, nil)
		if seen[sig] {
			t.Fatalf("duplicate signature %s", sig)
		}
		seen[sig] = true
	}
	for _, code := range []int{0, 125, 129, 130, 143} {
		if bugreport.FailedTUIChildExit(code) {
			t.Fatal(code)
		}
	}
}

func TestTUIChildWrapperKeepsOnlyStructuredCause(t *testing.T) {
	t.Setenv("MARSHAL_TEST_TUI_PROCESS", "1")
	for _, tc := range []struct{ line, want string }{
		{"runtime close: private-value\\nread terminal input", "exit_1.runtime_close"},
		{"panic: private-value\\n\\ngoroutine 1 [running]:\\ngithub.com/Zen1th53/marshal/internal/tui.Run(0x123)", "panic.value"},
	} {
		root := t.TempDir()
		argv, err := prepareTUIChild(root, []string{"/bin/sh", "-c", `printf '%b\n' "$1" >&2; exit 1`, "child", tc.line}, false)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), argv[0], argv[1:]...)
		if err := cmd.Run(); err == nil {
			t.Fatal("succeeded")
		}
		path, _ := tuiChildPaths(root)
		data, err := os.ReadFile(path)
		if err != nil || bytes.Contains(data, []byte("private-value")) {
			t.Fatalf("diagnostic: %q %v", data, err)
		}
		f, ok := bugreport.AsReportable(tuiChildResult(root, nil))
		if !ok || f.ErrorClass != tc.want || (tc.want == "panic.value" && len(f.Stack) != 1) {
			t.Fatalf("cause %q => %#v", data, f)
		}
	}
}

func TestTUIChildRefusalScrubbedAcrossGenerations(t *testing.T) {
	t.Setenv("MARSHAL_TEST_TUI_PROCESS", "1")
	root := reportProject(t)
	for i := 0; i <= bugreport.TUIChildKeep; i++ {
		argv, err := prepareTUIChild(root, []string{"/bin/sh", "-c",
			`printf 'cannot open private-marker: permission denied\nprivate-marker\n' >&2; exit "$1"`,
			"child", fmt.Sprint(bugreport.TUIChildRefused)}, true)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), argv[0], argv[1:]...)
		if err := cmd.Run(); err == nil || cmd.ProcessState.ExitCode() != bugreport.TUIChildRefused {
			t.Fatalf("child refusal: %v", err)
		}
		err = tuiChildResult(root, nil)
		if _, ok := bugreport.AsReportable(err); ok || err == nil || !strings.Contains(err.Error(), "permission denied") || strings.Contains(err.Error(), "private-marker") {
			t.Fatalf("operator message: %v", err)
		}
	}
	for _, generation := range bugreport.TUIChildGenerations(root) {
		for _, path := range []string{generation.Stderr, generation.Status} {
			data, err := os.ReadFile(path)
			if err != nil || bytes.Contains(data, []byte("private-marker")) {
				t.Fatalf("unsafe or missing generation %s: %v", path, err)
			}
		}
	}
	report := bugreport.Collect(t.Context(), bugreport.Inputs{Root: root})
	if report.TUIChild == nil || len(report.TUIChild.Stderr) != 0 || len(report.Recent) != 0 || bytes.Contains(bugreport.Render(report), []byte("private-marker")) {
		t.Fatal("refusal leaked into report")
	}
}

func TestTUIChildLegacyRefusalIsNotReportedOrRotated(t *testing.T) {
	root := reportProject(t)
	reason, status := tuiChildPaths(root)
	if err := os.MkdirAll(filepath.Dir(status), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(status, []byte(fmt.Sprint(bugreport.TUIChildRefused)), 0600); err != nil {
		t.Fatal(err)
	}
	raw := "panic: private-marker\n\ngoroutine 1 [running]:\ngithub.com/Zen1th53/marshal/internal/tui.Run(0x123)"
	if err := os.WriteFile(reason, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	report := bugreport.Collect(t.Context(), bugreport.Inputs{Root: root})
	if report.TUIChild == nil || len(report.TUIChild.Stderr) != 0 {
		t.Fatal("legacy refusal treated as traceback")
	}
	if _, err := prepareTUIChild(root, []string{"true"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(reason + ".1"); !os.IsNotExist(err) {
		t.Fatal("rotated raw refusal")
	}
}
