package console

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/rivo/uniseg"
)

type firstUseSetup bool

func (verified firstUseSetup) VerifiedInstallCommand(id string) (string, bool) {
	return provider.Must("codex").InstallHint, bool(verified) && id == "codex"
}

func firstUseFixture() (vm.Board, FirstUseView, FirstUseActions) {
	b := vm.Board{Now: time.Unix(100, 0), Limits: []vm.ProviderLimits{
		{Provider: "claude", Dispatch: true, State: vm.LimitUsable},
		{Provider: "codex", Dispatch: true, State: vm.LimitNotInstalled, Reason: "diagnostic", Stale: true},
		{Provider: "agy", Dispatch: true, State: vm.LimitUsable, Err: "diagnostic"},
		{Provider: "opencode", Dispatch: true, State: vm.LimitUsable},
		{Provider: "codex", State: vm.LimitUsable, Account: "secondary"},
	}}
	return b, FirstUseView{Cols: 80, Rows: 21, Plain: true, Focused: true}, FirstUseActions{
		Copy:       func(string) (bool, error) { return true, nil },
		CheckAgain: func(context.Context) error { return nil },
	}
}

func TestFirstUseProjection(t *testing.T) {
	b, v, a := firstUseFixture()
	var c FirstUseCard
	for _, setup := range []vm.PlatformSetup{nil, firstUseSetup(false)} {
		c.Update(b, setup)
		text := strings.Join(c.Render(v, FirstUseActions{}), "\n")
		for _, want := range []string{"Claude", "missing", "unknown", "OpenCode (worker only) ready"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q in %s", want, text)
			}
		}
		for _, hidden := range []string{"diagnostic", "secondary", "copy", "Check again"} {
			if strings.Contains(text, hidden) {
				t.Errorf("unexpected %q", hidden)
			}
		}
		if strings.Count(text, "$ npm") != 1 {
			t.Fatalf("want the known command once: %s", text)
		}
	}
	c.Update(b, firstUseSetup(true))
	text := strings.Join(c.Render(v, FirstUseActions{}), "\n")
	if strings.Count(text, "npm") != 1 || strings.Count(text, "not found") != 1 || strings.Contains(text, "c copy") {
		t.Fatal(text)
	}
	for _, key := range "c1" {
		if _, ok := c.Key(v, key, FirstUseActions{}); ok {
			t.Fatal("unsupported action")
		}
	}
	c.Update(vm.Board{}, nil)
	if c.Render(v, a) != nil {
		t.Fatal("empty frame retained card")
	}
}

func TestFirstUseCopy(t *testing.T) {
	b, v, a := firstUseFixture()
	for _, tc := range []struct {
		confirmed bool
		err       error
		want      string
	}{
		{true, nil, "Copied"}, {false, nil, "Sent. Select if paste fails."}, {false, errors.New("diagnostic"), "Copy blocked. Select command."},
	} {
		var c FirstUseCard
		c.Update(b, firstUseSetup(true))
		v.Cols, v.Rows = 48, 13
		var copied string
		a.Copy = func(command string) (bool, error) { copied = command; return tc.confirmed, tc.err }
		job, ok := c.Key(v, 'c', a)
		if !ok || job == nil || copied != "" {
			t.Fatal("copy must wait for dispatch")
		}
		if again, ok := c.Key(v, 'c', a); !ok || again != nil {
			t.Fatal("duplicate copy")
		}
		finish := job(t.Context())
		if !finish(b.Now) || finish(b.Now) {
			t.Fatal("completion must apply once")
		}
		c.Update(b, firstUseSetup(true))
		text := strings.Join(c.Render(v, a), "\n")
		if copied != provider.Must("codex").InstallHint || !strings.Contains(text, "$ "+copied) || !strings.Contains(text, tc.want) || strings.Contains(text, "diagnostic") {
			t.Fatal(text)
		}
		b.Now = b.Now.Add(2 * time.Second)
		c.Update(b, firstUseSetup(true))
		expired := strings.Join(c.Render(v, a), "\n")
		if strings.Contains(expired, tc.want) || !strings.Contains(expired, "c copy") {
			t.Fatal("feedback did not expire")
		}
	}
}

func TestFirstUseAsyncRecheck(t *testing.T) {
	b, v, a := firstUseFixture()
	var c FirstUseCard
	c.Update(b, firstUseSetup(true))
	started, release := make(chan struct{}), make(chan struct{})
	a.CheckAgain = func(ctx context.Context) error {
		close(started)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	job, ok := c.Key(v, '1', a)
	select {
	case <-started:
		t.Fatal("check ran during key handling")
	default:
	}
	if !ok || job == nil {
		t.Fatal("no check")
	}
	done := make(chan func(time.Time) bool, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() { done <- job(ctx) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("check never started")
	}
	c.Update(b, firstUseSetup(true))
	if again, ok := c.Key(v, '1', a); !ok || again != nil {
		t.Fatal("duplicate check")
	}
	if !strings.Contains(strings.Join(c.Render(v, a), "\n"), "Checking...") {
		t.Fatal("missing progress")
	}
	copyJob, ok := c.Key(v, 'c', a)
	if !ok || copyJob == nil {
		t.Fatal("copy unavailable while checking")
	}
	late := copyJob(ctx)
	close(release)
	finish := <-done
	if !finish(b.Now) || !strings.Contains(strings.Join(c.Render(v, a), "\n"), "missing") {
		t.Fatal("callback changed readiness")
	}
	b.Limits[1].State, b.Limits[1].Stale = vm.LimitUsable, false
	c.Update(b, firstUseSetup(true))
	text := strings.Join(c.Render(v, a), "\n")
	if late(b.Now) || strings.Contains(text, "npm") || strings.Contains(text, "missing") || strings.Count(text, "Engines on this machine") != 1 {
		t.Fatal(text)
	}
	a.CheckAgain = func(context.Context) error { return errors.New("diagnostic") }
	job, ok = c.Key(v, '1', a)
	if !ok || job == nil || !job(ctx)(b.Now) {
		t.Fatal("lost check focus")
	}
	text = strings.Join(c.Render(v, a), "\n")
	if !strings.Contains(text, "Check failed") || strings.Contains(text, "diagnostic") {
		t.Fatal(text)
	}
}

func TestFirstUseLegacyAndReconnect(t *testing.T) {
	b, v, a := firstUseFixture()
	var c FirstUseCard
	c.Update(b, firstUseSetup(true))
	for _, key := range "r?yq\r\t\x1b\x03X/pm" {
		if _, ok := c.Key(v, key, a); ok {
			t.Fatalf("claimed legacy %q", key)
		}
	}
	for _, key := range "c1" {
		v.Focused = false
		if _, ok := c.Key(v, key, a); ok {
			t.Fatal("claimed typing or overlay key")
		}
		v.Focused, v.LaunchBlocked = true, true
		if _, ok := c.Key(v, key, a); ok || c.Render(v, a) != nil {
			t.Fatal("overrode blocked launch")
		}
		v.LaunchBlocked = false
		job, ok := c.Key(v, key, a)
		if !ok || job == nil {
			t.Fatal("missing action")
		}
		late := job(t.Context())
		c = FirstUseCard{}
		c.Update(b, firstUseSetup(true))
		next, ok := c.Key(v, key, a)
		if !ok || next == nil || late(b.Now) || !next(t.Context())(b.Now) {
			t.Fatal("old session affected new one")
		}
	}
}

func TestFirstUseResize(t *testing.T) {
	b, v, a := firstUseFixture()
	var c FirstUseCard
	c.Update(b, firstUseSetup(true))
	// Simulate a localized reason without introducing another projection.
	c.data.Guidance.Reason = "確認 👩‍💻 e\u0301"
	for _, w := range []int{120, 80, 48, 40, 20, 1, 0, 48, 120} {
		v.Cols = w
		lines := c.Render(v, a)
		if w < 40 {
			if _, ok := c.Key(v, 'c', a); ok || len(lines) != 0 {
				t.Fatal("hidden action")
			}
			continue
		}
		if !strings.Contains(strings.Join(lines, "\n"), c.data.Guidance.Reason) {
			t.Fatal("lost wide text")
		}
		for _, line := range lines {
			if uniseg.StringWidth(line) != w {
				t.Fatalf("width %d: %q", w, line)
			}
		}
	}
	v.Rows = 3
	if c.Render(v, a) != nil {
		t.Fatal("partial command")
	}
}

func TestFirstUseGoldens(t *testing.T) {
	b, v, a := firstUseFixture()
	var c FirstUseCard
	c.Update(b, firstUseSetup(true))
	sgr := regexp.MustCompile("\x1b\\[[0-9;]+m")
	for _, tc := range []struct {
		name         string
		cols, rows   int
		light, ascii bool
	}{
		{"firstuse-dark-80x24", 80, 24, false, false},
		{"firstuse-light-120x40", 120, 40, true, false},
		{"firstuse-ascii-48x30", 48, 30, false, true},
	} {
		v.Cols, v.Rows, v.Light, v.ASCII, v.Plain = tc.cols, tc.rows-3, tc.light, tc.ascii, tc.ascii
		lines := c.Render(v, a)
		bg := "48;5;232m"
		if tc.light {
			bg = "48;5;231m"
		}
		for i, line := range lines {
			if !tc.ascii && !strings.Contains(line, bg) {
				t.Fatal("missing palette")
			}
			line = sgr.ReplaceAllString(line, "")
			if uniseg.StringWidth(line) != v.Cols {
				t.Fatalf("wrong width: %q", line)
			}
			lines[i] = strings.TrimRight(line, " ")
		}
		want, err := os.ReadFile(filepath.Join("..", "..", "testdata", "board", "console", tc.name+".golden"))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(lines, "\n") + "\n"; got != string(want) {
			t.Errorf("%s mismatch:\n%s", tc.name, got)
		}
	}
}

func TestFirstUseKnownInstall(t *testing.T) {
	b, v, a := firstUseFixture()
	v.Cols = 40
	checks := 0
	a.CheckAgain = func(context.Context) error { checks++; return nil }
	var copied string
	a.Copy = func(text string) (bool, error) { copied = text; return true, nil }
	var c FirstUseCard
	c.Update(b, firstUseSetup(true))
	for id, want := range map[string]string{
		"claude":   "Claude was not found on PATH.",
		"agy":      "Antigravity (agy) isn't on PATH.",
		"opencode": "OpenCode was not found on PATH.",
	} {
		b.Limits = []vm.ProviderLimits{{Provider: id, Dispatch: true, State: vm.LimitNotInstalled, Stale: true, Reason: "private"}}
		c.Update(b, firstUseSetup(true))
		text := strings.Join(c.Render(v, a), "\n")
		if strings.Count(text, want) != 1 || !strings.Contains(text, "1 Check again") {
			t.Fatal(text)
		}
		for _, hidden := range []string{"private", "npm", "2 copy"} {
			if strings.Contains(text, hidden) {
				t.Fatal(text)
			}
		}
		hint := provider.Must(id).InstallHint
		for part, rest := "", hint; rest != ""; {
			part, rest = rest[:min(v.Cols-8, len(rest))], rest[min(v.Cols-8, len(rest)):]
			if !strings.Contains(text, part) {
				t.Fatalf("missing %q in %s", part, text)
			}
		}
		if strings.Contains(text, "$ ") {
			t.Fatalf("a link is no command: %s", text)
		}
		// Copy takes the whole text, however the narrow card breaks it.
		if job, handled := c.Key(v, 'c', a); !handled || job == nil || !job(t.Context())(b.Now) || copied != hint {
			t.Fatalf("copied %q, want %q", copied, hint)
		}
		before := checks
		job, handled := c.Key(v, '1', a)
		if !handled || job == nil || !job(t.Context())(b.Now) || checks != before+1 {
			t.Fatal("missing recheck")
		}
		b.Limits[0].State = vm.LimitUsable
		c.Update(b, firstUseSetup(true))
		text = strings.Join(c.Render(v, a), "\n")
		if !strings.Contains(text, "unknown") || strings.Contains(text, "PATH") || strings.Contains(text, "Check complete") {
			t.Fatal(text)
		}
	}
}

func TestFirstUseMixedReasons(t *testing.T) {
	b, v, a := firstUseFixture()
	b.Limits = b.Limits[:4]
	for i := range b.Limits {
		b.Limits[i].State, b.Limits[i].Err = vm.LimitNotInstalled, ""
	}
	var c FirstUseCard
	c.Update(b, firstUseSetup(true))
	text := strings.Join(c.Render(v, a), "\n")
	for _, want := range []string{"Claude was not found", "Antigravity (agy) isn't on PATH.", "OpenCode was not found", "OpenCode (worker only) missing", "codex was not found", "$ npm", "https://code.claude.com/docs/en/setup", "https://antigravity.google", "https://opencode.ai", "c copy", "2 copy", "3 copy", "4 copy", "1 Check again"} {
		if strings.Count(text, want) != 1 {
			t.Fatalf("want one %q in %s", want, text)
		}
	}
}
