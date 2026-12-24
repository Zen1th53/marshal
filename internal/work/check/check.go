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
	there := func(name string) bool { _, err := os.Stat(filepath.Join(folder, name)); return err == nil }
	if data, err := os.ReadFile(filepath.Join(folder, "package.json")); err == nil {
		var p struct{ Scripts map[string]string }
		// npm writes a script that only says that there are no tests.
		if json.Unmarshal(data, &p) == nil && p.Scripts["test"] != "" && !strings.Contains(p.Scripts["test"], "no test specified") {
			switch {
			case there("pnpm-lock.yaml"):
				return "pnpm test"
			case there("yarn.lock"):
				return "yarn test"
			case there("bun.lock"), there("bun.lockb"):
				return "bun run test"
			}
			return "npm test"
		}
	}
	switch {
	case there("go.mod"):
		return "go test ./..."
	case there("Cargo.toml"):
		return "cargo test"
	case there("pytest.ini"), there("conftest.py"), there("tests/conftest.py"):
		return "python3 -m pytest"
	case there("mvnw"):
		return "./mvnw test"
	case there("gradlew"):
		return "./gradlew test"
	}
	if data, err := os.ReadFile(filepath.Join(folder, "pyproject.toml")); err == nil && strings.Contains(string(data), "[tool.pytest") {
		return "python3 -m pytest"
	}
	if data, err := os.ReadFile(filepath.Join(folder, "Makefile")); err == nil && target.Match(data) {
		return "make test"
	}
	return ""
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
