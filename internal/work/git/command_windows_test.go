//go:build external

package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsGit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	// Skip the options Marshal adds and echo the last argument.
	script := "@echo off\r\n:next\r\nif not [%2]==[] (shift & goto next)\r\necho %~1\r\n"
	if err := os.WriteFile(filepath.Join(dir, "git.cmd"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	out, says, code := Run(t.Context(), dir, "show", "two words")
	if code != 0 || strings.TrimSpace(out) != "two words" {
		t.Fatal(out, says, code)
	}
}
