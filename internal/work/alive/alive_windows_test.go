package alive

import (
	"path/filepath"
	"testing"
)

func TestWindowsWorker(t *testing.T) {
	name := filepath.Join(t.TempDir(), "alive")
	release, err := Hold(name)
	if err != nil {
		t.Fatal(err)
	}
	if !Held(name) {
		t.Error("worker lost")
	}
	release()
	if Held(name) {
		t.Error("worker remains")
	}
}
