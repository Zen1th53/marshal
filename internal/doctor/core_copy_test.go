package doctor

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
)

// Each cause names the file and the command that fixes it.
func TestCoreCopyFailureNamesTheFileAndTheCommand(t *testing.T) {
	for _, name := range []string{constitution.CorePackVersion, constitution.CoreRuntimeVersion, constitution.CoreCapabilities} {
		away := name + " is not a readable file. Run mv " + name + " " + name + ".old && marshal init"
		for _, tc := range []struct {
			cause string
			make  func(path string) error
			want  string
		}{
			{"missing", func(string) error { return nil }, name + " is missing. Run marshal init"},
			{"a folder", func(path string) error { return os.Mkdir(path, 0o700) }, away},
			{"a link to nothing", func(path string) error { return os.Symlink("gone", path) }, away},
			{"a link to a folder", func(path string) error { return os.Symlink(".", path) }, away},
			{"readable", func(path string) error { return os.WriteFile(path, []byte("a: ["), 0o600) }, "another cause"},
		} {
			root := t.TempDir()
			if err := tc.make(filepath.Join(root, name)); err != nil {
				t.Fatal(err)
			}
			if got := coreCopyFailure(root, name, "another cause"); got != tc.want {
				t.Errorf("%s, %s: %q, want %q", name, tc.cause, got, tc.want)
			}
		}
		if got := coreCopyFailure(filepath.Join(t.TempDir(), strings.Repeat("x", 300)), name, "another cause"); got != "another cause" {
			t.Errorf("%s in a folder that cannot be looked at: %q", name, got)
		}
	}
}

func TestCoreCopyThatMayNotBeRead(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, constitution.CoreCapabilities)
	if err := os.WriteFile(path, nil, 0o000); err != nil {
		t.Fatal(err)
	}
	if file, err := os.Open(path); err == nil {
		file.Close()
		t.Skip("this user may read every file")
	}
	if got, want := coreCopyFailure(root, constitution.CoreCapabilities, ""), "CAPABILITIES.yaml cannot be read. Run chmod u+r CAPABILITIES.yaml"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// The line is named when it is known, and how to get Marshal's copy back always.
func TestCoreCopyAdviceNamesTheLine(t *testing.T) {
	const back = ". Nothing has to be done; to get Marshal's copy back, move the file away and run marshal init"
	data, err := os.ReadFile(filepath.Join("..", "..", constitution.CoreCapabilities))
	if err != nil {
		t.Fatal(err)
	}
	good := strings.TrimRight(string(data), "\n") + "\n"
	last := strconv.Itoa(strings.Count(good, "\n") + 1)
	for _, tc := range []struct{ what, name, text, want string }{
		{"accepted", constitution.CoreCapabilities, good, back},
		{"an unknown key", constitution.CoreCapabilities, good + "synthetic_key: 1\n", "; line " + last + " is not accepted" + back},
		{"a value that is not supported", constitution.CoreCapabilities, strings.Replace(good, "version: ", "version: 9", 1), back},
		{"does not parse", constitution.CoreCapabilities, "invalid: [\n", "; line 1 does not parse" + back},
		{"keys of another file", constitution.CorePackVersion, "synthetic_key: 1\n", back},
	} {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, tc.name), []byte(tc.text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := coreCopyAdvice(root, tc.name); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.what, got, tc.want)
		}
	}
	if got := coreCopyAdvice(t.TempDir(), constitution.CoreCapabilities); got != back {
		t.Errorf("a file that is gone: %q", got)
	}
}
