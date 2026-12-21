package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryHasNoNewTmuxUse(t *testing.T) {
	var out bytes.Buffer
	if err := run(filepath.Join("..", ".."), false, &out); err != nil {
		t.Fatal(err)
	}
}

func TestUses(t *testing.T) {
	const imports = "package p\nimport \"github.com/Zen1th53/marshal/internal/tmux\"\nvar _ = tmux.SessionName\n"
	for _, tc := range []struct{ name, src, want string }{
		{"package", imports, "imports internal/tmux"},
		{"package under another name", strings.Replace(imports, "import ", "import mux ", 1), "imports internal/tmux"},
		{"package below it", "package p\nimport _ \"github.com/Zen1th53/marshal/internal/tmux/tmuxtest\"\n", "imports internal/tmux/tmuxtest"},
		{"other edition", "//go:build governed && linux\n\n" + imports, "imports internal/tmux"},
		{"command word", "package p\nfunc f(run func(...string)) { run(\"paste-buffer\", \"-t\", \"%1\") }\n", "names the tmux command paste-buffer"},
		{"command in a script", "package p\nconst s = `#!/bin/sh\n  tmux send-keys -t %1 Enter`\n", "names the tmux command send-keys"},
		{"runner", "package p\nfunc f(run chatRunner) {}\n", "uses chatRunner"},
		{"live panes", "package p\nfunc f(w *Workspace) int { return len(w.tmuxActiveWins) }\n", "uses tmuxActiveWins"},
		{"program", "package p\nimport \"os/exec\"\nvar c = exec.Command(\"tmux\", \"-V\")\n", "runs tmux"},

		{"comment", "package p\n// f replaces tmux paste-buffer and chatRunner.\nfunc f() {}\n", ""},
		{"prose", "package p\nconst s = \"never use tmux send-keys here\"\n", ""},
		{"setting value", "package p\nconst view = \"tmux\"\n", ""},
		{"install hint", "package p\nimport \"github.com/Zen1th53/marshal/internal/setuphint\"\nvar s = setuphint.InstallCommandFor(\"tmux\")\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := uses("internal/p/p.go", []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(got, "; ") != tc.want {
				t.Fatalf("uses = %q, want %q", got, tc.want)
			}
		})
	}
}

// plant writes a small repository with one listed file that uses tmux.
func plant(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	all := map[string]string{
		listFile:                 "# comment\n\ninternal/tui/listed.go\n",
		"cmd/marshal/main.go":    "package main\n",
		"internal/tui/listed.go": "package tui\nconst c = \"paste-buffer\"\n",
	}
	for name, content := range files {
		all[name] = content
	}
	for name, content := range all {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestRunOnPlantedFiles(t *testing.T) {
	const use = "package p\nconst c = \"paste-buffer\"\n"
	for _, tc := range []struct {
		name, file, content string
		want                string // empty: the check passes
	}{
		{"only the listed file", "internal/tui/other.go", "package tui\n", ""},
		{"new file", "internal/tui/new.go", use, "internal/tui/new.go is a new use of tmux"},
		{"new file in a command", "cmd/marshal/new.go", use, "cmd/marshal/new.go is a new use of tmux"},
		{"new file for another system", "internal/tui/new_windows.go", use, "internal/tui/new_windows.go is a new use of tmux"},
		{"listed file is clean now", "internal/tui/listed.go", "package tui\n", "internal/tui/listed.go no longer uses tmux"},
		{"listed file is gone", listFile, "internal/tui/gone.go\ninternal/tui/listed.go\n", "internal/tui/gone.go no longer uses tmux"},
		{"repeated line", listFile, "internal/tui/listed.go\ninternal/tui/listed.go\n", "repeated or out of order"},
		{"unreadable source", "internal/tui/broken.go", "package", "broken.go"},
		{"test file", "internal/tui/new_test.go", use, ""},
		{"test data", "internal/tui/testdata/new.go", use, ""},
		{"tmux package", "internal/tmux/new.go", use, ""},
		{"stand-in tmux", "internal/testutil/tmuxshim/shim.go", use, ""},
		{"child in its own session", "internal/testutil/processcheck/process.go", "package p\nconst c = \"new-session\"\n", ""},
		{"exempt file with another command", "internal/testutil/processcheck/process.go", use, "process.go is a new use of tmux"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := run(plant(t, map[string]string{tc.file: tc.content}), false, &out)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}
