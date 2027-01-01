package uninstall

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOtherProgramNameNeedsManualRemoval(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", home)
	path := filepath.Join(home, "marshal-darwin-arm64")
	history := filepath.Join(home, "reports-sent.jsonl")
	for _, file := range []string{path, history} {
		if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	original := launched
	t.Cleanup(func() { launched = original })
	launched = capture(path, nil)

	err := Remove(home)
	if err == nil || err.Error() != "Marshal did not install this program file. Delete it by hand." {
		t.Errorf("unexpected removal advice: %v", err)
	}
	for _, file := range []string{path, history} {
		if data, err := os.ReadFile(file); err != nil || string(data) != "keep" {
			t.Errorf("changed %s", file)
		}
	}
}
