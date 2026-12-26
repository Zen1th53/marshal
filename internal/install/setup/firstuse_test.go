package setup

import (
	"os"
	"testing"
)

func TestFolderTrialIsInvisibleToGit(t *testing.T) {
	folder := t.TempDir()
	dir, err := trialFolder(folder)
	if err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("the trial must be an empty directory")
	}
}
