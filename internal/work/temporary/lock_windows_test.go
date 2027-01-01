package temporary

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsTemporary(t *testing.T) {
	dir, release, err := Make()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "alive")); err != nil {
		t.Error(err)
	}
	release()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("folder remains")
	}
}
