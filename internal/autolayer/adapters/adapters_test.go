package adapters

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Zen1th53/marshal/internal/autolayer/cards"
	"github.com/Zen1th53/marshal/internal/autolayer/detect"
)

var syntheticNow = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

// syntheticHost is a hand-made Debian machine with the named programs. Every
// program answers --version with answers[name], or fails with failures[name].
func syntheticHost(programs string, answers map[string]string, failures map[string]error) detect.Host {
	return detect.Host{
		OS: "linux", Arch: "amd64", UID: 1000,
		Root: fstest.MapFS{"etc/os-release": {Data: []byte("ID=debian\nVERSION_ID=12\n")}},
		Look: Look(func(name string) (string, error) {
			if slices.Contains(strings.Fields(programs), name) {
				return "/bin/" + name, nil
			}
			return "", fmt.Errorf("%s binary missing", name)
		}),
		Run: func(_ context.Context, path string, _ ...string) (string, error) {
			name := strings.TrimPrefix(path, "/bin/")
			return answers[name], failures[name]
		},
		Now: func() time.Time { return syntheticNow },
	}
}

// Every tool that is read by its version command, with the answer of a version
// this release knows, one of a later version, and one worded in another way.
func TestAnswersOfEveryTool(t *testing.T) {
	for _, tt := range []struct{ id, binary, answer, version, next, nextVersion, reworded string }{
		{"git", "git", "git version 2.39.5\n", "2.39.5", "git version 3.0.0\n", "3.0.0", "git, release three\n"},
		{"claude", "claude", "2.1.354 (Claude Code)\n", "2.1.354", "3.0.0 (Claude Code)\n", "3.0.0", "Claude Code: 3\n"},
		{"codex", "codex", "codex-cli 0.177.4\n", "0.177.4", "codex-cli 1.0.0\n", "1.0.0", "codex 1.0.0-beta (abc)\n"},
		{"agy", "agy", "1.5.10\n", "1.5.10", "2.0.0\n", "2.0.0", "agy build 77\n"},
		{"opencode", "opencode", "2.3.0\n", "2.3.0", "opencode v2.4.1\n", "2.4.1", "opencode: dev\n"},
		{"bubblewrap", "bwrap", "bubblewrap 0.8.0\n", "0.8.0", "bubblewrap 1.0.0\n", "1.0.0", "bwrap one\n"},
	} {
		see := func(answer string, failure error) Need {
			host := syntheticHost(tt.binary, map[string]string{tt.binary: answer}, map[string]error{tt.binary: failure})
			need, ok := For(detect.Detect(t.Context(), host), tt.id, syntheticNow)
			if !ok || need.State != detect.Present || need.Card != (cards.Card{}) || need.Source != "lookup of "+tt.binary || !need.At.Equal(syntheticNow) {
				t.Errorf("%s answering %q (%v): %+v, %v", tt.id, answer, failure, need, ok)
			}
			if need.Version.Source != tt.binary+" --version" || need.Version.Known == (need.Version.Why != "") {
				t.Errorf("%s answering %q: version without its source or reason: %+v", tt.id, answer, need.Version)
			}
			return need
		}
		if got := see(tt.answer, nil).Version; got.Value != tt.version {
			t.Errorf("%s: version %+v, want %s", tt.id, got, tt.version)
		}
		if got := see(tt.next, nil).Version; got.Value != tt.nextVersion {
			t.Errorf("%s after an update: version %+v, want %s", tt.id, got, tt.nextVersion)
		}
		for _, bad := range []string{tt.reworded, "", "\x00\xff"} {
			if got := see(bad, nil).Version; got.Known || got.Value != "" {
				t.Errorf("%s answering %q: version %+v, want unknown", tt.id, bad, got)
			}
		}
		if got := see("", &fs.PathError{Op: "fork/exec", Path: "/bin/" + tt.binary, Err: fs.ErrPermission}).Version; got.Known || strings.Contains(got.Why, "/bin/") {
			t.Errorf("%s refused: version %+v, want unknown without the path", tt.id, got)
		}
	}
}

func TestMissingToolHasOneCommandOrTheReason(t *testing.T) {
	facts := detect.Detect(t.Context(), syntheticHost("apt sudo", nil, nil))
	for id, command := range map[string]string{"git": "sudo apt install git", "bubblewrap": "sudo apt install bubblewrap", "codex": "", "claude": ""} {
		need, ok := For(facts, id, syntheticNow)
		if !ok || need.State != detect.Missing || need.Why == "" || need.Card.Tool != id {
			t.Errorf("%s: %+v, %v", id, need, ok)
		}
		if need.Card.Command != command || (command == "") == (need.Card.NoCommand == "") || need.Card.Page == "" {
			t.Errorf("%s: card %+v, want the command %q", id, need.Card, command)
		}
	}
}

// An old reading must not send the user to install something.
func TestOldReadingIsUnknown(t *testing.T) {
	facts := detect.Detect(t.Context(), syntheticHost("apt sudo codex", map[string]string{"codex": "codex-cli 0.177.4"}, nil))
	undated := facts
	undated.At = time.Time{}
	for name, tt := range map[string]struct {
		facts detect.Facts
		now   time.Time
		known bool
	}{
		"just read":      {facts, syntheticNow, true},
		"at the limit":   {facts, syntheticNow.Add(MaxAge), true},
		"too old":        {facts, syntheticNow.Add(MaxAge + time.Second), false},
		"clock set back": {facts, syntheticNow.Add(-time.Second), false},
		"no time":        {undated, syntheticNow, false},
		"never read":     {detect.Facts{At: syntheticNow}, syntheticNow, false},
	} {
		missing, _ := For(tt.facts, "git", tt.now)
		present, _ := For(tt.facts, "codex", tt.now)
		if tt.known {
			if missing.State != detect.Missing || missing.Card.Command == "" || present.State != detect.Present || !present.Version.Known {
				t.Errorf("%s: %+v, %+v", name, missing, present)
			}
			continue
		}
		for _, need := range []Need{missing, present} {
			if need.State != detect.Unknown || need.Why == "" || need.Card != (cards.Card{}) || need.Version.Known || need.Version.Value != "" {
				t.Errorf("%s: %+v", name, need)
			}
		}
	}
}

func TestToolsOutsideTheTableAndSystem(t *testing.T) {
	facts := detect.Detect(t.Context(), syntheticHost("", nil, nil))
	if need, ok := For(facts, "no-such-tool", syntheticNow); ok {
		t.Errorf("unlisted tool: %+v", need)
	}
	need, ok := For(facts, "notifyutil", syntheticNow)
	if !ok || need.State != detect.NotUsed || need.Source != "/usr/bin/notifyutil" || need.Card != (cards.Card{}) {
		t.Errorf("a Mac tool on Linux: %+v, %v", need, ok)
	}
}

func TestLook(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want error
	}{
		{errors.New("codex binary missing"), exec.ErrNotFound},
		{fs.ErrNotExist, exec.ErrNotFound},
		{&exec.Error{Name: "codex", Err: exec.ErrNotFound}, exec.ErrNotFound},
		{&exec.Error{Name: "codex", Err: exec.ErrDot}, exec.ErrDot},
		{&fs.PathError{Op: "stat", Path: "/x", Err: fs.ErrPermission}, fs.ErrPermission},
	} {
		path, err := Look(func(string) (string, error) { return "/x", tt.err })("codex")
		if path != "" || !errors.Is(err, tt.want) || tt.want != exec.ErrNotFound && errors.Is(err, exec.ErrNotFound) {
			t.Errorf("%v: %q, %v", tt.err, path, err)
		}
	}
	if path, err := Look(func(string) (string, error) { return "/x", nil })("codex"); path != "/x" || err != nil {
		t.Errorf("found: %q, %v", path, err)
	}
}

// The package only computes. It takes error names from os/exec, nothing more.
func TestImportsStartNothing(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "adapters.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"errors", "io/fs", "os/exec", "slices", "time",
		"github.com/Zen1th53/marshal/internal/autolayer/cards", "github.com/Zen1th53/marshal/internal/autolayer/detect"}
	for _, spec := range file.Imports {
		if path, _ := strconv.Unquote(spec.Path.Value); spec.Name != nil || !slices.Contains(allowed, path) {
			t.Errorf("import %s", spec.Path.Value)
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		if selector, ok := n.(*ast.SelectorExpr); ok {
			if pkg, ok := selector.X.(*ast.Ident); ok && pkg.Name == "exec" && !strings.HasPrefix(selector.Sel.Name, "Err") {
				t.Errorf("uses exec.%s", selector.Sel.Name)
			}
		}
		return true
	})
}
