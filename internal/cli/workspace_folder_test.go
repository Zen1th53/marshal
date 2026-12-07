package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestControlCenterWarnsBeforeSettingUpHugeNonGitFolder(t *testing.T) {
	root := t.TempDir()
	file, err := os.Create(filepath.Join(root, "archive.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(2 << 30); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	_, stderr, _ := runCLI(t, root, "tui")
	for _, want := range []string{"This folder is too large to scan", "This folder is not a Git project", "Open Marshal in your project folder"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("CLI warning lacks %q: %s", want, stderr)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
		t.Fatalf("the CLI started Git setup: %v", err)
	}
}

func TestControlCenterPersonalFolderRequiresConfirmation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "Downloads")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	_, stderr, _ := runCLI(t, root, "tui")
	if !strings.Contains(stderr, "This is your Downloads folder") {
		t.Fatalf("CLI warning: %s", stderr)
	}
	if _, err := os.Lstat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
		t.Fatalf("the CLI started Git setup without consent: %v", err)
	}
}
