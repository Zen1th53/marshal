package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// With no accepted architecture there is nothing to verify: the check says
// so and exits with its own non-zero status, never 0.
func TestArchitectureCheckWithoutArchitectureIsUnchecked(t *testing.T) {
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	root := cliRepo(t).Path()
	if _, stderr, code := runCLI(t, root, "init"); code != 0 {
		t.Fatalf("init exited %d: %s", code, stderr)
	}
	stdout, stderr, code := runCLI(t, root, "architecture", "check")
	if code != architectureExitUnchecked || !strings.Contains(stdout, "Architecture UNCHECKED") || stderr != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	stdout, _, code = runCLI(t, root, "--json", "architecture", "check")
	var report archconform.Report
	if code != architectureExitUnchecked || json.Unmarshal([]byte(stdout), &report) != nil || report.Status == "" {
		t.Fatalf("json exit %d: %q", code, stdout)
	}
	if _, _, code = runCLI(t, root, "architecture", "check", "extra"); code != 2 {
		t.Fatalf("an extra argument exited %d", code)
	}
}

func TestArchitectureReportText(t *testing.T) {
	r := archconform.Report{Status: archconform.Partial, Commit: "0123456789abcdef", Contract: "shop rev 3", InScope: 3, Checked: 2, Files: 5,
		Languages:     map[string]archconform.LanguageCount{"Go": {Files: 2, Checked: 2, Adapter: true}, "Rust": {Files: 1}},
		Findings:      []archconform.Finding{},
		Unknown:       []archconform.Finding{{Kind: archconform.KindNoAdapter, File: "native/x.rs", Part: "native", Reason: "Rust"}},
		UnknownCounts: map[string]int{archconform.KindNoAdapter: 1}, UnownedOther: 2, SkippedSource: 4}
	text := architectureReportText(r)
	for _, want := range []string{"Architecture PARTIAL at 0123456789ab (shop rev 3)", "Go 2/2", "Rust 1 (imports not read)", "Failed rules: 0", "no_adapter: 1", "native/x.rs", "not verified", "not a failure): 2", "not held to the ownership rule: 4"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "Out of date") {
		t.Fatalf("a report with nothing out of date says so:\n%s", text)
	}
	// A dependency no import uses any more is listed apart from the failed
	// and the undecided rules.
	r.Sync = []archconform.Finding{{Kind: archconform.KindUnusedDependency, Part: "api", Uses: "store"}}
	r.Findings = []archconform.Finding{{Kind: archconform.KindEmptiedPart, Part: "tools", Reason: "it had 2 source file(s) when the architecture was accepted"}}
	text = architectureReportText(r)
	for _, want := range []string{"Out of date (not a failure; the next revision drops them): 1", "unused_dependency: api → store is declared and no import uses it any more", "Failed rules: 1", "emptied_part: part tools has no source file left: it had 2 source file(s)"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	r.Findings = []archconform.Finding{}
	// VERIFIED names the limit the Board's badge names instead of claiming
	// every possible rule passed.
	verified := architectureReportText(archconform.Report{Status: archconform.Verified, Commit: "c", Contract: "shop rev 3"})
	if !strings.Contains(verified, "Every rule Marshal checks passed") || !strings.Contains(verified, "read from source text") {
		t.Fatalf("verified text:\n%s", verified)
	}
	for i := 0; i < architectureShown+5; i++ {
		r.Findings = append(r.Findings, archconform.Finding{Kind: archconform.KindUnowned, File: "x.go"})
	}
	r.Status = archconform.Drifted
	if text = architectureReportText(r); !strings.Contains(text, "and 5 more") || !strings.Contains(text, "Failed rules: 25") || !strings.Contains(text, "does not match") {
		t.Fatalf("drifted text:\n%s", text)
	}
}

// A clone without Marshal state has no accepted architecture to check
// against: the check says Marshal is not set up, exits 2, never 0, and
// creates no state.
func TestArchitectureCheckWithoutMarshalState(t *testing.T) {
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	root := cliRepo(t).Path()
	stdout, stderr, code := runCLI(t, root, "architecture", "check")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "isn't set up in this project") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(root, statepath.DirName)); !os.IsNotExist(err) {
		t.Fatalf("the check created Marshal state: %v", err)
	}
}

// A revision that is not a commit name is refused before anything is
// opened, even in a project with no Marshal state.
func TestArchitectureCheckRefusesABadRevisionFirst(t *testing.T) {
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	root := cliRepo(t).Path()
	for _, bad := range []string{"--output=x", "HEAD..main", "-p"} {
		_, stderr, code := runCLI(t, root, "architecture", "check", "--commit", bad)
		if code != 2 || !strings.Contains(stderr, "--commit must be a commit id") {
			t.Fatalf("%s: exit %d, stderr %q", bad, code, stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(root, statepath.DirName)); !os.IsNotExist(err) {
		t.Fatalf("the check created Marshal state: %v", err)
	}
}
