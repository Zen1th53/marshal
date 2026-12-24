package check

import (
	"os"
	"path/filepath"
	"testing"
)

func TestJudge(t *testing.T) {
	for _, c := range []struct {
		code   int
		output string
		want   string
	}{
		{0, "ok  \tx/a\t0.21s\n?   \tx/b\t[no test files]\n", Passed},
		{0, "ok  \tx/a\t(cached)\n", Passed},
		{0, "ok  \tx/a\t0.21s\tcoverage: 80.0% of statements\n", Passed},
		{0, "?   \tx/b\t[no test files]\n", NotRun},
		{0, "ok  \tx/a\t0.21s [no tests to run]\n", NotRun},
		{1, "--- FAIL: TestX (0.00s)\nFAIL\tx/a\t0.2s\n?   \tx/b\t[no test files]\n", Failed},
		{1, "x.go:3: undefined: y\nFAIL\tx/a [build failed]\n", Failed},
		{0, "Tests:       12 passed, 12 total\n", Passed},
		{0, "Tests:       0 total\n", NotRun},
		{0, "3 skipped in 0.1s\n", NotRun},
		{0, "10 passed, 2 skipped in 0.1s\n", Passed},
		{5, "no tests ran in 0.01s\n", NotRun},
		{1, "1 failed, 10 passed in 0.1s\n", Failed},
		{127, "sh: vitest: command not found\n", NotRun},
		{1, "sh: jest: command not found\nnpm ERR! Test failed.\n", NotRun},
		{1, "10 passed\nerror: page not found: 1 failed\n", Failed},
		{0, "", NotRun},
		{0, "all good\n", Passed},
		{0, "running 0 tests\n\ntest result: ok. 0 passed; 0 failed; 0 ignored\n", NotRun},
		{0, "running 2 tests\ntest result: ok. 2 passed; 0 failed; 0 ignored\nrunning 0 tests\n", Passed},
	} {
		if got, why := Judge(c.code, c.output); got != c.want || got != Passed && why == "" {
			t.Errorf("%d %q: %s, %s", c.code, c.output, got, why)
		}
	}
}

func TestGuess(t *testing.T) {
	for name, c := range map[string][2]string{
		"go":        {"go.mod", "module x"},
		"npm":       {"package.json", `{"scripts":{"test":"vitest"}}`},
		"none":      {"package.json", `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`},
		"make test": {"Makefile", "all:\n\ntest: all\n"},
	} {
		folder := t.TempDir()
		os.WriteFile(filepath.Join(folder, c[0]), []byte(c[1]), 0o600)
		want := map[string]string{"go": "go test ./...", "npm": "npm test", "none": "", "make test": "make test"}[name]
		if got := Guess(folder); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
