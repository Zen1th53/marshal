package update

import (
	"os"
	"strings"
	"testing"
)

func TestWindowsManual(t *testing.T) {
	u, path := release(t, "")
	for _, f := range []Found{u.Look(t.Context()), u.Quiet(t.Context())} {
		if !f.Newer || f.Version != "v2.0.0" || !strings.Contains(f.Sentence, "manually") {
			t.Error(f)
		}
	}
	if e := last(t, u.Install(t.Context(), "v2.0.0")); !e.Failed || !strings.Contains(e.Line, "manually") {
		t.Error(e)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != oldProgram {
		t.Error("changed program", err)
	}
}
