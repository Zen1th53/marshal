package app

import (
	"context"
	"regexp"
	"strings"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// MarshalOrderCheckBuild is the Marshal's rule for writing the check of a
// task or an order: it must at least build the code in the project's own way.
const MarshalOrderCheckBuild = "When you write the check for a task or an order, it must at least build the code in the project's own way, never only a grep: for a Go project run `go build -o /dev/null ./...` first, and add the project's own test command only if the owner set one. A grep may be added on top of the build, never instead of it. A check you write must run the code in the project's own way in any language, never only grep, test -f or true: for a Python project run the entry point with `python3 -B <entry>` or import the changed modules with `python3 -B -c \"import <module>\"` (never compileall or py_compile: they write __pycache__ even with PYTHONDONTWRITEBYTECODE set); for a Node project run `node --check <changed file>` on each changed file, or the project's `npm test` if the owner set one; for Go the build above is the gate. A grep may stay beside the run step. The Board shows a hint on the task card when a check you wrote does not run any code."

// goBuildCheckCommand is the build step added in front of a Go project's
// check. It writes no binary, as a check's source tree is read-only.
const goBuildCheckCommand = "go build -o /dev/null ./..."

var checkSegmentSplit = regexp.MustCompile(`&&|\|\||[;|\n]`)

// projectBuildCheckCommand returns the build command of the project at repo
// when it is known, and "" for a project kind that is not known. A tracked
// go.mod at the repository root marks a Go project.
func projectBuildCheckCommand(ctx context.Context, repo string) string {
	if repo == "" {
		return ""
	}
	out, err := gitMarshal(ctx, repo, "ls-tree", "-z", "--name-only", "HEAD")
	if err != nil {
		return ""
	}
	for _, name := range strings.Split(out, "\x00") {
		if name == "go.mod" {
			return goBuildCheckCommand
		}
	}
	return ""
}

// checkHasBuildStep reports whether a check command runs the build as one of
// its steps: a command segment that starts with the build command.
func checkHasBuildStep(command string) bool {
	for _, segment := range checkSegmentSplit.Split(command, -1) {
		if strings.HasPrefix(strings.TrimSpace(segment), "go build") {
			return true
		}
	}
	return false
}

// inertCheckWords are commands that only look at text or files, or do
// nothing: a check made of them alone never runs the project's code.
var inertCheckWords = map[string]bool{
	"grep": true, "egrep": true, "fgrep": true, "rg": true, "test": true,
	"[": true, "[[": true, "true": true, ":": true, "cd": true,
	"echo": true, "cat": true, "ls": true, "head": true, "tail": true, "wc": true,
	"sort": true, "uniq": true, "cut": true, "sed": true, "awk": true, "find": true,
	"stat": true, "false": true,
}

var checkEnvAssign = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

var checkQuoted = regexp.MustCompile(`"[^"]*"|'[^']*'`)

// checkRunsCode reports whether a check command has a step that is not only
// a text or file look (grep, test, true, cat, echo and the like). Quoted text
// is blanked first, so a separator inside a grep pattern does not start a
// step. It is a rough guess that only feeds a hint: nothing is refused by it.
func checkRunsCode(command string) bool {
	command = checkQuoted.ReplaceAllString(command, "x")
	for _, segment := range checkSegmentSplit.Split(command, -1) {
		fields := strings.Fields(strings.TrimLeft(strings.TrimSpace(segment), "!( "))
		for len(fields) > 0 && checkEnvAssign.MatchString(fields[0]) {
			fields = fields[1:]
		}
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "git" && len(fields) > 1 && fields[1] == "grep" {
			continue
		}
		if !inertCheckWords[fields[0]] {
			return true
		}
	}
	return false
}

// MarshalCheckTextOnlyHint is the plain hint shown on the task card of a
// check the Marshal wrote that does not run any code.
const MarshalCheckTextOnlyHint = "this check only looks at text; it does not run the code"

// MarshalCheckHint returns the hint for one check on its own, or "" for none.
// It is display only and never refuses anything. A check that is not marked
// as the Marshal's own (the owner's check) never gets one. The Board judges a
// task's checks together with MarshalChecksHint.
func MarshalCheckHint(check marshal.Check) string {
	return MarshalChecksHint([]marshal.Check{check})
}

// MarshalChecksHint judges all of a task's checks together: the hint shows
// only when some check is Marshal-written and no check at all runs code, so a
// build step in front of a grep silences it. An owner's check never gets one.
func MarshalChecksHint(checks []marshal.Check) string {
	written := false
	for _, c := range checks {
		if strings.TrimSpace(c.Command) == "" {
			continue
		}
		if checkRunsCode(c.Command) {
			return ""
		}
		if c.MarshalWritten {
			written = true
		}
	}
	if !written {
		return ""
	}
	return MarshalCheckTextOnlyHint
}

// withBuildCheck puts the project's build step in front of a proposed task's
// checks when its project's build command is known and no check has one. The
// build check carries the task's own criteria, verbatim.
func withBuildCheck(checks []marshalProposedCheck, criteria []string, build string) []marshalProposedCheck {
	if build == "" {
		return checks
	}
	for _, check := range checks {
		if checkHasBuildStep(check.Command) {
			return checks
		}
	}
	front := marshalProposedCheck{Command: build, Criteria: append([]string(nil), criteria...), ownerSet: true}
	return append([]marshalProposedCheck{front}, checks...)
}
