//go:build external && !windows

package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryPrograms(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	for _, tc := range []struct {
		name, key, args string
	}{
		{"monitor", "core.fsmonitor", "status --porcelain"},
		{"clean", "filter.Mixed.case.clean", "diff --numstat --no-ext-diff --no-textconv HEAD --"},
		{"process", "filter.Mixed.case.process", "diff --numstat HEAD --"},
		{"smudge", "filter.Mixed.case.smudge", "restore --worktree -- file"},
		{"external", "diff.external", "diff HEAD --"},
		{"driver", "diff.Mixed.case.command", "diff HEAD --"},
		{"textconv", "diff.Mixed.case.textconv", "diff HEAD --"},
		{"worktree", "filter.Mixed.case.smudge", "worktree add -b worker"},
		{"hook", "hook.mark.command", "add file"},
		{"merge", "merge.Mixed.case.driver", "merge-tree --write-tree other HEAD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, s string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0700); err != nil {
					t.Fatal(err)
				}
			}
			setup := func(args ...string) {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), "git", args...)
				cmd.Dir = dir
				cmd.Env = surroundings()
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatal(err, string(out))
				}
			}
			setup("init", "-q", "-b", "main")
			write("file", "old\n")
			write(".gitattributes", "file filter=Mixed.case diff=Mixed.case merge=Mixed.case\n")
			setup("add", "file", ".gitattributes")
			setup("-c", "user.name=Tester", "-c", "user.email=test@example.org", "commit", "-qm", "first")
			if tc.name == "merge" {
				setup("checkout", "-qb", "other")
				write("file", "other branch\n")
				setup("-c", "user.name=Tester", "-c", "user.email=test@example.org", "commit", "-qam", "other")
				setup("checkout", "-q", "main")
				write("file", "main branch\n")
				setup("-c", "user.name=Tester", "-c", "user.email=test@example.org", "commit", "-qam", "main")
			}
			write("file", "changed and longer\n")
			t.Setenv("MARK_DIR", dir)
			write("mark", "#!/bin/sh\necho ran >> \"$MARK_DIR/ran\"\ncat\n")
			setup("config", "include.path", "extra")
			branch := "main"
			if tc.name == "worktree" {
				branch = "worker"
			}
			setup("config", "--file", ".git/extra", "includeIf.onbranch:"+branch+".path", "drivers")
			setup("config", "--file", ".git/drivers", tc.key, filepath.Join(dir, "mark"))
			if tc.name == "hook" {
				setup("config", "hook.mark.event", "post-index-change")
			}
			if strings.HasPrefix(tc.key, "filter.") && tc.name != "worktree" {
				setup("config", "filter.Mixed.case.required", "true")
			}
			args := strings.Fields(tc.args)
			if tc.name == "worktree" {
				args = append(args, filepath.Join(t.TempDir(), "worker"), "HEAD")
			}
			out, says, code := Run(t.Context(), dir, args...)
			if _, err := os.Stat(filepath.Join(dir, "ran")); !os.IsNotExist(err) {
				t.Errorf("%s ran %s", tc.args, tc.key)
			}
			if tc.name == "worktree" {
				data, err := os.ReadFile(filepath.Join(args[len(args)-2], "file"))
				if err != nil || string(data) != "old\n" {
					t.Fatalf("checkout: %q %v %s", data, err, says)
				}
			}
			if tc.name == "merge" {
				if code != 1 || !strings.Contains(out, "CONFLICT") {
					t.Fatalf("expected conflict: %d %s %s", code, out, says)
				}
				return
			}
			if code != 0 || (args[0] == "diff" || args[0] == "status") && !strings.Contains(out, "file") {
				t.Fatalf("%s returned %d: %s %s", tc.args, code, out, says)
			}
		})
	}
}
