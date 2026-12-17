//go:build linux

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHugeNonGitFolderOpensTheBoard(t *testing.T) {
	root := t.TempDir()
	f, err := os.Create(filepath.Join(root, "archive.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(2 << 30); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	board := startPTYTUIUntil(t, 24, 160, buildMarshalBinary(t), root, nil, "Marshal Board", "tui")
	board.mustSee("[q] Quit")
	_, rendered, _ := strings.Cut(board.output(), "Marshal Board")
	for _, want := range []string{"This folder is not a Git project.", "Marshal is open"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("Board lacks %q: %s", want, rendered)
		}
	}
	if strings.Contains(rendered, "too large to scan") {
		t.Fatalf("the Board still refuses: %s", rendered)
	}
	// The folder Board has no quit question: q on an empty chat leaves at
	// once (folder_board.go), and /quit there is a command that needs Git.
	board.send("q")
	if err := board.waitForExit(t); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
		t.Fatalf("unsafe folder was initialized: %v", err)
	}
}
