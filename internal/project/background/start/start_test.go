package start

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestEnvironment(t *testing.T) {
	got := environment([]string{"HOME=/h", "TMUX=/tmp/x,1", "CLAUDECODE=1", "PWD=/old", "TMUXES=2"}, "/work")
	if !slices.Equal(got, []string{"HOME=/h", "TMUXES=2", "PWD=/work"}) {
		t.Errorf("%q", got)
	}
}

// Only what this start printed counts, and only sentences for the user.
func TestSaid(t *testing.T) {
	log, before := filepath.Join(t.TempDir(), "log"), "marshal: of an earlier start\n"
	s := &Started{log: log, from: int64(len(before))}
	for after, want := range map[string]string{"": "", "panic: x\nexit status 2\n": "", "marshal: first\nmarshal: the port is taken\nmore\n": "the port is taken"} {
		if err := os.WriteFile(log, []byte(before+after), 0o600); err != nil {
			t.Fatal(err)
		}
		if said := s.Said(); said != want {
			t.Errorf("%q: %q", after, said)
		}
	}
}
