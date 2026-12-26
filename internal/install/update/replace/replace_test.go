package replace

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReplacementDuringDownload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marshal")
	if err := os.WriteFile(path, []byte("first"), 0755); err != nil {
		t.Fatal(err)
	}
	a, b := Capture(path, nil), Capture(path, nil)
	p, err := a.Prepare()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Discard()
	if other, err := b.Prepare(); err == nil {
		other.Discard()
		t.Fatal("two updates hold the same program")
	}
	if err := os.WriteFile(path, []byte("changed"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Put([]byte("stale"), time.Now()); err == nil {
		t.Fatal("changed program replaced")
	}
}
