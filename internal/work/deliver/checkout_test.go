package deliver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCheckoutNamesAndDiagnostics(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Лойиҳа\n😀")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	name := "файл\n\x1b[2J"
	git := func(_ context.Context, _ string, a ...string) (string, string, int) {
		if a[0] == "worktree" && slices.Contains(a, "-z") {
			return "worktree " + path + "\x00branch refs/heads/main\x00\x00", "", 0
		}
		if a[0] == "--literal-pathspecs" && a[len(a)-1] == name {
			return " D " + name + "\x00", "", 0
		}
		t.Fatal(a)
		return "", "", 1
	}
	open, err := Open(t.Context(), git, path)
	if err != nil || open["main"] != path {
		t.Fatal(open, err)
	}
	files, ok := Own(t.Context(), git, path, []string{name})
	if !ok || !slices.Equal(files, []string{name}) {
		t.Fatal(files)
	}
	for _, err := range []error{&Conflict{Files: files}, &InTheWay{Files: files}, refused("fatal: {\"data\":1}\nstack"), refused("")} {
		if strings.ContainsAny(err.Error(), "\n\x1b{}") || !strings.HasSuffix(err.Error(), ".") {
			t.Fatal(err)
		}
	}
}

func TestDeliveryStopsAtEachRefusal(t *testing.T) {
	for _, cut := range []string{"merge-base", "merge-tree", "commit-tree", "worktree", "diff-tree", "record", "switch", "read-tree", "update-ref"} {
		t.Run(cut, func(t *testing.T) {
			folder := t.TempDir()
			recorded, switched := false, false
			checkout := "base"
			git := func(_ context.Context, _ string, a ...string) (string, string, int) {
				if a[0] == cut {
					return "", "fatal: {\"message\":1}", 128
				}
				switch a[0] {
				case "rev-parse":
					if strings.Contains(a[3], "main") {
						return "base", "", 0
					}
					return "source", "", 0
				case "merge-base":
					return "", "", 1
				case "merge-tree":
					return "tree", "", 0
				case "commit-tree":
					return "result", "", 0
				case "worktree":
					return "worktree " + folder + "\x00branch refs/heads/main\x00", "", 0
				case "symbolic-ref":
					if switched {
						return "refs/heads/other", "", 0
					}
					return "refs/heads/main", "", 0
				case "diff-tree":
					return "", "", 0
				case "read-tree":
					if !recorded || switched || a[3] != checkout {
						t.Fatal(a)
					}
					checkout = a[4]
					return "", "", 0
				default:
					t.Fatal(a)
				}
				return "", "", 1
			}
			_, err := Merge(t.Context(), git, nil, folder, "topic", "main", "Title", "source", func(_, result string) (string, error) { return result, nil }, func(c Checkout) error {
				if c.Result != "result" || c.Base != "base" || c.Folder != folder {
					t.Fatal(c)
				}
				if cut == "record" {
					return errors.New("The decision could not be saved.")
				}
				recorded = true
				switched = cut == "switch"
				return nil
			})
			if err == nil || strings.Contains(err.Error(), "{") || checkout != "base" {
				t.Fatal(cut, err, checkout)
			}
		})
	}
}

func TestUncommittedFilesHaveNoAssumedAuthor(t *testing.T) {
	message := (&InTheWay{Files: []string{"main.go"}}).Error()
	if strings.Contains(message, "your own") || !strings.Contains(message, "main.go") {
		t.Fatal(message)
	}
}
