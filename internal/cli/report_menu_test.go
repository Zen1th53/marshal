package cli

import (
	"bytes"
	"context"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/bugreport"
)

// scriptedInput feeds one line per Read and runs a step's action first, so
// a test can edit the file between menu choices.
type scriptedInput struct {
	steps []scriptStep
}

type scriptStep struct {
	line   string
	before func()
}

func (s *scriptedInput) Read(p []byte) (int, error) {
	if len(s.steps) == 0 {
		return 0, io.EOF
	}
	step := s.steps[0]
	s.steps = s.steps[1:]
	if step.before != nil {
		step.before()
	}
	return copy(p, step.line+"\n"), nil
}

func restoreReportSeams(t *testing.T) {
	t.Helper()
	isTerminal, copyFn, openFn := reportIsTerminal, reportCopy, reportOpenBrowser
	t.Cleanup(func() { reportIsTerminal, reportCopy, reportOpenBrowser = isTerminal, copyFn, openFn })
}

func TestReportMenuPreviewEditCopyAndIssue(t *testing.T) {
	if !bugreport.PublicSharing {
		t.Skip("the governed build only writes the file")
	}
	home, hits := reportHome(t)
	restoreReportSeams(t)
	reportIsTerminal = func(*command) bool { return true }
	var copied [][]byte
	var opened []string
	reportCopy = func(_ *command, data []byte) error { copied = append(copied, append([]byte(nil), data...)); return nil }
	reportOpenBrowser = func(_ context.Context, link string) error { opened = append(opened, link); return nil }
	ring, _ := bugRing()
	failure, err := ring.Record(bugreport.Failure{Kind: bugreport.KindTUIExit, ErrorClass: "exit_2", Command: "tui", ExitCode: 2})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "r.md")
	planted := "ghp_" + "plantedplantedplantedplantedplanted12"
	edit := func() {
		data, _ := os.ReadFile(path)
		data = bytes.Replace(data, []byte("<!-- Write what you were doing"), []byte("It broke. token "+planted+" in "+home+"/notes\n<!-- Write what you were doing"), 1)
		os.WriteFile(path, data, 0o600)
	}
	input := &scriptedInput{steps: []scriptStep{
		{line: "c"}, {line: "n"}, // declined copy
		{line: "e", before: edit},
		{line: "c"}, {line: "y"},
		{line: "g"}, {line: "n"}, // declined issue
		{line: "g"}, {line: "y"},
		{line: "f"},
	}}
	var stdout, stderr bytes.Buffer
	code := Execute(context.Background(), home, []string{"report", "--output", path}, input, &stdout, &stderr)
	out := stdout.String()
	if code != 0 {
		t.Fatalf("exit %d: %s %s", code, out, stderr.String())
	}
	saved, _ := os.ReadFile(path)
	if !strings.Contains(out, "----- begin r.md -----\n") || !strings.Contains(out, "These are its exact bytes") {
		t.Fatalf("no preview: %s", out)
	}
	if !strings.Contains(out, "Clipboard history and sync") || !strings.Contains(out, "Opening this sends these fields to github.com now") {
		t.Fatalf("consent wording missing: %s", out)
	}
	if !strings.Contains(out, "Checked your edit again and changed the file") {
		t.Fatalf("edit not re-checked: %s", out)
	}
	if strings.Contains(string(saved), planted) || strings.Contains(string(saved), home) || !strings.Contains(string(saved), "It broke.") {
		t.Fatalf("edit not re-scrubbed:\n%s", saved)
	}
	if len(copied) != 1 || !bytes.Equal(copied[0], saved) {
		t.Fatalf("copied %d, not the re-read file", len(copied))
	}
	if len(opened) != 1 {
		t.Fatalf("opened %v", opened)
	}
	u, _ := url.Parse(opened[0])
	if u.Host != "github.com" || !strings.Contains(u.Query().Get("report"), failure.ID) || strings.Contains(opened[0], "broke") {
		t.Fatalf("issue link %s", opened[0])
	}
	if hits.Load() != 0 {
		t.Fatal("Marshal itself used the network")
	}
}

func TestReportSecurityNeverBuildsAnIssue(t *testing.T) {
	if !bugreport.PublicSharing {
		t.Skip("the governed build only writes the file")
	}
	home, _ := reportHome(t)
	restoreReportSeams(t)
	reportIsTerminal = func(*command) bool { return true }
	var opened []string
	reportOpenBrowser = func(_ context.Context, link string) error { opened = append(opened, link); return nil }
	var stdout, stderr bytes.Buffer
	code := Execute(context.Background(), home, []string{"report", "--security"}, strings.NewReader("g\ny\nq\n"), &stdout, &stderr)
	if code != 0 || len(opened) != 0 {
		t.Fatalf("exit %d opened %v", code, opened)
	}
	out := stdout.String()
	if !strings.Contains(out, "/security/advisories/new") || strings.Contains(out, "[g] open") || !strings.Contains(out, "never opened as a public issue") {
		t.Fatalf("%s", out)
	}
}

func TestGovernedReportOnlyWritesTheFile(t *testing.T) {
	if bugreport.PublicSharing {
		t.Skip("governed build only")
	}
	home, _ := reportHome(t)
	restoreReportSeams(t)
	reportIsTerminal = func(*command) bool { return true }
	reportOpenBrowser = func(context.Context, string) error { t.Fatal("browser opened"); return nil }
	reportCopy = func(*command, []byte) error { t.Fatal("copied"); return nil }
	var stdout, stderr bytes.Buffer
	if code := Execute(context.Background(), home, []string{"report"}, strings.NewReader("g\ny\nc\ny\n"), &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Give this file to your administrator") || strings.Contains(stdout.String(), "github.com") {
		t.Fatalf("%s", stdout.String())
	}
}
