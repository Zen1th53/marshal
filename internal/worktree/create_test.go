package worktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

type cutStart struct {
	t       *testing.T
	repo    string
	target  string
	manager *Manager
	request model.WorktreeRequest
}

func newCutStart(t *testing.T) *cutStart {
	t.Helper()
	repo := testgit.New(t)
	c := &cutStart{t: t, repo: repo.Path()}
	for name, body := range map[string]string{"a.txt": "a\n", "sub/b.txt": "b\n"} {
		path := filepath.Join(c.repo, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c.git("add", "a.txt", "sub")
	c.git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "files")
	root := filepath.Join(c.repo, statepath.DirName, "worktrees")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	c.manager = New(c.repo, root)
	c.target = filepath.Join(root, "TASK-cut")
	c.request = model.WorktreeRequest{TaskID: "TASK-cut", Branch: "marshal/run/cut", BaseCommit: c.git("rev-parse", "HEAD")}
	return c
}

func (c *cutStart) git(args ...string) string {
	c.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", c.repo}, args...)...).CombinedOutput()
	if err != nil {
		c.t.Fatalf("git %v: %s: %v", args, out, err)
	}
	return strings.TrimSpace(string(out))
}

func (c *cutStart) write(name, body string) {
	c.t.Helper()
	path := filepath.Join(c.target, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		c.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		c.t.Fatal(err)
	}
}

// half leaves what a killed Git leaves: a locked registration and a checkout
// without all of its files.
func (c *cutStart) half() {
	c.t.Helper()
	c.git("worktree", "add", "-b", c.request.Branch, c.target, c.request.BaseCommit)
	c.git("worktree", "lock", "--reason", "initializing", c.target)
	if err := os.Remove(filepath.Join(c.target, "a.txt")); err != nil {
		c.t.Fatal(err)
	}
	c.write("sub/b.txt", "")
}

func (c *cutStart) ready(tree model.Worktree, err error) {
	c.t.Helper()
	if err != nil {
		c.t.Fatalf("the task cannot start again: %v", err)
	}
	if tree.Path != c.target || tree.Branch != c.request.Branch || tree.HEAD != c.request.BaseCommit || tree.Dirty {
		c.t.Fatalf("worktree = %#v", tree)
	}
	for name, want := range map[string]string{"a.txt": "a\n", "sub/b.txt": "b\n"} {
		if body, err := os.ReadFile(filepath.Join(tree.Path, name)); err != nil || string(body) != want {
			c.t.Fatalf("%s = %q, %v", name, body, err)
		}
	}
	list, err := c.manager.registrations(c.t.Context(), c.repo)
	if err != nil || len(list) != 2 || list[1].locked {
		c.t.Fatalf("registrations = %#v, %v", list, err)
	}
	if again, err := c.manager.Prepare(c.t.Context(), c.request); err != nil || again.Path != tree.Path {
		c.t.Fatalf("second Prepare = %#v, %v", again, err)
	}
}

// Each step at which the creation of a task's worktree can be cut off leaves
// something else behind. The task starts again from all of them.
func TestCutOffStartIsMadeGood(t *testing.T) {
	for _, step := range []struct {
		name   string
		branch bool // the branch exists, so Resume applies too
		leave  func(c *cutStart)
		aside  int
	}{
		{"empty folder", false, func(c *cutStart) {
			if err := os.Mkdir(c.target, 0o700); err != nil {
				c.t.Fatal(err)
			}
		}, 1},
		{"branch alone", true, func(c *cutStart) { c.git("branch", c.request.Branch, c.request.BaseCommit) }, 0},
		{"files without .git", true, func(c *cutStart) {
			c.git("branch", c.request.Branch, c.request.BaseCommit)
			c.write("sub/b.txt", "")
		}, 1},
		{"locked half checkout", true, (*cutStart).half, 1},
		{"locked registration without folder", true, func(c *cutStart) {
			c.half()
			if err := os.RemoveAll(c.target); err != nil {
				c.t.Fatal(err)
			}
		}, 0},
		{"registration without folder", true, func(c *cutStart) {
			c.git("worktree", "add", "-b", c.request.Branch, c.target, c.request.BaseCommit)
			if err := os.RemoveAll(c.target); err != nil {
				c.t.Fatal(err)
			}
		}, 0},
		{"complete but not recorded", true, func(c *cutStart) {
			c.git("worktree", "add", "-b", c.request.Branch, c.target, c.request.BaseCommit)
		}, 0},
		{"identity of an earlier worktree", true, func(c *cutStart) {
			if _, err := c.manager.Prepare(c.t.Context(), c.request); err != nil {
				c.t.Fatal(err)
			}
			if err := os.RemoveAll(c.target); err != nil {
				c.t.Fatal(err)
			}
		}, 0},
	} {
		calls := map[string]func(*Manager, context.Context, model.WorktreeRequest) (model.Worktree, error){"Prepare": (*Manager).Prepare}
		if step.branch {
			calls["Resume"] = (*Manager).Resume
		}
		for name, call := range calls {
			t.Run(step.name+"/"+name, func(t *testing.T) {
				c := newCutStart(t)
				step.leave(c)
				c.ready(call(c.manager, t.Context(), c.request))
				aside, err := filepath.Glob(c.target + asideMark + "*")
				if err != nil || len(aside) != step.aside {
					t.Fatalf("set aside = %v, %v; want %d", aside, err, step.aside)
				}
			})
		}
	}
}

// Work is never thrown away: a leftover that holds anything of its own is
// refused and stays exactly as it was.
func TestCutOffStartKeepsWork(t *testing.T) {
	commit := func(c *cutStart) string {
		tip := c.git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit-tree", "-p", c.request.BaseCommit, "-m", "work", c.request.BaseCommit+"^{tree}")
		c.git("branch", c.request.Branch, tip)
		return tip
	}
	for _, step := range []struct {
		name  string
		leave func(c *cutStart)
		file  string
	}{
		{"branch has moved", func(c *cutStart) { commit(c) }, ""},
		{"moved branch in a worktree", func(c *cutStart) {
			commit(c)
			c.git("worktree", "add", c.target, c.request.Branch)
		}, ""},
		{"branch checked out elsewhere", func(c *cutStart) {
			c.git("worktree", "add", "-b", c.request.Branch, filepath.Join(c.t.TempDir(), "other"), c.request.BaseCommit)
		}, ""},
		{"other checkout has no folder", func(c *cutStart) {
			other := filepath.Join(c.t.TempDir(), "other")
			c.git("worktree", "add", "-b", c.request.Branch, other, c.request.BaseCommit)
			if err := os.RemoveAll(other); err != nil {
				c.t.Fatal(err)
			}
		}, ""},
		{"unknown file without .git", func(c *cutStart) {
			c.git("branch", c.request.Branch, c.request.BaseCommit)
			c.write("mine.txt", "work")
		}, "mine.txt"},
		{"unknown file in a half checkout", func(c *cutStart) { c.half(); c.write("mine.txt", "work") }, "mine.txt"},
		{"changed file in a complete worktree", func(c *cutStart) {
			c.git("worktree", "add", "-b", c.request.Branch, c.target, c.request.BaseCommit)
			c.write("a.txt", "work")
		}, "a.txt"},
	} {
		t.Run(step.name, func(t *testing.T) {
			c := newCutStart(t)
			step.leave(c)
			tip := c.git("rev-parse", "refs/heads/"+c.request.Branch)
			before := c.git("worktree", "list", "--porcelain")
			for name, call := range map[string]func(context.Context, model.WorktreeRequest) (model.Worktree, error){"Prepare": c.manager.Prepare, "Resume": c.manager.Resume} {
				if tree, err := call(t.Context(), c.request); err == nil {
					t.Fatalf("%s took it over: %#v", name, tree)
				} else if name == "Prepare" && !errors.Is(err, model.ErrConflict) {
					t.Fatalf("%s error = %v", name, err)
				}
			}
			if now := c.git("rev-parse", "refs/heads/"+c.request.Branch); now != tip {
				t.Fatalf("the branch moved from %s to %s", tip, now)
			}
			if after := c.git("worktree", "list", "--porcelain"); after != before {
				t.Fatalf("the worktrees changed:\n%s\n%s", before, after)
			}
			if step.file != "" {
				if body, err := os.ReadFile(filepath.Join(c.target, step.file)); err != nil || string(body) != "work" {
					t.Fatalf("%s = %q, %v", step.file, body, err)
				}
			}
		})
	}
}

// A folder that lost its .git after it was given to a worker is not a cut
// start: it stays where it is.
func TestBrokenWorkerFolderIsNotSetAside(t *testing.T) {
	c := newCutStart(t)
	if _, err := c.manager.Prepare(t.Context(), c.request); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(c.target, ".git")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.manager.Prepare(t.Context(), c.request); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.target, "a.txt")); err != nil {
		t.Fatal(err)
	}
}

// A Stop at any moment of the creation leaves nothing that needs repair: once
// Git has begun it finishes, and before that nothing exists.
func TestStopDoesNotCutTheCreation(t *testing.T) {
	c := newCutStart(t)
	for i := range 3000 {
		if err := os.WriteFile(filepath.Join(c.repo, "sub", "f"+strings.Repeat("x", i%7)+time.Duration(i).String()), []byte("content\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c.git("add", "sub")
	c.git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "many files")
	c.request.BaseCommit = c.git("rev-parse", "HEAD")
	ref := filepath.Join(c.repo, ".git", "refs", "heads", filepath.FromSlash(c.request.Branch))

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(ref); err == nil {
				stop() // the branch is there, the files are not
				return
			}
			time.Sleep(200 * time.Microsecond)
		}
	}()
	if _, err := c.manager.Prepare(ctx, c.request); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped Prepare error = %v", err)
	}
	if recorded, err := hostgit.RepositoryRecorded(c.repo, c.target); err != nil || !recorded {
		t.Fatalf("the creation was cut off: recorded=%v, %v", recorded, err)
	}
	c.ready(c.manager.Prepare(t.Context(), c.request))
	if aside, _ := filepath.Glob(c.target + asideMark + "*"); len(aside) != 0 {
		t.Fatalf("a half checkout was left: %v", aside)
	}
}

// Continue can ask for the worktree while the stopped start still makes it.
func TestPrepareWaitsForACreationInProgress(t *testing.T) {
	c := newCutStart(t)
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = New(c.repo, filepath.Dir(c.target)).Prepare(t.Context(), c.request)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	c.ready(c.manager.Prepare(t.Context(), c.request))
}

// A leftover branch without commits of its own does not block the task when
// the base has moved on since.
func TestLeftoverBranchFollowsANewerBase(t *testing.T) {
	c := newCutStart(t)
	c.git("branch", c.request.Branch, c.request.BaseCommit)
	c.git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "newer base")
	c.request.BaseCommit = c.git("rev-parse", "HEAD")
	c.ready(c.manager.Prepare(t.Context(), c.request))
}

// A partial folder that no worker ever had does not keep an interrupted
// attempt from being retired. Work in it does.
func TestRetireInterruptedSetsPartialFolderAside(t *testing.T) {
	for _, own := range []bool{false, true} {
		c := newCutStart(t)
		c.git("branch", c.request.Branch, c.request.BaseCommit)
		c.write("sub/b.txt", "")
		if own {
			c.write("mine.txt", "work")
		}
		_, err := c.manager.RetireInterrupted(t.Context(), c.request, true)
		aside, _ := filepath.Glob(c.target + asideMark + "*")
		if own {
			if !errors.Is(err, model.ErrConflict) || len(aside) != 0 {
				t.Fatalf("a folder with work: error = %v, set aside = %v", err, aside)
			}
			continue
		}
		if err != nil || len(aside) != 1 {
			t.Fatalf("a partial folder: error = %v, set aside = %v", err, aside)
		}
		if left := c.git("branch", "--list", c.request.Branch); left != "" {
			t.Fatalf("the unused branch is still there: %q", left)
		}
	}
}

// Tasks that start together add their worktrees at the same time, and Git cannot
// list the worktrees while one registration is half written.
func TestPrepareWaitsForAnotherRegistration(t *testing.T) {
	c := newCutStart(t)
	other := filepath.Join(c.repo, ".git", "worktrees", "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(other, name), []byte(text), 0o644); err != nil {
			t.Error(err)
		}
	}
	write("gitdir", filepath.Join(filepath.Dir(c.target), "other", ".git")+"\n")
	write("HEAD", c.request.BaseCommit+"\n")
	write("locked", "initializing\n")
	write("commondir", "")
	written := make(chan struct{})
	time.AfterFunc(50*time.Millisecond, func() { defer close(written); write("commondir", "../..\n") })
	state, err := c.manager.Prepare(t.Context(), c.request)
	<-written
	if err != nil || state.Path != c.target || state.Branch != c.request.Branch || state.HEAD != c.request.BaseCommit {
		t.Fatalf("worktree = %#v, %v", state, err)
	}
}
