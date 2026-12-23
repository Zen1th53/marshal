package marshal

import "testing"

func TestConditionalCheckReceipt(t *testing.T) {
	c := Check{Command: "python3 -m unittest", Criteria: []string{"browser works"}}
	task := Task{Checks: []Check{c}}
	for output, want := range map[string]string{
		"[no tests to run]":                     "not run",
		"? example/pkg [no test files]":         "not run",
		"no tests collected":                    "not run",
		"running 0 tests":                       "not run",
		"running 10 tests":                      "verified",
		"# tests 0":                             "not run",
		"Skipped: 0":                            "verified",
		"Skipping browser tests: not installed": "not run",
		"0 tests skipped":                       "verified",
		"# skipped 1":                           "not run",
		"OK (skipped=1)":                        "not run",
		"Browser test skipped: no Chromium":     "not run",
		"1 passed, 1 skipped in 0.10s":          "not run",
		"SKIP: browser unavailable":             "not run",
		"browser check not run":                 "not run",
		"Ran 0 tests in 0.02s":                  "not run",
		"1 passed, 0 skipped":                   "verified",
		"OK (skipped=0)":                        "verified",
		"test_skipped_files ... ok":             "verified",
		"":                                      "verified",
	} {
		h := HandIn{CheckResults: []CheckResult{{Command: c.Command, Criteria: c.Criteria, Passed: true}}, RuntimeObserved: []CommandRecord{{Command: c.Command, Output: output}}}
		if got := CriterionEvidence(task, h, c.Criteria[0]); got.Status != want {
			t.Errorf("%q: got %+v, want %s", output, got, want)
		}
	}
}

func TestSilentConditionalCheck(t *testing.T) {
	r := CommandRecord{Command: "if command -v chromium; then run-browser-tests; fi"}
	if !r.CheckSkipped() {
		t.Fatal("silent conditional was credited")
	}
	r.Output = "1 passed"
	if r.CheckSkipped() {
		t.Fatal("browser runner reported execution")
	}
}

// A check that exited 0 but skipped its tests reads "not run" and still
// leaves the merge to the owner: it is not a merge refusal.
func TestSkippedCheckDoesNotHoldBackTheMerge(t *testing.T) {
	task := Task{PlanTaskID: "order-1", State: HandedIn, ResultCommit: "c1", Checks: []Check{{Command: "python3 -m unittest"}},
		OwnerCheckCommand: "python3 -m unittest", OwnerCheckCommit: "c1", OwnerCheckState: OwnerCheckNotRun, OwnerCheckLine: CheckSkippedReason}
	if state, _ := task.CheckStatus(); state != OwnerCheckNotRun {
		t.Fatalf("state = %q", state)
	}
	if line := task.CheckMergeRefusedLine(); line != "" {
		t.Fatalf("a skipped check refused the merge: %q", line)
	}
}

func TestSkippedExitRetainsAcceptance(t *testing.T) {
	c := Check{Command: "test", Criteria: []string{"works"}}
	task := Task{Criteria: c.Criteria, Checks: []Check{c}}
	h := HandIn{CheckResults: []CheckResult{{Command: c.Command, Criteria: c.Criteria, Passed: true}}, RuntimeObserved: []CommandRecord{{Command: c.Command, Output: "1 passed, 1 skipped"}}}
	if met, _, _ := CriteriaMet(task, h); met != 1 || CriterionEvidence(task, h, "works").Status != "not run" {
		t.Fatal("acceptance and evidence must remain independent")
	}
}

func TestMixedGoPackages(t *testing.T) {
	const empty = "?   \texample/pkg\t[no test files]\n"
	for _, pass := range []string{"ok  \texample/a\t0.003s\n", "ok  \texample/a\t(cached)\n"} {
		r := CommandRecord{Command: "go test ./...", Output: empty + pass}
		if r.CheckSkipped() {
			t.Error("passing package was ignored", pass)
		}
		r.Stderr = "1 skipped"
		if !r.CheckSkipped() {
			t.Error("a real skip was hidden")
		}
	}
}
