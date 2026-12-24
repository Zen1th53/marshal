//go:build linux || darwin

package process

import (
	"os"
	"testing"

	"github.com/Zen1th53/marshal/internal/engines/process/left"
)

// A number that belongs to another program now is not what was written down.
func TestEndLeftSparesOthers(t *testing.T) {
	folder := t.TempDir()
	book := bookIn(folder)
	if alive, err := runs(book.Owner); err != nil || !alive {
		t.Fatalf("this process does not know itself: %v, %v", alive, err)
	}
	book.Owner.Start = "another time"
	book.Open(left.Mark{PID: os.Getppid(), Start: "another time"})
	if ended := EndLeft(folder); ended != 0 {
		t.Fatalf("%d were ended", ended)
	}
	if files, _ := os.ReadDir(folder); len(files) != 0 {
		t.Error("the page is still there")
	}
}
