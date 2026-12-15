package app

import (
	"strings"
	"testing"
)

func TestCheckReasonDiagnostics(t *testing.T) {
	for _, tc := range []struct{ output, want string }{
		{"npm ERR! code ENOENT\nlog saved\n}", "npm ERR! code ENOENT"},
		{"}\n]\nexit status 1", ""},
		{"!==\n123\n'[]'", ""},
		{"[marshal] reused error/node_modules\nlast message\n123\n}", "last message"},
		{"fAiLuRe near start\nmore output", "fAiLuRe near start"},
		{"failed here\nFAILURE\nERROR occurred\nNo such file\nCannot find module\nfile not found\nsh: tool: command not found", "sh: tool: command not found"},
		{"npm ERR! code 1\nError: wrong value", "Error: wrong value"},
		{"--- FAIL: TestSum\nsum_test.go:9: wrong\nnpm ERR! code 1", "sum_test.go:9: wrong"},
		{"Traceback (most recent call last):\n  File \"sum.py\", line 3, in run\n}\n[marshal] failed\nValueError", "ValueError (sum.py:3)"},
		{"AssertionError: mismatch\nat f (sum.js:4:1)\nnpm ERR! code 1", "AssertionError: mismatch (sum.js:4)"},
	} {
		if got := checkReasonLine(tc.output); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.output, got, tc.want)
		}
	}
}

func TestCheckDependencyRefusal(t *testing.T) {
	for _, diagnostic := range []string{"sh: 1: vitest: not found", "vitest: command not found", "Error: Cannot find module 'vitest'"} {
		reply := plainMergeRefusal(mergeCheckRefused + "vitest failed (exit 127)" + mergeCheckOnHead + " " + diagnostic)
		want := "What failed: " + diagnostic + "\n" + `The check runs in a clean checkout of the hand-in; see "Where checks run" in the docs.` + "\nThe check's output: " + diagnostic
		if !strings.Contains(reply, want) {
			t.Errorf("reply = %q", reply)
		}
	}
	if missingCheckDependency("Expected record not found") {
		t.Error("ordinary assertion treated as missing tool")
	}
}
