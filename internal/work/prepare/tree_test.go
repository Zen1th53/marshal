package prepare

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestTreePaths(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"orders[1]", "node.json", "notes"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("shop"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var calls []string
	git := func(_ context.Context, dir string, args ...string) (string, string, int) {
		if args[0] == "rev-parse" {
			return "", "not a git repository (or any", 1
		}
		if args[0] == "init" {
			calls = append(calls, "init")
			return "", "", 0
		}
		at := slices.Index(args, "--")
		if dir != folder || args[0] != "--literal-pathspecs" || at < 0 || !slices.Equal(args[at+1:], []string{"orders[1]", "node.json"}) || args[1] == "commit" && !slices.Contains(args, "--only") {
			t.Fatal(args)
		}
		calls = append(calls, args[1])
		return "", "", 0
	}
	if err := CommitTree(t.Context(), git, folder, []string{"orders[1]"}, []string{"node.json"}); err != nil || !slices.Equal(calls, []string{"init", "add", "commit"}) {
		t.Fatal(calls, err)
	}
	if CommitTree(t.Context(), git, folder, []string{"."}, nil) == nil {
		t.Fatal("accepted entire folder")
	}
}

func TestTreeRetryAndMissingIdentity(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "node.json"), []byte("tree"), 0600); err != nil {
		t.Fatal(err)
	}
	tracked, changed := true, false
	git := func(_ context.Context, _ string, args ...string) (string, string, int) {
		if args[0] == "rev-parse" {
			return "", "", 1
		}
		if args[0] != "--literal-pathspecs" || args[len(args)-1] != "node.json" {
			t.Fatal(args)
		}
		switch args[1] {
		case "ls-files":
			if !tracked {
				return "", "", 1
			}
		case "diff":
			if !slices.Contains(args, "HEAD") {
				t.Error(args)
			}
			if changed {
				return "", "", 1
			}
		default:
			t.Fatal(args)
		}
		return "", "", 0
	}
	missing := os.ErrPermission
	retry := func() error {
		return CommitTree(t.Context(), git, folder, []string{"node.json"}, nil, func() error { return missing })
	}
	if err := retry(); err != nil {
		t.Fatal(err)
	}
	changed = true
	if err := retry(); err != missing {
		t.Fatal(err)
	}
	changed, tracked = false, false
	if err := retry(); err != missing {
		t.Fatal(err)
	}
}
