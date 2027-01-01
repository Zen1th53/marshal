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
	if err := os.WriteFile(filepath.Join(dir, "git.cmd"), []byte("@echo %~6\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out, says, code := Run(t.Context(), dir, "show", "two words")
	if code != 0 || strings.TrimSpace(out) != "two words" {
		t.Fatal(out, says, code)
	}
}
