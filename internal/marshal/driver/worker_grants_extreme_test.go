//go:build !governed

package driver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func grantRules(t *testing.T, args []string) permissionRules {
	t.Helper()
	var s sessionSettings
	if len(args) != 2 || args[0] != "--settings" || json.Unmarshal([]byte(args[1]), &s) != nil {
		t.Fatal("expected session permissions")
	}
	return s.Permissions
}

func TestWorkerGrantRules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path, err := marshal.AgySettingsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const owner = `{"permissions":{"allow":["command(go test)","command(custom)"],"deny":["command(php -v)"]}}`
	if err = os.WriteFile(path, []byte(owner), 0600); err != nil {
		t.Fatal(err)
	}
	d := filepath.Join(home, "shared specs")
	if err = os.Mkdir(d, 0700); err != nil {
		t.Fatal(err)
	}
	for _, manual := range []bool{true, false} {
		r := Request{Manual: manual, WorkerReadDirs: []string{d}, WorkerAllowCommands: []string{"php"}}
		a := grantRules(t, agyWorkerArgs(r))
		for _, rule := range []string{"read_file(" + d + "/)", "command(php)", "command(php *)", "command(custom)", "command(go test)"} {
			if !slices.Contains(a.Allow, rule) || strings.Count(strings.Join(a.Allow, "\n"), rule) != 1 {
				t.Errorf("expected one %s", rule)
			}
		}
		if slices.Contains(a.Allow, "list_dir("+d+"/)") || slices.Contains(a.Allow, "write_file("+d+"/)") || !slices.Equal(a.Deny, append(marshal.AgyRootDenyRules(), "command(php -v)")) {
			t.Fatal("unexpected agy write or deny rules")
		}
		c := grantRules(t, claudeWorkerArgs(r))
		if !slices.Contains(c.Allow, "Read(/"+d+"/**)") || !slices.Contains(c.Allow, "Bash(php:*)") || !slices.Equal(c.Deny, append(append(marshal.ClaudeRootDenyRules(), marshal.ClaudeOperatorDenyRules()...), "Edit(/"+d+"/**)", "Write(/"+d+"/**)")) {
			t.Fatal("unexpected Claude permissions")
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != owner {
		t.Fatal("owner settings changed")
	}
}

func TestCompoundWorkerCheck(t *testing.T) {
	tree, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", tree)
	// Minimal repository metadata for read-only git rev-parse.
	for _, dir := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(tree, ".git", dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tree, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const check = "cd tools && echo 'a b' && node --version"
	task := marshal.Task{Checks: []marshal.Check{{Command: check}}}
	scripts, note := WorkerChecks(t.Context(), tree, task.Checks)
	path := filepath.Join(tree, ".git", "marshal-check-1.sh")
	cmd := "sh " + path
	if !slices.Equal(scripts, []string{cmd}) || note != "Run the task's check with: "+cmd+" (it runs: "+check+").\n" {
		t.Fatal(note)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "#!/bin/sh\ncd -- '"+tree+"' || exit 1\n"+check+"\n" {
		t.Fatalf("script %q: %v", data, err)
	}
	r := Request{Task: task, CheckScripts: scripts, Manual: true}
	for rule, args := range map[string][]string{"Bash(" + cmd + ")": claudeWorkerArgs(r), "command(" + cmd + ")": agyWorkerArgs(r)} {
		rules := grantRules(t, args)
		if !slices.Contains(rules.Allow, rule) || strings.Count(strings.Join(rules.Allow, "\n"), "sh "+path) != 1 {
			t.Fatal(rule)
		}
	}
	for _, reported := range []string{cmd, `Bash {"command":"` + cmd + `"}`, "/bin/zsh -lc '" + cmd + "'"} {
		h := marshal.HandIn{FilesTouched: []string{"result"}, WorkerReported: []marshal.CommandRecord{{Command: reported}}}
		bindWorkerChecks(r, h.WorkerReported)
		maskManualHandIn(r, &h)
		if got := marshal.HandInNote(task, h); got != "" {
			t.Fatal(got)
		}
	}
	spaced := tree + " with spaces"
	if err := os.Rename(tree, spaced); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Rename(spaced, tree); err != nil {
			t.Error(err)
		}
	})
	if scripts, note := WorkerChecks(t.Context(), spaced, task.Checks); len(scripts) != 0 || note != "Marshal runs this check itself when you hand in; you need not run it: "+check+".\n" {
		t.Fatal(note)
	}
}

func TestClaudeSettingsWarnOncePerFile(t *testing.T) {
	t.Cleanup(func() {
		for i := range claudeSettingsFiles {
			claudeSettingsFiles[i].warning = sync.Once{}
		}
	})
	repo := t.TempDir()
	// A regular file in place of the parent makes both lookups fail.
	if err := os.WriteFile(filepath.Join(repo, ".claude"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var activity []string
	r := Request{Repository: repo, RecordActivity: func(line string) { activity = append(activity, line) }}
	claudeWorkerArgs(r)
	claudeWorkerArgs(r)
	if len(activity) != 2 || !strings.Contains(activity[0], ".claude/settings.json") || !strings.Contains(activity[1], ".claude/settings.local.json") {
		t.Fatalf("unexpected warnings: %v", activity)
	}
}
