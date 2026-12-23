package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/Zen1th53/marshal/internal/autolayer/detect"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// noticeMachine is a synthetic machine: its files, the programs on its PATH,
// and a record of every program Marshal starts and every name it looks up.
type noticeMachine struct {
	mu      sync.Mutex
	started [][]string
	looked  []string
}

func (m *noticeMachine) notifier(goos string, root fs.FS, programs string) *DesktopNotifier {
	n := NewDesktopNotifier()
	n.host.OS, n.host.UID, n.host.Root = goos, 1000, root
	n.host.Look = func(name string) (string, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.looked = append(m.looked, name)
		if slices.Contains(strings.Fields(programs), name) {
			return "/bin/" + name, nil
		}
		return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
	}
	n.start = func(_ context.Context, path string, args ...string) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.started = append(m.started, append([]string{path}, args...))
		return nil
	}
	return n
}

func syntheticLinux(release string) fs.FS {
	return fstest.MapFS{"etc/os-release": {Data: []byte(release)}}
}

var syntheticMac = fstest.MapFS{"usr/bin/osascript": {}}

func TestDesktopNoticeUsesTheToolOfThisMachine(t *testing.T) {
	const title, body = `-title "q"`, `body $HOME; \ 'x'`
	linux := []string{"/bin/notify-send", "-a", "MARSHAL", "--", title, body}
	for _, tt := range []struct {
		name, goos string
		root       fs.FS
		programs   string
		want       []string
	}{
		// The text comes after "--" and is no part of the script.
		{"mac", "darwin", syntheticMac, "git brew notify-send", []string{"/usr/bin/osascript",
			"-e", "on run argv",
			"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
			"-e", "end run", "--", title, body}},
		{"linux", "linux", syntheticLinux("ID=ubuntu\n"), "git claude codex apt sudo notify-send osascript", linux},
		{"linux of no known family", "linux", fstest.MapFS{}, "notify-send", linux},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var m noticeMachine
			n := m.notifier(tt.goos, tt.root, tt.programs)
			if len(m.looked) != 0 {
				t.Fatalf("looked before the first notice: %q", m.looked)
			}
			if err := n.Notify(context.Background(), title, body); err != nil {
				t.Fatal(err)
			}
			// The notice is the only program started: no version is asked.
			if len(m.started) != 1 || !slices.Equal(m.started[0], tt.want) {
				t.Fatalf("started %q, want only %q", m.started, tt.want)
			}
		})
	}
}

func TestMissingNotifierNamesTheCommandAndInstallsNothing(t *testing.T) {
	const page = "https://gitlab.gnome.org/GNOME/libnotify"
	for _, tt := range []struct {
		name, goos    string
		root          fs.FS
		programs      string
		command, page string
		want          string
	}{
		{"debian family", "linux", syntheticLinux("ID=ubuntu\nID_LIKE=debian\n"), "apt sudo", "sudo apt install libnotify-bin", page,
			"Desktop notices are not shown: notify-send is not installed\n" +
				"- To get them, run this yourself: sudo apt install libnotify-bin\n" +
				"- Marshal uses it the next time you open Marshal"},
		{"arch", "linux", syntheticLinux("ID=arch\n"), "pacman sudo", "sudo pacman -S libnotify", page, ""},
		{"no known package manager", "linux", syntheticLinux("ID=nixos\n"), "", "", page,
			"Desktop notices are not shown: notify-send is not installed\n" +
				"- No install command for this computer: the package manager of this distribution is not known\n" +
				"- Its page: " + page + "\n" +
				"- Marshal uses it the next time you open Marshal"},
		{"mac without its own tool", "darwin", fstest.MapFS{}, "brew", "", "",
			"Desktop notices are not shown: osascript is not installed\n" +
				"- No install command for this computer: osascript is part of the system and cannot be installed on its own"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var m noticeMachine
			err := m.notifier(tt.goos, tt.root, tt.programs).Notify(context.Background(), "title", "body")
			var missing *MissingNotifierError
			if !errors.As(err, &missing) {
				t.Fatalf("error %v", err)
			}
			if missing.Card.Command != tt.command || missing.Card.Page != tt.page {
				t.Fatalf("card %+v", missing.Card)
			}
			if tt.want != "" && err.Error() != tt.want {
				t.Fatalf("text:\n%s\nwant:\n%s", err, tt.want)
			}
			if len(m.started) != 0 {
				t.Fatalf("started %q", m.started)
			}
		})
	}
}

// A look that failed is not a missing tool: no install command is shown.
func TestUnclearNotifierGivesNoInstallCommand(t *testing.T) {
	var m noticeMachine
	n := m.notifier("linux", syntheticLinux("ID=ubuntu\n"), "apt sudo")
	look := n.host.Look
	n.host.Look = func(name string) (string, error) {
		if name == "notify-send" {
			return "", os.ErrPermission
		}
		return look(name)
	}
	err := n.Notify(context.Background(), "title", "body")
	var missing *MissingNotifierError
	if err == nil || errors.As(err, &missing) || strings.Contains(err.Error(), "install") || len(m.started) != 0 {
		t.Fatalf("error %v, started %q", err, m.started)
	}
}

func TestNoNoticeOnAnUnsupportedSystem(t *testing.T) {
	var m noticeMachine
	if err := m.notifier("windows", fstest.MapFS{}, "notify-send").Notify(context.Background(), "title", "body"); err != nil || len(m.started) != 0 {
		t.Fatalf("error %v, started %q", err, m.started)
	}
}

func TestNotifierIsFoundOnce(t *testing.T) {
	for _, programs := range []string{"notify-send", ""} {
		var m noticeMachine
		n := m.notifier("linux", syntheticLinux("ID=ubuntu\n"), programs)
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() { _ = n.Notify(context.Background(), "title", "body") })
		}
		wg.Wait()
		var looks int
		for _, name := range m.looked {
			if name == "notify-send" {
				looks++
			}
		}
		if looks != 1 {
			t.Errorf("programs %q: looked %d times", programs, looks)
		}
	}
}

// The real start: the program gets the texts unchanged, no shell reads them,
// and its failure is reported.
func TestDesktopNoticeStartsTheProgram(t *testing.T) {
	dir := t.TempDir()
	tool, capture := filepath.Join(dir, "notify-send"), filepath.Join(dir, "args")
	t.Setenv("NOTICE_CAPTURE", capture)
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$NOTICE_CAPTURE\"\n[ \"$5\" != fail ]\n"
	if err := os.WriteFile(tool, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	n := NewDesktopNotifier()
	n.host = detect.Host{OS: "linux", UID: 1000, Root: fstest.MapFS{}, Look: func(name string) (string, error) {
		if name == "notify-send" {
			return tool, nil
		}
		return "", exec.ErrNotFound
	}}
	if err := n.Notify(context.Background(), "title; literal", "body $literal"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(capture)
	if err != nil || string(data) != "-a\nMARSHAL\n--\ntitle; literal\nbody $literal\n" {
		t.Fatalf("args %q %v", data, err)
	}
	if err := n.Notify(context.Background(), "title", "fail"); err == nil {
		t.Fatal("a failed notice was not reported")
	}
}

// The notifier of the running machine may not ask any program for its version.
func TestRealNotifierHasNoRunner(t *testing.T) {
	if NewDesktopNotifier().host.Run != nil {
		t.Fatal("looking for the tool could start a program")
	}
}

// Every open window sees the same event; one of them says it, and another takes
// over when that one is gone.
func TestOneWindowShowsTheNotices(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(statepath.Path(root), 0o700); err != nil {
		t.Fatal(err)
	}
	first, second := NewDesktopNotifier(), NewDesktopNotifier()
	if !first.HasTurn(root) || second.HasTurn(root) || !first.HasTurn(root) {
		t.Fatal("not exactly the first window has the turn")
	}
	if !second.HasTurn(t.TempDir()) {
		t.Fatal("a window that cannot tell stays silent")
	}
	if err := first.turn.Close(); err != nil {
		t.Fatal(err)
	}
	if !second.HasTurn(root) {
		t.Fatal("nobody took over from the closed window")
	}
}
