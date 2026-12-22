package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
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
	root := initProject(t)
	reportHome(t)
	previous := connectHost
	t.Cleanup(func() { connectHost = previous })
	connectHost = func(context.Context, string, hostRequest) (hostAttachment, error) {
		return hostAttachment{}, errors.New("serve exited before becoming ready")
	}
	var stdout, stderr bytes.Buffer
	code := Execute(context.Background(), root, []string{"tui"}, strings.NewReader(""), &stdout, &stderr)
	skipMissingGovernedSandbox(t, stderr.String())
	if code == 0 {
		t.Fatal("tui started without a host")
	}
	ring, _ := bugRing()
	records, _ := ring.List()
	if len(records) != 1 || records[0].ErrorClass != "start.host_start" || records[0].Kind != bugreport.KindStartFailed || records[0].Command != "tui" {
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
