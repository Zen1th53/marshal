//go:build linux || darwin

// Package tmuxshim puts a fake tmux first on PATH, for tests that must prove
// a path never calls tmux. The fake records every call and fails.
//
// It sees every tmux found through PATH, by the test or by any process below
// it that keeps the PATH. It cannot see a call by absolute path, so install
// it before the code under test looks tmux up and remembers where it is.
//
// Test support only; production code must not import it.
package tmuxshim

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// ExitCode is what the fake exits with. The real tmux never uses it, so a
// caller cannot take it for "no server" or "no such session".
const ExitCode = 97

// Call is one recorded call.
type Call struct {
	Args      []string // without the program name
	ParentPID int      // the process that ran it
	Dir       string   // where it ran
}

func (c Call) String() string {
	return fmt.Sprintf("tmux %q (from process %d in %s)", c.Args, c.ParentPID, c.Dir)
}

// Shim is an installed fake.
type Shim struct {
	t     testing.TB
	bin   string
	calls string
}

// The script uses only what sh has built in, so it works whatever else PATH
// holds. Each call gets a file of its own, claimed with noclobber, so calls
// made at the same time cannot mix. (true, not ":": a failed redirection of a
// special builtin ends some shells.) The record is NUL-separated and ends
// with a marker, which tells a finished one from one still being written.
const script = `#!/bin/sh
set -C
n=0
while ! { true >"%[1]s/$$-$n"; } 2>/dev/null; do
	n=$((n + 1))
	[ "$n" -lt 10000 ] || break
done
set +C
{
	printf '%%s\0' "$PPID" "$PWD" "$@"
	printf 'end'
} >"%[1]s/$$-$n"
echo "tmux is not available in this test" >&2
exit %[2]d
`

// Install puts the fake first on PATH until the test ends.
func Install(t testing.TB) *Shim {
	t.Helper()
	dir := t.TempDir()
	if strings.ContainsAny(dir, "\"$`\\") {
		t.Fatalf("temporary directory %q cannot be written into a script", dir)
	}
	s := &Shim{t: t, bin: filepath.Join(dir, "bin"), calls: filepath.Join(dir, "calls")}
	for _, d := range []string{s.bin, s.calls} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.bin, "tmux"), fmt.Appendf(nil, script, s.calls, ExitCode), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", s.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return s
}

// Dir is the directory that holds the fake, for a PATH the test builds.
func (s *Shim) Dir() string { return s.bin }

// Calls returns the calls recorded so far, in no particular order.
func (s *Shim) Calls() []Call {
	s.t.Helper()
	files, err := os.ReadDir(s.calls)
	if err != nil {
		s.t.Fatal(err)
	}
	var calls []Call
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(s.calls, f.Name()))
		if err != nil {
			s.t.Fatal(err)
		}
		fields := strings.Split(string(data), "\x00")
		if len(fields) < 3 || fields[len(fields)-1] != "end" {
			// Still being written, or cut off: a call all the same.
			calls = append(calls, Call{Args: []string{"(unfinished record)"}})
			continue
		}
		parent, _ := strconv.Atoi(fields[0])
		calls = append(calls, Call{Args: fields[2 : len(fields)-1], ParentPID: parent, Dir: fields[1]})
	}
	return calls
}

// AssertNoCalls fails the test if anything called tmux.
func (s *Shim) AssertNoCalls() {
	s.t.Helper()
	for _, call := range s.Calls() {
		s.t.Errorf("tmux was called: %s", call)
	}
}
