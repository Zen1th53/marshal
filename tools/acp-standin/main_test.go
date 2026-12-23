package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
)

const patience = 30 * time.Second

// The test binary is the program that a kit of these tests holds.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && (os.Args[1] == "as" || os.Args[1] == "child") {
		main()
	}
	os.Exit(m.Run())
}

// testKit makes a kit and lets change alter what it says.
func testKit(t *testing.T, change func(*kit)) *kit {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "it's a kit") // a name that a careless script breaks on
	if err := newKit(dir); err != nil {
		t.Fatal(err)
	}
	return alter(t, dir, change)
}

func alter(t *testing.T, dir string, change func(*kit)) *kit {
	t.Helper()
	k, err := openKit(dir)
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(k)
		if err := writeJSON(filepath.Join(dir, "kit.json"), k); err != nil {
			t.Fatal(err)
		}
	}
	return k
}

func (k *kit) call(ctx context.Context, name string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, filepath.Join(k.dir, "bin", name), args...)
	out, err := command.CombinedOutput()
	return string(out), err
}

func (k *kit) install(ctx context.Context, name, version string) (entry, said string, err error) {
	pkg, _, _ := acptest.Package(name)
	prefix := filepath.Join(k.dir, "staging-"+name+"-"+version)
	said, err = k.call(ctx, "npm", "install", "--prefix", prefix, "--save-exact", "--omit=optional", "--no-audit", "--no-fund", "--loglevel=error", pkg+"@"+version)
	return filepath.Join(prefix, "node_modules", filepath.FromSlash(pkg), "dist", "index.js"), said, err
}

func (k *kit) mustInstall(t *testing.T, name, version string) string {
	t.Helper()
	entry, said, err := k.install(t.Context(), name, version)
	if err != nil {
		t.Fatalf("%v: %s", err, said)
	}
	return entry
}

func (k *kit) journal(t *testing.T, kind string) []json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(k.dir, "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []json.RawMessage
	for line := range bytes.Lines(raw) {
		var e acptest.Entry
		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatalf("%v: %s", err, line)
		}
		if e.Kind == kind {
			out = append(out, e.Data)
		}
	}
	return out
}

func talk(t *testing.T, name, node, entry string, d chattransport.DriverOptions) (*acp.Session, error) {
	t.Helper()
	s := acp.New(acp.Options{Name: name, Command: []string{entry}}, d)
	t.Cleanup(func() { _ = s.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), patience)
	defer cancel()
	return s, s.Start(ctx, chattransport.Session{Binary: node, Dir: t.TempDir(), Env: os.Environ()})
}

func until(t *testing.T, s *acp.Session, kind chattransport.EventKind) chattransport.Event {
	t.Helper()
	limit := time.After(patience)
	for {
		select {
		case o, ok := <-s.Events():
			if !ok {
				t.Fatalf("the stream ended before %s", kind)
			}
			if o.Event != nil && o.Event.Kind == kind {
				return *o.Event
			}
		case <-limit:
			t.Fatalf("no %s", kind)
		}
	}
}

func say(t *testing.T, s *acp.Session, id, text string) {
	t.Helper()
	if err := s.Send(t.Context(), chattransport.Turn{ID: id, Text: text}, chattransport.Delivery{}); err != nil {
		t.Fatal(err)
	}
}

// Installed by the kit's npm and started by the kit's node, both adapters talk
// with Marshal's own core, and a second process continues the session.
func TestInstallAndTalk(t *testing.T) {
	t.Parallel()
	for _, name := range []string{acptest.Claude, acptest.Codex} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := testKit(t, nil)
			_, version, _ := acptest.Package(name)
			entry := k.mustInstall(t, name, version)
			node := filepath.Join(k.dir, "bin", "node")
			s, err := talk(t, name, node, entry, chattransport.DriverOptions{})
			if err != nil {
				t.Fatal(err)
			}
			id := until(t, s, chattransport.EventSession).SessionID
			say(t, s, "1", "hello")
			if text := until(t, s, chattransport.EventText).Text; text != "Stand-in answer to: hello" {
				t.Errorf("answer %q", text)
			}
			until(t, s, chattransport.EventResult)
			if err := s.Resume(t.Context(), chattransport.SessionRef{ID: id}); err != nil {
				t.Errorf("the next process: %v", err)
			}
			if n := len(k.journal(t, "installed")); n != 1 {
				t.Errorf("%d installs", n)
			}
			if n := len(k.journal(t, "start")); n != 2 {
				t.Errorf("%d processes", n)
			}
		})
	}
}

// The entry file also runs under the node of the machine.
func TestRealNode(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("this machine has no node")
	}
	k := testKit(t, nil)
	s, err := talk(t, "codex", node, k.mustInstall(t, "codex", "2.17.0"), chattransport.DriverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	say(t, s, "1", "hello")
	if text := until(t, s, chattransport.EventText).Text; text != "Stand-in answer to: hello" {
		t.Errorf("answer %q", text)
	}
}

// Each version does what the kit says about it.
func TestVersions(t *testing.T) {
	t.Parallel()
	k := testKit(t, func(k *kit) {
		k.Adapters["codex"] = published{Registry: "2.18.0", Versions: map[string]string{"2.17.0": "", "2.18.0": "dies-at-start", "2.19.0": "own.json"}}
	})
	if err := os.WriteFile(filepath.Join(k.dir, "own.json"), []byte(`{"turns":[{"steps":[{"say":"my own"}]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(k.dir, "bin", "node")
	if _, err := talk(t, "codex", node, k.mustInstall(t, "codex", "2.18.0"), chattransport.DriverOptions{}); err == nil || !strings.Contains(err.Error(), "Cannot find module") {
		t.Errorf("the bad version: %v", err)
	}
	if _, err := talk(t, "codex", node, k.mustInstall(t, "codex", "2.17.0"), chattransport.DriverOptions{}); err != nil {
		t.Errorf("the good version: %v", err)
	}
	s, err := talk(t, "codex", node, k.mustInstall(t, "codex", "2.19.0"), chattransport.DriverOptions{})
	if err != nil {
		t.Fatal(err)
	}
	say(t, s, "1", "hello")
	if text := until(t, s, chattransport.EventText).Text; text != "my own" {
		t.Errorf("answer %q", text)
	}
}

func TestNPM(t *testing.T) {
	t.Parallel()
	k := testKit(t, nil)
	for _, c := range []struct {
		name, version string
		change        func(*kit)
		want          string
	}{
		{"claude", "0.119.2", func(k *kit) { k.Network = "down" }, "ENOTFOUND"},
		{"claude", "0.119.2", func(k *kit) { k.Network, k.NPM.Mode = "up", "fail" }, "EACCES"},
		{"claude", "9.9.9", func(k *kit) { k.NPM.Mode = "" }, "No matching version found for @agentclientprotocol/claude-agent-acp@9.9.9."},
	} {
		alter(t, k.dir, c.change)
		if entry, said, err := k.install(t.Context(), c.name, c.version); err == nil || !strings.Contains(said, c.want) || exists(entry) {
			t.Errorf("wanted %s: %v, %s", c.want, err, said)
		}
	}
	if said, err := k.call(t.Context(), "npm", "install", "--global", "x@1"); err == nil || !strings.Contains(said, `does not know "--global"`) {
		t.Errorf("an unknown flag: %v, %s", err, said)
	}
}

// An install that is broken off, or that is not what was asked for.
func TestNPMLeavesHalf(t *testing.T) {
	t.Parallel()
	for mode, complete := range map[string][2]bool{"hang": {false, false}, "half": {true, false}, "no-entry": {true, false}, "wrong-version": {true, true}} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			k := testKit(t, func(k *kit) { k.NPM.Mode = mode })
			ctx, cancel := t.Context(), func() {}
			hangs := mode == "hang" || mode == "half"
			if hangs {
				ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
			}
			defer cancel()
			entry, said, err := k.install(ctx, "claude", "0.119.2")
			about := filepath.Join(filepath.Dir(filepath.Dir(entry)), "package.json")
			if (err != nil) != hangs || exists(about) != complete[0] || exists(entry) != complete[1] {
				t.Errorf("%v, %s, package.json %v, entry %v", err, said, exists(about), exists(entry))
			}
			if raw, _ := os.ReadFile(about); mode == "wrong-version" && !strings.Contains(string(raw), `"0.0.1"`) {
				t.Errorf("it wrote %s", raw)
			}
		})
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func TestRegistry(t *testing.T) {
	t.Parallel()
	k := testKit(t, nil)
	server := httptest.NewServer(registryHandler(k.dir))
	defer server.Close()
	get := func(limit time.Duration) (int, string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		defer cancel()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+registryPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return 0, "", err
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(response.Body)
		return response.StatusCode, string(raw), err
	}
	code, text, err := get(patience)
	if err != nil || code != 200 || !json.Valid([]byte(text)) ||
		!strings.Contains(text, `"package":"@agentclientprotocol/claude-agent-acp@0.119.2"`) || !strings.Contains(text, `"id":"codex-acp"`) {
		t.Errorf("good: %d %v %s", code, err, text)
	}
	alter(t, k.dir, func(k *kit) { k.Adapters["codex"] = published{Registry: "3.0.0"}; k.Registry.Answer = "huge" })
	if _, text, err := get(patience); err != nil || len(text) <= 16<<20 || !strings.Contains(text, "codex-acp@3.0.0") {
		t.Errorf("huge: %v, %d bytes", err, len(text))
	}
	alter(t, k.dir, func(k *kit) { k.Registry.Answer = "broken" })
	if _, text, err := get(patience); err != nil || json.Valid([]byte(text)) {
		t.Errorf("broken: %v %s", err, text)
	}
	alter(t, k.dir, func(k *kit) { k.Registry.Answer = "error" })
	if code, _, _ := get(patience); code != 502 {
		t.Errorf("error: %d", code)
	}
	alter(t, k.dir, func(k *kit) { k.Registry.Answer = "silent" })
	if _, _, err := get(300 * time.Millisecond); err == nil {
		t.Error("silent: it answered")
	}
	alter(t, k.dir, func(k *kit) { k.Network = "down" })
	if _, _, err := get(patience); err == nil {
		t.Error("down: it answered")
	}
}

func TestVendors(t *testing.T) {
	t.Parallel()
	k := testKit(t, func(k *kit) {
		k.Node = "v20.11.0"
		k.Vendors["claude"] = vendorSays{Version: "2.0.14", Run: "/bin/echo"}
	})
	for _, c := range [][]string{
		{"node", "--version", "v20.11.0"}, {"node", "-p", "process.execPath", filepath.Join(k.dir, "bin", "node")},
		{"claude", "--version", "2.0.14 (Claude Code)"}, {"claude", "-p", "hi", "-p hi"}, {"codex", "--version", "codex-cli 0.179.0"},
	} {
		n := len(c) - 1
		if said, err := k.call(t.Context(), c[0], c[1:n]...); err != nil || strings.TrimSpace(said) != c[n] {
			t.Errorf("%q: %v, %q", c[:n], err, said)
		}
	}
	if said, err := k.call(t.Context(), "codex", "exec"); err == nil || !strings.Contains(said, "only says its version") {
		t.Errorf("codex exec: %v, %s", err, said)
	}
}

// Nothing of an adapter is left after Marshal closed it, however badly the
// adapter and the program below it behave.
func TestNothingSurvives(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the end of a process is read from /proc")
	}
	for _, name := range []string{"tidy-child", "stubborn-child", "stubborn"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := testKit(t, func(k *kit) { k.Adapters["claude"].Versions["0.119.2"] = name })
			s, err := talk(t, "claude", filepath.Join(k.dir, "bin", "node"), k.mustInstall(t, "claude", "0.119.2"), chattransport.DriverOptions{})
			if err != nil {
				t.Fatal(err)
			}
			say(t, s, "1", "work")
			until(t, s, chattransport.EventTextDelta)
			if found := k.journal(t, "child"); len(found) != 1 || !strings.Contains(strings.Join(running(k.dir), "\n"), " child ") {
				t.Fatalf("no program below the adapter: %s, running %q", found, running(k.dir))
			}
			if err := s.Close(); err != nil {
				t.Error(err)
			}
			for end := time.Now().Add(patience); len(running(k.dir)) > 0; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("still running: %q", running(k.dir))
				}
			}
		})
	}
}

// running names the live processes whose command line holds dir. The process
// numbers in the journal are no help here: an adapter can run in a number space
// of its own, where they mean other processes than here.
func running(dir string) (found []string) {
	lines, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, name := range lines {
		// It is empty for a process that ended and waits to be reaped.
		if raw, _ := os.ReadFile(name); strings.Contains(string(raw), dir) {
			found = append(found, strings.ReplaceAll(string(raw), "\x00", " "))
		}
	}
	return found
}
