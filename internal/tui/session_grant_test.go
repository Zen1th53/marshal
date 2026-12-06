package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

func grantAsk(tool string, input map[string]any) chattransport.PermissionAsk {
	raw, _ := json.Marshal(input)
	return chattransport.PermissionAsk{ID: "a", Provider: "claude", ToolName: tool, Input: raw, Summary: chattransport.Summarize(raw, 160)}
}

func grantBash(command string) chattransport.PermissionAsk {
	return grantAsk("Bash", map[string]any{"command": command})
}

// covered reports whether a grant made from first decides later.
func grantCovers(root string, first, later chattransport.PermissionAsk) bool {
	a, b := sessionGrantFor(first, root), sessionGrantFor(later, root)
	return a.once == "" && b.once == "" && a.key == b.key
}

// One A on a file tool covers files in the project, not the owner's home,
// MARSHAL's state, agent settings or hook folders; one A on a fetch covers
// that host only.
func TestSessionGrantForAFileToolStaysInTheProject(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	// A link in the project that leads out of it.
	if err := os.Symlink(home, filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}
	write := func(path string) chattransport.PermissionAsk {
		return grantAsk("Write", map[string]any{"file_path": path, "content": "x"})
	}
	first := write(filepath.Join(root, "README.md"))
	if s := sessionGrantFor(first, root); s.once != "" {
		t.Fatalf("a write in the project makes no grant: %q", s.once)
	}
	for _, path := range []string{filepath.Join(root, "docs", "guide.md"), "src/main.go"} {
		if !grantCovers(root, first, write(path)) {
			t.Errorf("a grant for a project file does not cover %s", path)
		}
	}
	for _, path := range []string{
		filepath.Join(home, ".ssh", "authorized_keys"), filepath.Join(home, ".zshrc"), filepath.Join(home, ".claude", "settings.json"),
		"~/.zshrc", "../outside.txt", filepath.Join(root, "..", "x"), filepath.Join(root, "out", "x.txt"),
		filepath.Join(root, ".marshal", "marshal", "plan.json"), filepath.Join(root, ".githooks", "pre-commit"),
		filepath.Join(root, ".git", "hooks", "pre-commit"), filepath.Join(root, ".claude", "settings.json"),
		filepath.Join(root, "CLAUDE.md"), filepath.Join(root, "sub", ".mcp.json"), filepath.Join(root, ".envrc"),
	} {
		if grantCovers(root, first, write(path)) {
			t.Errorf("a grant for README.md decided a write to %s", path)
		}
		if s := sessionGrantFor(write(path), root); s.once == "" {
			t.Errorf("an A on a write to %s would make a grant (%q)", path, s.key)
		}
	}
	if grantCovers(root, first, grantAsk("Edit", map[string]any{"file_path": filepath.Join(root, "README.md")})) {
		t.Error("a grant for Write decided an Edit")
	}
	fetch := func(u string) chattransport.PermissionAsk { return grantAsk("WebFetch", map[string]any{"url": u}) }
	if !grantCovers(root, fetch("https://example.com/a"), fetch("https://EXAMPLE.com/b?c=1")) {
		t.Error("a grant for a host does not cover another page of it")
	}
	if grantCovers(root, fetch("https://example.com/a"), fetch("https://other.example/a")) {
		t.Error("a grant for one host decided a fetch from another")
	}
	// An MCP tool is granted by its name; an unknown tool only for the
	// same input.
	if !grantCovers(root, grantAsk("mcp__marshal__marshal_status", map[string]any{"a": 1}), grantAsk("mcp__marshal__marshal_status", map[string]any{"a": 2})) {
		t.Error("an MCP tool is asked again for each input")
	}
	if grantCovers(root, grantAsk("Mystery", map[string]any{"a": 1}), grantAsk("Mystery", map[string]any{"a": 2})) {
		t.Error("an unknown tool was granted for any input")
	}
}

// A grant is never made from, or decided for, a command whose first words
// do not say what runs, however the wrapper is spelled.
func TestSessionGrantNeverCoversAWrappedCommand(t *testing.T) {
	for _, pair := range [][2]string{
		{"/bin/sh -c 'echo hi'", "/bin/sh -c 'rm -rf ~/x'"},
		{"/usr/bin/env FOO=1 ls", "/usr/bin/env FOO=1 rm -rf x"},
		{"FOO=1 sh -c 'echo hi'", "FOO=1 sh -c 'rm -rf x'"},
		{`\sh -c 'echo hi'`, `\sh -c 'rm -rf x'`},
		{`"sh" -c 'echo hi'`, `"sh" -c 'rm -rf x'`},
		{"busybox sh -c 'echo hi'", "busybox sh -c 'rm -rf x'"},
		{"find . -name x", "find . -delete"},
		{"go run ./a", "go run ./evil"},
		{"ssh host ls", "ssh host rm -rf /"},
		{"docker run alpine ls", "docker run -v /:/h alpine rm -rf /h"},
		{"python3.12 -c 'print(1)'", "python3.12 -c 'import os'"},
		{"go test ./a", "go test -exec /tmp/prog ./a"},
		{"psql -c 'select 1'", "psql -c 'drop table t'"},
		{"npx eslint .", "npx evil-package"},
		{"$SHELL -c ls", "$SHELL -c 'rm -rf x'"},
		{"ls -la", "ls -la; rm -rf x"},
	} {
		if grantCovers("/proj", grantBash(pair[0]), grantBash(pair[1])) {
			t.Errorf("a grant for %q decided %q", pair[0], pair[1])
		}
	}
	// Plain commands keep their prefix grant, and an exact repeat of a
	// command with an option is covered.
	for _, pair := range [][2]string{
		{"go test ./a", "go test ./b"},
		{"npm test", "npm test"},
		{"ls -la", "ls -la"},
		{"git -C /repo status", "git status --short"},
		{"git log --oneline", "git -C /repo log -3"},
	} {
		if !grantCovers("/proj", grantBash(pair[0]), grantBash(pair[1])) {
			t.Errorf("a grant for %q does not cover %q", pair[0], pair[1])
		}
	}
}

// A Git write asks each time, whatever global option comes before the
// subcommand, and so does every subcommand that is not a plain read.
func TestSessionGrantSeesEveryGitWrite(t *testing.T) {
	status := grantBash("git -C /repo status")
	for _, command := range []string{
		"git -C /repo clean -fdx", "git -C /repo restore --source=HEAD~9 .", "git -C /repo stash drop", "git -C /repo branch -D main",
		"git -C /repo tag -d v1", "git -C /repo rm -r --cached .", "git -C /repo revert HEAD", "git -C /repo switch -C x",
		"git -C /repo cherry-pick abc", "git -C /repo pull --rebase", "git -C /repo worktree remove --force x",
		"git -C /repo config core.hooksPath /tmp/h", "git -C /repo remote set-url origin x", "git -C /repo filter-branch --force",
		"git -C /repo gc --prune=now", "git -C /repo commit -m x", "git -C /repo push --force",
		"git clean -fdx", "git restore .", "git pull", "git -c core.pager=/tmp/x log", "git --git-dir=/x/.git reset --hard",
		"git branch newname", "git tag v2", "git stash", "git diff --output=/etc/x", "git grep -O/tmp/x foo", "/usr/bin/git clean -fdx",
	} {
		ask := grantBash(command)
		if !askIsGitWrite(ask) {
			t.Errorf("%q is not seen as a Git write", command)
		}
		if grantCovers("/proj", status, ask) {
			t.Errorf("a grant for git status decided %q", command)
		}
		if d := evaluateMarshalConfinement(marshalConfinementRequest{Surface: surfacePermissionAdapter, Edition: "default", ManualFree: true, StandingGrant: true, ToolName: "Bash", Command: command}); d.Mechanism == confinementManualOwn {
			t.Errorf("a standing grant decided %q at the permission boundary", command)
		}
	}
	for _, command := range []string{
		"git status", "git -C /repo status --short", "git diff HEAD~1", "git log --oneline -5", "git show HEAD", "git rev-parse HEAD",
		"git ls-files", "git blame a.go", "git grep foo", "git branch", "git branch -a", "git branch --list 'x*'", "git tag", "git tag -l",
		"git remote -v", "git stash list", "git worktree list", "git config --get user.name", "git config --list", "git --version",
	} {
		if askIsGitWrite(grantBash(command)) {
			t.Errorf("%q is taken for a Git write", command)
		}
	}
}
