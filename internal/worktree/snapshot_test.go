package worktree

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

// carriedWork is a repository with a base, two results on it and the commit a new
// attempt starts from. Each is a version of a.txt; "" leaves the file as in base.
type carriedWork struct {
	*cutStart
	base string
}

func newCarriedWork(t *testing.T) *carriedWork {
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "test")
		t.Setenv("GIT_"+who+"_EMAIL", "test@example.invalid")
	}
	c := newCutStart(t)
	return &carriedWork{c, c.request.BaseCommit}
}

func (c *carriedWork) version(files map[string]string) string {
	c.t.Helper()
	c.git("checkout", "-q", "--detach", c.base)
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(c.repo, name), []byte(text), 0o600); err != nil {
			c.t.Fatal(err)
		}
	}
	c.git("add", "a.txt", "sub")
	c.git("commit", "-q", "--allow-empty", "-m", "version")
	return c.git("rev-parse", "HEAD")
}

func TestJoinAddsOneChangeToAnother(t *testing.T) {
	c := newCarriedWork(t)
	a, b := c.version(map[string]string{"a.txt": "one\n"}), c.version(map[string]string{"sub/b.txt": "two\n"})
	joined, err := c.manager.Join(t.Context(), c.base, a, c.base, b)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.git("show", joined+":a.txt") + c.git("show", joined+":sub/b.txt"); got != "onetwo" || c.git("rev-parse", joined+"^") != c.base {
		t.Errorf("joined to %q on %s", got, c.git("rev-parse", joined+"^"))
	}
	if again, err := c.manager.Join(t.Context(), c.base, joined, c.base, b); err != nil || again != joined {
		t.Errorf("the same change once more: %s, %v", again, err)
	}
	other := c.version(map[string]string{"a.txt": "three\n"})
	if got, err := c.manager.Join(t.Context(), c.base, a, c.base, other); !errors.Is(err, ErrWorkConflicts) || got != "" {
		t.Errorf("the same line in both: %q, %v", got, err)
	}
	if _, err := c.manager.Join(t.Context(), c.base, a, "0000000000000000000000000000000000000000", b); err == nil || errors.Is(err, ErrWorkConflicts) {
		t.Errorf("a commit that is not there: %v", err)
	}
}

// The staged result of a replay is recognised again; anything beside it is not.
// Work that clashes with its new base is left for the worker, never taken as whole.
func TestReplayIsVerifiedOnlyAsItWasStaged(t *testing.T) {
	c := newCarriedWork(t)
	result := c.version(map[string]string{"a.txt": "mine\n"})
	for name, tc := range map[string]struct {
		onto  map[string]string
		after func(path string) error
		clash bool
		ok    bool
	}{
		"as staged":           {onto: map[string]string{"sub/b.txt": "newer\n"}, ok: true},
		"edited since":        {onto: map[string]string{"sub/b.txt": "newer\n"}, after: func(p string) error { return os.WriteFile(filepath.Join(p, "a.txt"), []byte("x"), 0o600) }},
		"with a file beside":  {onto: map[string]string{"sub/b.txt": "newer\n"}, after: func(p string) error { return os.WriteFile(filepath.Join(p, "more.txt"), []byte("x"), 0o600) }},
		"clashes with a base": {onto: map[string]string{"a.txt": "theirs\n"}, clash: true},
	} {
		t.Run(name, func(t *testing.T) {
			onto := c.version(tc.onto)
			made, err := c.manager.Prepare(t.Context(), model.WorktreeRequest{TaskID: "TASK-" + onto[:12], Branch: "marshal/run/" + onto[:12], BaseCommit: onto})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				c.git("worktree", "remove", "--force", made.Path)
				c.git("branch", "-D", "marshal/run/"+onto[:12])
			})
			replay := Replay{Base: c.base, Result: result, Onto: onto, Owner: true}
			if err := c.manager.ApplyReplay(t.Context(), made.Path, replay); err != nil {
				t.Fatal(err)
			}
			if clash, err := UnmergedPaths(t.Context(), made.Path); err != nil || clash != tc.clash {
				t.Fatalf("clash %v, %v", clash, err)
			}
			if tc.after != nil {
				if err := tc.after(made.Path); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.manager.VerifyReplay(t.Context(), made.Path, replay); (err == nil) != tc.ok {
				t.Errorf("verified: %v", err)
			}
		})
	}
}
