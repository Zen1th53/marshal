//go:build linux || darwin

package processgroup

import (
	"os"
	"testing"
	"time"
)

func TestStartedAfter(t *testing.T) {
	if !StartedAfter(os.Getpid(), time.Now().Add(-24*time.Hour)) {
		t.Error("this process began after yesterday's record")
	}
	if StartedAfter(os.Getpid(), time.Now()) {
		t.Error("this process began before a record written now")
	}
}
