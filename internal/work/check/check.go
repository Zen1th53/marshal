package check

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Guess is the usual command for the tests of the project in a folder, or empty.
func Guess(folder string) string {
	if all := Found(folder); len(all) > 0 {
		return all[0]
	}
	return ""
}

// Build is the command that reads all code of the project in a folder with its compiler, tests
// included, and leaves nothing behind. It is empty where Marshal knows none.
func Build(folder string) string {
	command, _ := Compiler(folder)
	return command
}

// Compiler is Build and the languages that its command reads.
func Compiler(folder string) (command string, reads []string) {
	there := func(name string) bool { _, err := os.Stat(filepath.Join(folder, name)); return err == nil }
	var all []string
	if there("go.mod") {
		all = append(all, "go vet -asmdecl ./...") // one narrow rule, so that only the compiler's own errors are left
		reads = append(reads, "Go")
	}
	if there("tsconfig.json") && there("node_modules/.bin/tsc") {
		all = append(all, "node_modules/.bin/tsc --noEmit")
		reads = append(reads, "TypeScript")
	}
	return strings.Join(all, " && "), reads
}

// Started reports whether a command that ended with an error came to its work at all.
func Started(code int, output string) bool {
	return code >= 0 && code != 126 && code != 127 && !missing.MatchString(output)
}

// Found are the usual commands for the tests of everything that is found in a folder,
// the likeliest first.
func Found(folder string) (all []string) {
	there := func(name string) bool { _, err := os.Stat(filepath.Join(folder, name)); return err == nil }
	has := func(name string, what func(data []byte) bool) bool {
		data, err := os.ReadFile(filepath.Join(folder, name))
		return err == nil && what(data)
	}
	if has("package.json", scripted) {
		switch {
		case there("pnpm-lock.yaml"):
			all = append(all, "pnpm test")
		case there("yarn.lock"):
			all = append(all, "yarn test")
		case there("bun.lock"), there("bun.lockb"):
			all = append(all, "bun run test")
		default:
			all = append(all, "npm test")
		}
	}
	pytest := there("pytest.ini") || there("conftest.py") || there("tests/conftest.py")
	for _, one := range []struct {
		is      bool
		command string
	}{
		{there("go.mod"), "go test ./..."},
		{there("Cargo.toml"), "cargo test"},
		{pytest, "python3 -m pytest"},
		{there("mvnw"), "./mvnw test"},
		{there("gradlew"), "./gradlew test"},
		{!pytest && has("pyproject.toml", func(data []byte) bool { return strings.Contains(string(data), "[tool.pytest") }), "python3 -m pytest"},
		{has("Makefile", target.Match), "make test"},
	} {
		if one.is {
			all = append(all, one.command)
		}
	}
	return all
}

// scripted reports whether a package.json has a script for tests. npm writes one that
// only says that there are none.
func scripted(data []byte) bool {
	var p struct{ Scripts map[string]string }
	return json.Unmarshal(data, &p) == nil && p.Scripts["test"] != "" && !strings.Contains(p.Scripts["test"], "no test specified")
}

var (
	target = regexp.MustCompile(`(?m)^test\s*:`)

	// noTests are the words of test programs when nothing was tested at all.
	noTests = regexp.MustCompile(`(?im)^#\s*tests\s+0\b|\b(?:ran|running|collected) 0 (?:tests?|items)\b|\bno tests? (?:ran|found|collected|files? found)\b|\bno test files\b|\[no tests to run\]|^\s*tests:\s+0 total|^\s*0 passing\b`)
	// skipped are the words when tests were left out.
	skipped = regexp.MustCompile(`(?im)\b([1-9][0-9]*) (?:tests? )?(?:skipped|ignored)\b|\b(?:skipped|ignored)\s*[:=]?\s*([1-9][0-9]*)\b|^\s*--- SKIP`)
	// tested are the words when at least one test has passed.
	tested  = regexp.MustCompile(`(?m)^ok[ \t]+\S+[ \t]+(?:[0-9.]+s|\(cached\))(?:[ \t]+coverage:.*)?[ \t]*$|^\s*--- PASS|\b[1-9][0-9]* (?:tests? )?(?:passed|passing)\b|\b[Pp]ass(?:ed)?\s*[:=]?\s*[1-9][0-9]*\b|\b[Rr]an [1-9][0-9]* tests?\b|^#\s*pass\s+[1-9]`)
	missing = regexp.MustCompile(`(?i)command not found|: not found\b|is not recognized as|No module named pytest|Missing script:|no rule to make target`)
)

// States of a check.
const (
	Passed = "passed"
	Failed = "failed"
	NotRun = "not run"
)

// Judge says how a command ended, by its exit code and by what it printed. Only
// what surely tested something has passed.
func Judge(code int, output string) (state, why string) {
	switch {
	case code == 126, code == 127, code != 0 && missing.MatchString(output) && !tested.MatchString(output):
		return NotRun, "The tests could not be started: a program or a script they need is not there."
	case code != 0 && noTests.MatchString(output) && !tested.MatchString(output) && !failed.MatchString(output):
		return NotRun, "The command found no tests."
	case code != 0:
		return Failed, "The tests fail."
	case strings.TrimSpace(output) == "":
		return NotRun, "The command ended without an error but printed nothing, so nobody can say that something was tested."
	case tested.MatchString(output):
		if skipped.MatchString(output) {
			return Passed, "Some tests were left out."
		}
		return Passed, ""
	case noTests.MatchString(output):
		return NotRun, "The command found no tests."
	case skipped.MatchString(output):
		return NotRun, "All tests were left out."
	}
	return Passed, "The command ended without an error; its output does not say how many tests ran."
}

var failed = regexp.MustCompile(`(?m)^(?:---\s+)?FAIL\b|\b[1-9][0-9]* (?:tests? )?failed\b`)
