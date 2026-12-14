package store

import (
	"path/filepath"
	"testing"
)

func TestChangeStampLocalAndExternal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	a, b := openStoreFile(t, path), openStoreFile(t, path)
	if _, err := a.db.Exec("CREATE TABLE sample (n INTEGER)"); err != nil {
		t.Fatal(err)
	}
	stamp := func() [2]int64 {
		v, err := a.ChangeStamp(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	last := stamp()
	for _, writer := range []*Store{a, b} {
		if stamp() != last {
			t.Fatal("read invalidated the display")
		}
		if _, err := writer.db.Exec("INSERT INTO sample VALUES(42)"); err != nil {
			t.Fatal(err)
		}
		next := stamp()
		if last == next {
			t.Fatal("commit missed")
		}
		last = next
	}
}
