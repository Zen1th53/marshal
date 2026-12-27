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

func TestParallelFolderTrials(t *testing.T) {
	folder := t.TempDir()
	results := make(chan Check, 32)
	for range cap(results) {
		go func() { results <- Folder(folder) }()
	}
	for range cap(results) {
		if c := <-results; !c.Ready {
			t.Fatal(c)
		}
	}
	if files, err := os.ReadDir(folder); err != nil || len(files) != 0 {
		t.Fatal("trial left files")
	}
}
