//go:build linux

package processgroup

import (
	"os"
	"path/filepath"
	"testing"
)

// Setting the clock moves the boot time in /proc/stat, not the start ticks of
// a process. The identity must be the ticks, untouched.
func TestIdentityIgnoresClockChange(t *testing.T) {
	root := filepath.Join(t.TempDir(), "synthetic_proc")
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const rest = " 0 -1 4194304 0 0 0 0 0 0 0 0 20 0 1 0 987654 1000 100\n"
	write("4242/stat", "4242 (a) tool (x) S 77 4200 4200"+rest)
	write("4243/stat", "4243 (gone) Z 77 4200 4200"+rest)
	for _, boot := range []string{"btime 1700000000\n", "btime 1600000000\n"} {
		write("stat", boot)
		table, err := readProcessTable(root)
		want := processEntry{ref: Reference{4242, "987654"}, parent: 77, group: 4200}
		if err != nil || len(table) != 1 || table[0] != want {
			t.Fatalf("after %q: %+v, %v", boot, table, err)
		}
	}
}
