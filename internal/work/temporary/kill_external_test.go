//go:build external && unix

package temporary

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// It starts this test program again and kills it hard: what that one made goes, and what a
// living one made stays.
func TestAfterAKill(t *testing.T) {
	const child = "MARSHAL_TEST_HOLDS_A_FOLDER"
	if os.Getenv(child) != "" {
		folder, _, err := Make()
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(folder, "index"), nil, 0o600)
		os.Stdout.WriteString("made " + folder + "\n")
		time.Sleep(time.Minute) // it is killed long before
		return
	}
	in := t.TempDir()
	begin := func() (folder string, kill func()) {
		c := exec.Command(os.Args[0], "-test.run=^TestAfterAKill$")
		c.Env = append(os.Environ(), child+"=1", "TMPDIR="+in)
		out, err := c.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		kill = func() { c.Process.Kill(); c.Wait() }
		t.Cleanup(kill)
		for lines := bufio.NewScanner(out); lines.Scan(); {
			if folder, made := strings.CutPrefix(lines.Text(), "made "); made {
				return folder, kill
			}
		}
		t.Fatal("it made no folder")
		return "", kill
	}
	killed, kill := begin()
	lives, _ := begin()
	kill()
	Clear(in)
	if _, err := os.Stat(killed); !os.IsNotExist(err) {
		t.Errorf("%s is still there", killed)
	}
	if _, err := os.Stat(lives); err != nil {
		t.Error(err)
	}
}
