package files

import (
	"os"
	"slices"
	"testing"
)

func TestNamesBelowEmptyGitFolder(t *testing.T) {
	t.Chdir(t.TempDir())
	// A Git lookup must fail with exec.ErrDot before any program starts.
	t.Setenv("GODEBUG", "execerrdot=1")
	t.Setenv("PATH", ".")
	if err := os.WriteFile("git", nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(".git", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("project", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("project/main.go", nil, 0o600); err != nil {
		t.Fatal(err)
	}

	names, err := Names(t.Context(), "project")
	if err != nil || !slices.Equal(names, []string{"main.go"}) {
		t.Fatalf("Names returned %v, %v", names, err)
	}
}
