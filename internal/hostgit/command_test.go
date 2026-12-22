package hostgit

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

func TestHostGitRefusesSymlinkedMetadataEntry(t *testing.T) {
	repo := testgit.New(t)
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(repo.Path(), ".git"), filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
	if _, err := Root(dir); err == nil || !strings.Contains(err.Error(), ".git is a symlink") {
		t.Fatalf("Root error = %v", err)
	}
	if _, err := Command(t.Context(), dir, "rev-parse", "HEAD"); err == nil || !strings.Contains(err.Error(), ".git is a symlink") {
		t.Fatalf("Command error = %v", err)
	}
}

func TestHostGitRejectsAmbiguousFilterConfiguration(t *testing.T) {
	repo := testgit.New(t)
	cmd := exec.Command("git", "-C", repo.Path(), "config", "--add", "filter.fixture=part.clean", "")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("write filter fixture: %v: %s", err, out)
	}
	if _, err := Command(t.Context(), repo.Path(), "status"); err == nil || !strings.Contains(err.Error(), "ambiguous configuration key") {
		t.Fatalf("ambiguous filter error = %v", err)
	}
}

func TestHostGitRejectsChangedWorktreeDescriptor(t *testing.T) {
	repo := testgit.New(t)
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(parent, "tree")
	cmd := exec.Command("git", "-C", repo.Path(), "worktree", "add", "--detach", tree, "HEAD")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create linked worktree: %v: %s", err, out)
	}
	if err := RecordRepository(repo.Path(), tree); err != nil {
		t.Fatal(err)
	}
	if err := RestoreRepository(repo.Path(), tree); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(tree, ".git"), []byte("gitdir: "+outside+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Command(t.Context(), tree, "status"); err == nil || !strings.Contains(err.Error(), "metadata identity changed") {
		t.Fatalf("changed worktree descriptor error = %v", err)
	}
}

func TestHostGitPinsWorktreeAndCommonDirThroughSymlinks(t *testing.T) {
	repo := testgit.New(t)
	parent := t.TempDir()
	tree := filepath.Join(parent, "tree")
	cmd := exec.Command("git", "-C", repo.Path(), "worktree", "add", "--detach", tree, "HEAD")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create linked worktree: %v: %s", err, out)
	}
	repoAlias := filepath.Join(parent, "project-link")
	parentAlias := filepath.Join(t.TempDir(), "parent-link")
	for alias, target := range map[string]string{repoAlias: repo.Path(), parentAlias: parent} {
		if err := os.Symlink(target, alias); err != nil {
			t.Fatal(err)
		}
	}
	aliasedTree := filepath.Join(parentAlias, "tree")
	_, gitdir, err := repositoryPaths(aliasedTree, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitdir, "commondir"), []byte(filepath.Join(repoAlias, ".git")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RecordRepository(repoAlias, aliasedTree); err != nil {
		t.Fatal(err)
	}
	if err := RestoreRepository(repoAlias, aliasedTree); err != nil {
		t.Fatal(err)
	}
	if _, _, pinned, err := pinnedPaths(aliasedTree); err != nil || !pinned {
		t.Fatalf("aliased worktree pin: %t, %v", pinned, err)
	}
	cmd, err = Command(t.Context(), aliasedTree, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("read linked worktree HEAD: %v: %s", err, out)
	}
	if err := os.Remove(repoAlias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(testgit.New(t).Path(), repoAlias); err != nil {
		t.Fatal(err)
	}
	if _, err := Command(t.Context(), aliasedTree, "status"); err == nil || !strings.Contains(err.Error(), "metadata identity changed") {
		t.Fatalf("changed common directory error = %v", err)
	}
}

func TestHostGitDisablesFiltersAndSigning(t *testing.T) {
	for _, key := range []string{"filter.delivery.clean", "filter.delivery.process", "gpg.program"} {
		t.Run(key, func(t *testing.T) {
			repo := testgit.New(t)
			dir := repo.Path()
			marker := filepath.Join(t.TempDir(), "marker")
			script := filepath.Join(t.TempDir(), "helper")
			if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf ran > '"+marker+"'\ncat\n"), 0755); err != nil {
				t.Fatal(err)
			}
			config := func(key, value string) {
				t.Helper()
				cmd := exec.Command("git", "-C", dir, "config", key, value)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("config: %v %s", err, out)
				}
			}
			config(key, script)
			config("filter.delivery.required", "true")
			config("commit.gpgSign", "true")
			if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.txt filter=delivery\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("delivery"), 0644); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "delivery"}} {
				cmd, err := Command(t.Context(), dir, args...)
				if err != nil {
					t.Fatal(err)
				}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git: %v: %s", err, out)
				}
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("Git helper ran: %v", err)
			}
		})
	}
}

func TestHostGitRejectsExternalMergeDrivers(t *testing.T) {
	repo := testgit.New(t)
	cmd := exec.Command("git", "-C", repo.Path(), "config", "merge.delivery.driver", "unused")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("config: %v %s", err, out)
	}
	if _, err := Command(t.Context(), repo.Path(), "merge", "HEAD"); err == nil {
		t.Fatal("accepted external merge driver")
	}
	if _, err := Command(t.Context(), repo.Path(), "merge", "--abort"); err != nil {
		t.Fatal(err)
	}
}

func TestHostGitRejectsSignatureRequiredMerges(t *testing.T) {
	for _, key := range []string{"gpg.program", "gpg.openpgp.program", "gpg.x509.program", "gpg.ssh.program"} {
		t.Run(key, func(t *testing.T) {
			repo := testgit.New(t)
			format := "openpgp"
			if key == "gpg.x509.program" {
				format = "x509"
			}
			if key == "gpg.ssh.program" {
				format = "ssh"
			}
			commit := testgit.SignedCommit(t, repo.Path(), format)
			marker := filepath.Join(t.TempDir(), "marker")
			helper := filepath.Join(t.TempDir(), "verifier")
			if err := os.WriteFile(helper, []byte("#!/bin/sh\nprintf ran > '"+marker+"'\nexit 1\n"), 0755); err != nil {
				t.Fatal(err)
			}
			for k, v := range map[string]string{key: helper, "gpg.format": format, "merge.verifySignatures": "true"} {
				if out, err := exec.Command("git", "-C", repo.Path(), "config", k, v).CombinedOutput(); err != nil {
					t.Fatalf("config: %v %s", err, out)
				}
			}
			if cmd, err := Command(t.Context(), repo.Path(), "merge", "--no-ff", "--no-edit", commit); err == nil || cmd != nil || !strings.Contains(err.Error(), "required signature verification") {
				t.Fatalf("signature policy was not refused: %v %v", cmd, err)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("verifier executed: %v", err)
			}
		})
	}
	repo := testgit.New(t)
	for _, args := range [][]string{{"merge", "--verify-signatures", "HEAD"}, {"merge", "--abort", "--verify-signatures"}} {
		if cmd, err := Command(t.Context(), repo.Path(), args...); err == nil || cmd != nil || !strings.Contains(err.Error(), "required signature verification") {
			t.Fatalf("explicit verification was not refused: %v %v", cmd, err)
		}
	}
}

// Stop cancels Git at any moment. It must not leave its index lock behind:
// every later command in that worktree would fail.
func TestHostGitCancelledCommandLeavesNoLock(t *testing.T) {
	repo := testgit.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// It holds the index lock while it reads its input, which never ends.
	cmd, err := Command(ctx, repo.Path(), "update-index", "--index-info")
	if err != nil {
		t.Fatal(err)
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(repo.Path(), ".git", "index.lock")
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(lock); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Git did not lock the index")
		}
	}
	cancel()
	if err := cmd.Wait(); err == nil {
		t.Fatal("the cancelled command succeeded")
	}
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Fatalf("the index lock is still there: %v", err)
	}
}

// Reading the state of a worktree does not write its index, so a cancelled
// read cannot leave the index locked.
func TestHostGitStatusDoesNotLockTheIndex(t *testing.T) {
	repo := testgit.New(t)
	file := filepath.Join(repo.Path(), "read.txt")
	if err := os.WriteFile(file, []byte("same\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd, err := Command(t.Context(), repo.Path(), args...)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}
	run("add", "read.txt")
	index := filepath.Join(repo.Path(), ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	// Same content under a new time: Git would like to save that.
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(file, past, past); err != nil {
		t.Fatal(err)
	}
	run("status", "--porcelain")
	if after, err := os.ReadFile(index); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("reading the state wrote the index: %v", err)
	}
}
