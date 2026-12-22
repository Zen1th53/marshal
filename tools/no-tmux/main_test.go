package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryDoesNotUseTmux(t *testing.T) {
	var out bytes.Buffer
	if err := run(filepath.Join("..", ".."), &out); err != nil {
		t.Fatal(err)
	}
}

func TestPlantedUses(t *testing.T) {
	const command = "package p\nconst c = \"paste-buffer\"\n"
	for _, tc := range []struct{ name, file, src, want string }{
		{"product code", "internal/tui/a.go", command, "names the tmux command paste-buffer"},
		{"test code", "internal/tui/a_test.go", command, "names the tmux command paste-buffer"},
		{"developer tool", "tools/x/main.go", command, "names the tmux command paste-buffer"},
		{"program", "cmd/marshal/a.go", "package p\nimport \"os/exec\"\nvar c = exec.Command(\"/usr/bin/tmux\", \"-V\")\n", "runs tmux"},
		{"script", "internal/p/a.go", "package p\nconst s = `#!/bin/sh\n  tmux send-keys -t %1 Enter`\n", "names the tmux command send-keys"},
		{"ordinary word after the program", "internal/p/a.go", "package p\nconst c = \"tmux new-session -d\"\n", "names the tmux command new-session"},
		{"import in the other edition", "internal/p/a.go", "//go:build governed && linux\n\npackage p\nimport _ \"github.com/Zen1th53/marshal/internal/tmux/tmuxtest\"\n", "imports internal/tmux/tmuxtest"},
		{"the package itself", "internal/tmux/a.go", "package tmux\n", "internal/tmux is back"},
		{"unreadable source", "internal/p/a.go", "package", "a.go"},

		{"prose", "internal/p/a.go", "package p\n// not tmux paste-buffer\nconst s = \"never use tmux send-keys here\"\n", ""},
		{"denied to workers", "internal/p/a.go", "package p\nvar deny = []string{\"Bash(tmux:*)\", \"TMUX\"}\n", ""},
		{"test data", "internal/p/testdata/a.go", command, ""},
		{"stand-in", "internal/testutil/tmuxshim/a.go", command, ""},
		{"a session of something else", "internal/p/a.go", "package p\nconst c = \"new-session\"\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for name, src := range map[string]string{"main.go": "package main\n", tc.file: tc.src} {
				path := filepath.Join(root, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			err := run(root, &out)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}
