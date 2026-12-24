package lookup

import (
	"context"
	"testing"
)

// A window asks while the index is being built; it must not wait for the end.
func TestReadyDoesNotWait(t *testing.T) {
	var x *Index
	inside := 0
	x = At(t.TempDir(), Needs{
		Files: func(context.Context) ([]File, error) {
			return []File{{Path: "a.go", Size: 1, Stamp: int64(inside)}}, nil
		},
		Read: func(string) ([]byte, error) { // inside a refresh, with its lock and a transaction
			inside++
			if ready := x.Ready(); ready != (inside > 1) {
				t.Errorf("ready is %v in refresh %d", ready, inside)
			}
			return []byte("package a\n"), nil
		},
	})
	defer x.Close()
	for range 2 {
		if _, err := x.Refresh(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
	}
	if inside != 2 || !x.Ready() {
		t.Error(inside, x.Ready())
	}
}
