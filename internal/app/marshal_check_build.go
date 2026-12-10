package app

import (
	"context"
	"regexp"
	"strings"
)

// MarshalOrderCheckBuild is the Marshal's rule for writing the check of a
// task or an order: it must at least build the code in the project's own way.
const MarshalOrderCheckBuild = "When you write the check for a task or an order, it must at least build the code in the project's own way, never only a grep: for a Go project run `go build -o /dev/null ./...` first, and add the project's own test command only if the owner set one. A grep may be added on top of the build, never instead of it."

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
	front := marshalProposedCheck{Command: build, Criteria: append([]string(nil), criteria...)}
	return append([]marshalProposedCheck{front}, checks...)
}
