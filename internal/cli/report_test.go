package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// reportHome is a temporary HOME with no tmux and a cloud endpoint that
// fails the test if anything reaches it.
func reportHome(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("MARSHAL_MCP_TOKEN", "")
	var hits atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(server.Close)
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", server.URL)
	t.Setenv("MARSHAL_UPDATE_API", server.URL)
	tmux.SetBinaryMissing(true)
	t.Cleanup(tmux.ResetBinaryPath)
	dir := t.TempDir()
	previous := bugReportDir
	bugReportDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { bugReportDir = previous })
	return home, &hits
}

func mustDir(t *testing.T) string {
	t.Helper()
	dir, err := bugReportDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestReportRunsFromHomeWithoutTmuxDaemonOrNetwork(t *testing.T) {
	for _, endpoint := range []string{"server", "off"} {
		t.Run(endpoint, func(t *testing.T) {
			home, hits := reportHome(t)
			if endpoint == "off" {
				t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
			}
			var stdout, stderr bytes.Buffer
			code := Execute(context.Background(), home, []string{"report"}, strings.NewReader(""), &stdout, &stderr)
			if code != 0 {
				t.Fatalf("exit %d: %s %s", code, stdout.String(), stderr.String())
			}
			if !strings.Contains(stdout.String(), "Marshal sent nothing") || strings.Contains(stdout.String(), "----- begin") {
				t.Fatalf("no-TTY output: %s", stdout.String())
			}
			matches, _ := filepath.Glob(filepath.Join(mustDir(t), "reports", "marshal-report-MR-*.md"))
			if len(matches) != 1 {
				t.Fatalf("saved %v", matches)
			}
			info, err := os.Stat(matches[0])
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("mode %v %v", info.Mode(), err)
			}
			data, _ := os.ReadFile(matches[0])
			report, err := bugreport.ParseReport(data)
			if err != nil {
				t.Fatal(err)
			}
			if report.Env.TmuxVersion != "" || report.Settings.CloudEndpoint == "" {
				t.Fatalf("%+v", report.Env)
			}
			if endpoint == "off" && report.Settings.CloudEndpoint != "off" {
				t.Fatalf("cloud %q", report.Settings.CloudEndpoint)
			}
			if strings.Contains(string(data), home) {
				t.Fatal("report names the home folder")
			}
			if _, err := os.Stat(filepath.Join(home, ".marshal")); !os.IsNotExist(err) {
				t.Fatal("report created project state in HOME")
			}
			if hits.Load() != 0 {
				t.Fatalf("%d network requests", hits.Load())
			}
		})
	}
}

func TestReportJSONAndOutputWriteTheFileOnly(t *testing.T) {
	home, hits := reportHome(t)
	var stdout, stderr bytes.Buffer
	code := Execute(context.Background(), home, []string{"--json", "report", "--output", "out/r.md"}, strings.NewReader("g\ny\n"), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	var result map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("%v: %s", err, stdout.String())
	}
	if result["path"] != filepath.Join(home, "out", "r.md") || !bugreport.ValidReportID(result["report_id"].(string)) {
		t.Fatalf("%v", result)
	}
	if _, err := os.Stat(filepath.Join(home, "out", "r.md")); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 0 {
		t.Fatal("network used")
	}
}

func TestReportRefusesInsideAgentAndBadArguments(t *testing.T) {
	home, _ := reportHome(t)
	var stdout, stderr bytes.Buffer
	t.Setenv("MARSHAL_MCP_TOKEN", "agent-token")
	if code := Execute(context.Background(), home, []string{"report"}, strings.NewReader(""), &stdout, &stderr); code == 0 || !strings.Contains(stderr.String(), "agent session") {
		t.Fatalf("%d %s", code, stderr.String())
	}
	t.Setenv("MARSHAL_MCP_TOKEN", "")
	for _, args := range [][]string{{"report", "--bogus"}, {"report", "--id", "nope"}, {"report", "--output"}} {
		stderr.Reset()
		if code := Execute(context.Background(), home, args, strings.NewReader(""), &stdout, &stderr); code != 2 {
			t.Fatalf("%v: exit %d %s", args, code, stderr.String())
		}
		if strings.Contains(stderr.String(), "To report it") {
			t.Fatalf("usage error got a report hint: %s", stderr.String())
		}
	}
}

func TestReportRunsOutsideProjectsAndWithoutTelemetry(t *testing.T) {
	if usesProject([]string{"report"}) || reportsStart("report") {
		t.Fatal("report must run from any folder and is not a Marshal start")
	}
	var out bytes.Buffer
	if !dispatcherHelp([]string{"help", "report"}, &out) || !strings.Contains(out.String(), "marshal report [--output PATH]") {
		t.Fatalf("%s", out.String())
	}
}

func TestReportCopyPreviewsChangedBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.md")
	edited := []byte("Fake notes added after preview.\n")
	if err := os.WriteFile(path, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	originalCopy := reportCopy
	t.Cleanup(func() { reportCopy = originalCopy })
	var out bytes.Buffer
	var copied []byte
	reportCopy = func(_ *command, data []byte) error {
		if !bytes.Contains(out.Bytes(), data) {
			t.Error("clipboard received bytes before they were previewed")
		}
		copied = data
		return nil
	}
	c := &command{stdin: strings.NewReader("c\ny\nq\n"), stdout: &out}
	if err := c.reportMenu(context.Background(), path, []byte("Original preview.\n"), bugreport.Report{}, false); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(copied, edited) {
		t.Fatalf("copied = %q, want %q", copied, edited)
	}
}
