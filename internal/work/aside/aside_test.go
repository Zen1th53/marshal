package aside

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRollbackPreservesEditsAndIndex(t *testing.T) {
	for _, change := range []string{"file", "staged", "checkout", "reset", ""} {
		t.Run(change, func(t *testing.T) {
			restored, dropped, reset := false, false, false
			f := Files{Folder: "project", Branch: "main", Base: "base", Names: []string{"a"}}
			f.Git = func(_ context.Context, _ string, args ...string) (string, string, int) {
				if args[0] == "--literal-pathspecs" {
					args = args[1:]
				}
				switch args[0] {
				case "symbolic-ref":
					return "refs/heads/main", "", 0
				case "rev-parse":
					return "base", "", 0
				case "status":
					if change == "file" {
						return " M a", "", 0
					}
				case "diff":
					if change == "staged" {
						return "", "", 1
					}
				case "read-tree":
					if !slices.Equal(args, []string{"read-tree", "-m", "-u", "base", "backup"}) {
						t.Fatal(args)
					}
					if change == "checkout" {
						return "", "", 128
					}
					restored = true
				case "reset":
					if args[2] != "original" {
						t.Fatal(args)
					}
					if change == "reset" {
						return "", "", 128
					}
					reset = true
				case "update-ref":
					dropped = true
				default:
					t.Fatal(args)
				}
				return "", "", 0
			}
			err := f.Back(t.Context(), Kept{Commit: "backup", index: "original"}, "saved")
			if change == "" {
				if err != nil || !restored || !dropped || !reset {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "saved") || !strings.Contains(err.Error(), "project") || dropped || restored != (change == "reset") {
				t.Fatal(change, err)
			}
		})
	}
}

func TestCommitRollbackLeavesNewStagingAlone(t *testing.T) {
	for _, undo := range []int{0, 1} {
		checks, updates := 0, 0
		f := Files{Folder: "project", Branch: "main", Base: "base", Names: []string{"a"}}
		f.Git = func(_ context.Context, _ string, args ...string) (string, string, int) {
			if args[0] == "--literal-pathspecs" {
				args = args[1:]
			}
			switch args[0] {
			case "symbolic-ref":
				return "refs/heads/main", "", 0
			case "rev-parse":
				return "base", "", 0
			case "diff":
				checks++
				if checks == 2 {
					return "", "", 1
				}
			case "update-ref":
				updates++
				if updates == 2 {
					return "", "", undo
				}
			default:
				t.Fatal("unexpected index write", args)
			}
			return "", "", 0
		}
		err := f.Commit(t.Context(), Kept{Commit: "backup", index: "original"}, "main")
		if err == nil || updates != 2 || strings.Contains(err.Error(), "was undone") != (undo == 0) {
			t.Fatal(err)
		}
	}
}

func TestUntrackedCopyCannotBeSavedWithStagedDeletion(t *testing.T) {
	f := Files{Folder: t.TempDir(), Names: []string{"conf.local"}}
	if err := os.WriteFile(filepath.Join(f.Folder, "conf.local"), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	f.Git = func(_ context.Context, _ string, args ...string) (string, string, int) {
		if args[0] == "check-ignore" {
			return "", "", 1
		}
		if slices.Contains(args, "--cached") {
			return "conf.local\x00", "", 0
		}
		return "", "", 0
	}
	if f.Fit(t.Context()) {
		t.Fatal("saving would track the local copy again")
	}
}
