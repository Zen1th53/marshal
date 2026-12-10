package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

const agyAutoDeniedEvent = `{"event":"step_update","step_update":{"state":"ERROR","tool_name":"run_command","tool_info":{"parameters":{"CommandLine":"git branch --list"},"error":{"message":"headless mode cannot prompt for, so it was auto-denied"}}}}`

func TestManualWorkerShowsAutoDeniedCommand(t *testing.T) {
	h := fakeManualAgyHandIn(t, "", agyAutoDeniedEvent+"\n"+`{"event":"result","result":{"status":"SUCCESS","response":""}}`)
	if h.BaseCommit != h.ResultCommit || len(h.Claims) != 0 {
		t.Fatalf("expected an empty hand-in: %+v", h)
	}
	details := manualWorkerBuildDetails(h)
	if marshal.ManualSafeguardsOptional {
		if !strings.Contains(details, "denied permission") || !strings.Contains(details, "git branch --list") {
			t.Fatalf("owner's build details omit the denial: %q", details)
		}
	} else if details != "" || len(h.PermissionDenials) != 0 {
		t.Fatalf("governed output changed: %q, denials %q", details, h.PermissionDenials)
	}
}

func TestManualAgyDenialSurvivesTruncatedStream(t *testing.T) {
	// Place the denial beyond the 8 MiB head and outside the retained tail.
	script := `pad() { awk -v lines="$1" 'BEGIN { line=sprintf("%4096s", ""); for (i=0; i<lines; i++) print line }'; }
pad 2100
printf '%s\n' '` + agyAutoDeniedEvent + `'
pad 800
`
	h := fakeManualAgyHandIn(t, script, `{"event":"result","result":{"status":"SUCCESS","response":""}}`)
	foundLimit := false
	for _, limit := range h.Limits {
		foundLimit = foundLimit || limit.Kind == "worker_stream"
	}
	if !foundLimit {
		t.Fatal("test did not exceed the retained stream head")
	}
	details := manualWorkerBuildDetails(h)
	if strings.Contains(details, "denied permission for Bash: git branch --list") != marshal.ManualSafeguardsOptional {
		t.Fatalf("unexpected denial details after stdout truncation: %q", details)
	}
}

func TestManualAgyHandInHidesPrivateDiagnostics(t *testing.T) {
	homePath := "/Users/synthetic person/private"
	email := "synthetic.worker@example.test"
	escapedEmail := strings.Replace(email, "@", `\u0040`, 1)
	stream := strings.Replace(agyAutoDeniedEvent, "git branch --list", "cat '"+homePath+"'", 1) + "\n" +
		strings.Replace(agyAutoDeniedEvent, "git branch --list", "git grep "+escapedEmail, 1)
	h := fakeManualAgyHandIn(t, "", stream)
	if !marshal.ManualSafeguardsOptional {
		if len(h.PermissionDenials) != 0 || !strings.Contains(h.RuntimeObserved[0].Command, "-p") {
			t.Fatalf("governed hand-in diagnostics changed: %+v", h)
		}
		return
	}
	if got := h.RuntimeObserved[0].Command; got != "agy (headless worker)" {
		t.Fatalf("unexpected launch record %q", got)
	}
	if strings.Contains(h.RuntimeObserved[0].Output, escapedEmail) {
		t.Fatal("observed output retained an escaped email address")
	}
	details := manualWorkerBuildDetails(h)
	if !strings.Contains(details, "denied permission") {
		t.Fatalf("private denial lost its reason: %q", details)
	}
	stored, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{homePath, email, "--settings", ".marshal-work/bin/vmtest"} {
		if strings.Contains(string(stored), private) || strings.Contains(details, private) {
			t.Errorf("hand-in or owner details retained %q", private)
		}
	}
}

func TestManualAgyWaitingForSubagentsIsIncomplete(t *testing.T) {
	args := driver.Agy("agy").Args(driver.Request{Manual: true, Brief: "Create the marker"})
	for _, rule := range []string{"Do not launch background subagents", "one turn"} {
		if strings.Contains(args[1], rule) != marshal.ManualSafeguardsOptional {
			t.Errorf("brief has wrong edition behavior for %q: %q", rule, args[1])
		}
	}
	h := fakeManualAgyHandIn(t, "printf 'partial\\n' > marker.txt\n", `{"event":"result","result":{"status":"SUCCESS","response":"I have saved a partial change. I'm waiting for my subagents to finish."}}`)
	if h.BaseCommit == h.ResultCommit || len(h.FilesTouched) != 1 {
		t.Fatalf("expected to record the partial change: %+v", h)
	}
	if err := validateManualWorkerCompletion(true, h); (err != nil) != marshal.ManualSafeguardsOptional {
		t.Fatalf("Manual completion validation: %v", err)
	}
	if err := validateManualWorkerCompletion(false, h); err != nil {
		t.Fatalf("Auto completion changed: %v", err)
	}
	h.Claims = []string{"I have saved a partial change. I'm blocked waiting for my subagents."}
	if err := validateManualWorkerCompletion(true, h); (err != nil) != marshal.ManualSafeguardsOptional {
		t.Fatalf("blocked Manual completion validation: %v", err)
	}
	h.Claims = []string{"I removed the wait for subagents. The task is complete."}
	if err := validateManualWorkerCompletion(true, h); err != nil {
		t.Fatalf("completed work refused: %v", err)
	}
}

func fakeManualAgyHandIn(t *testing.T, edit, stream string) marshal.HandIn {
	t.Helper()
	_, repo := marshalFixture(t, 1)
	binary := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"+edit+"cat <<'EVENTS'\n"+stream+"\nEVENTS\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	d := driver.Agy(binary)
	ctx := t.Context()
	handle, err := d.Launch(ctx, driver.Request{Manual: true, Worktree: repo, Brief: "Create the marker", Task: marshal.Task{
		PlanTaskID: "order-1", Worker: "agy", BaseCommit: marshalGit(t, repo, "rev-parse", "HEAD"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	h, err := d.Wait(ctx, handle)
	if err != nil {
		t.Fatal(err)
	}
	return h
}
