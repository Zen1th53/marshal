//go:build unix

package adapters

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The programs are empty files that are never started: run plays them.
func TestPrepare(t *testing.T) {
	programs := t.TempDir()
	for _, name := range []string{"node", "npm", "codex"} {
		if err := os.WriteFile(filepath.Join(programs, name), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := lookup("codex")
	node, offline := "18.1.0", true
	put := func(folder, version string) {
		home := filepath.Join(folder, "node_modules", filepath.FromSlash(a.Package))
		_ = os.MkdirAll(home, 0o700)
		_ = os.WriteFile(filepath.Join(home, "package.json"), fmt.Appendf(nil, `{"name":%q,"version":%q,"bin":"main.js"}`, a.Package, version), 0o600)
		_ = os.WriteFile(filepath.Join(home, "main.js"), nil, 0o600)
	}
	k := &Keeper{Folder: filepath.Join(t.TempDir(), "adapters"), Env: []string{"PATH=" + programs}}
	k.Run = func(_ context.Context, program string, _ []string, folder string, _ []string, line func(string)) error {
		switch {
		case filepath.Base(program) == "node":
			line("node " + node + " " + program)
		case offline:
			line("npm error code ENOTFOUND")
			return errors.New("exit 1")
		default:
			put(folder, a.Version)
		}
		return nil
	}
	refused := func(engine, words string, button bool) {
		t.Helper()
		_, err := k.Prepare(context.Background(), engine, "")
		var p *Problem
		if !errors.As(err, &p) || !strings.Contains(p.Text, words) || button != (p.Page != "") {
			t.Errorf("%v, want %q", err, words)
		}
	}
	ready := func(want string) *Launch {
		t.Helper()
		l, err := k.Prepare(context.Background(), "codex", "")
		if err != nil || l.Version != want {
			t.Fatalf("%+v, %v", l, err)
		}
		return l
	}
	refused("claude", "not installed", true)
	refused("codex", "Node.js 22", true)
	node = "22.5.0"
	refused("codex", "there is no network", false)
	put(k.home(a, "1.0.0"), "1.0.0")
	old := ready("1.0.0") // the upgrade fails, so the old one goes on
	offline = false
	ready(a.Version).Release()
	k.Worked("codex", a.Version)
	if len(k.installed(a)) != 2 {
		t.Error("a version in use was deleted")
	}
	old.Release()
	k.Worked("codex", a.Version)
	if have := k.installed(a); len(have) != 1 || have[0] != a.Version {
		t.Errorf("installed: %v", have)
	}
}
