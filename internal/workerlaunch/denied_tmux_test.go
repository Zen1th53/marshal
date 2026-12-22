//go:build unix

package workerlaunch

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The host has no TMUX. The socket its terminal named is the only trace of
// the owner's tmux server.
func deniedTmuxFolder(t *testing.T) (folder, canonical string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", "")
	t.Setenv(DeniedTmuxSocketEnv, "")
	folder = filepath.Join(t.TempDir(), "owner's own tmux")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(folder)
	if err != nil {
		t.Fatal(err)
	}
	return folder, canonical
}

func TestDeniedTmuxSocketFolderIsListed(t *testing.T) {
	folder, canonical := deniedTmuxFolder(t)
	usual := tmuxSocketDirectories()
	if slices.Contains(usual, canonical) {
		t.Fatal("the folder is denied without the variable")
	}
	for _, ignored := range []string{"", "relative/socket", "./socket", "socket"} {
		t.Setenv(DeniedTmuxSocketEnv, ignored)
		if got := tmuxSocketDirectories(); !slices.Equal(got, usual) {
			t.Errorf("%q changed the denied folders to %q", ignored, got)
		}
	}
	// The value is a path, not a TMUX value: a comma belongs to it.
	for _, name := range []string{"server", "my server", "a,b"} {
		t.Setenv(DeniedTmuxSocketEnv, filepath.Join(folder, name))
		if got := tmuxSocketDirectories(); !slices.Equal(got, append(slices.Clone(usual), canonical)) {
			t.Errorf("%q gives the denied folders %q", name, got)
		}
	}
	// The server around this process stays denied beside it.
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX", filepath.Join(other, "server")+",1,0")
	if got := tmuxSocketDirectories(); !slices.Contains(got, other) || !slices.Contains(got, canonical) {
		t.Errorf("one of the two servers is not denied: %q", got)
	}
}

// Workers of both editions must not learn where the owner's server is.
func TestDeniedTmuxSocketIsNotGivenToWorkers(t *testing.T) {
	folder, _ := deniedTmuxFolder(t)
	if _, err := EnsureOperator(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Setenv(DeniedTmuxSocketEnv, filepath.Join(folder, "server"))
	script := []string{"/bin/sh", "-c", `echo "worker:$` + DeniedTmuxSocketEnv + `"`}
	output, err := CombinedOutput(exec.Command(script[0], script[1:]...))
	if err != nil || string(output) != "worker:\n" {
		t.Errorf("a worker started directly: %q %v", output, err)
	}
	argv, cleanup, err := CommandInDir(script, "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	output, err = exec.Command(argv[0], argv[1:]...).CombinedOutput()
	if err != nil || string(output) != "worker:\n" {
		t.Errorf("a worker started in a pane: %q %v", output, err)
	}
}

// The default edition adds no sandbox; the governed sandbox names the folder.
func TestDeniedTmuxSocketFolderInLaunchRules(t *testing.T) {
	folder, canonical := deniedTmuxFolder(t)
	if _, err := EnsureOperator(t.Context()); err != nil {
		t.Fatal(err)
	}
	launch := func() []string {
		cmd := exec.Command("/bin/echo", "work")
		cleanup, err := Prepare(cmd)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cleanup)
		return cmd.Args
	}
	without := launch()
	t.Setenv(DeniedTmuxSocketEnv, filepath.Join(folder, "server"))
	with := launch()
	if strings.Contains(strings.Join(without, "\n"), canonical) {
		t.Fatal("the folder is in the launch rules without the variable")
	}
	if !OSConfinement {
		if !slices.Equal(with, []string{"/bin/echo", "work"}) || !slices.Equal(with, without) {
			t.Fatalf("the default edition changed the launch: %q", with)
		}
		return
	}
	switch runtime.GOOS {
	case "darwin":
		quoted := strconv.Quote(canonical)
		for _, rule := range []string{
			"(deny network-outbound network-inbound (subpath " + quoted + "))",
			"(deny file-write* (subpath " + quoted + "))",
		} {
			if !strings.Contains(with[2], rule) {
				t.Errorf("the sandbox profile lacks %s", rule)
			}
		}
	case "linux":
		if i := slices.Index(with, canonical); i < 1 || with[i-1] != "--tmpfs" {
			t.Errorf("the sandbox does not hide the folder: %q", with)
		}
	}
	if output, err := CombinedOutput(exec.Command("/bin/echo", "confined")); err != nil || string(output) != "confined\n" {
		t.Fatalf("a worker does not start with the folder denied: %q %v", output, err)
	}
}
