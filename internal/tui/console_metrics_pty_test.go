//go:build linux

package tui

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/doctor"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
	"github.com/Zen1th53/marshal/internal/usage"
)

func TestPTYConsoleMetrics(t *testing.T) {
	const child = "MARSHAL_TEST_CONSOLE_METRICS"
	if os.Getenv(child) == "1" {
		runConsoleMetricsFixture(t)
		return
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const rows, wide = 40, 120
	env := []string{child + "=1", "MARSHAL_WEB_OPEN=0", "MARSHAL_CLOUD_ENDPOINT=off", "MARSHAL_TEST_CLASSIC_SCREEN=", "TMPDIR=" + t.TempDir()}
	s := startPTYTUIUntil(t, rows, wide, bin, t.TempDir(), env, " TYPE ", "-test.run=^TestPTYConsoleMetrics$", "-test.count=1")
	// Only the final row of the replayed screen can prove that the editor
	// changed the line. The unchecked preview already shows the speed.
	wait := func(cols int, focus, box, order string) {
		t.Helper()
		var screen string
		for deadline := time.Now().Add(ptyWait(5 * time.Second)); time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
			screen = s.screenText(rows, cols)
			last := screen[strings.LastIndexByte(screen, '\n')+1:]
			if !strings.HasPrefix(last, " "+focus+" ") || strings.Contains(screen, "Engines on this machine") || strings.Contains(screen, "From you  ") {
				continue
			}
			if box != "" {
				if strings.Contains(screen, "Status line") && strings.Contains(screen, box+" Model speed (t/s)") && strings.Contains(screen, "42 t/s") {
					return
				}
				continue
			}
			if !strings.Contains(screen, "Status line") && strings.Contains(last, order) && strings.Contains(last, "42 t/s") == strings.Contains(order, "42 t/s") {
				return
			}
		}
		t.Fatalf("waiting for %s %q %q at %d columns:\n%s", focus, box, order, cols, screen)
	}
	const initial = "claude fixture-model-long › manual"
	const enabled = "42 t/s › " + initial
	wait(wide, "TYPE", "", initial)
	s.send("\t")
	wait(wide, "KEYS", "", initial)
	s.send("S")
	wait(wide, "KEYS", "[ ]", "")
	// A space immediately after S is part of a typed sentence on the Board.
	time.Sleep(typingSpaceGap)
	s.send(" ")
	wait(wide, "KEYS", "[x]", "")
	s.send("\x1b")
	wait(wide, "KEYS", "", enabled)
	setWinsize(s.master, rows, 48)
	wait(48, "KEYS", "", initial)
	setWinsize(s.master, rows, wide)
	wait(wide, "KEYS", "", enabled)
}

func runConsoleMetricsFixture(t *testing.T) {
	w := consoleStatusWorkspace(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	fakeProviderCLIs(t, "claude", "codex", "agy", "opencode")
	root := testgit.New(t).Path()
	t.Chdir(root)
	w.workDir = root
	w.closeWebBoard()
	launchDoctor = func(context.Context, string, doctor.Options) doctor.Report { return passReport() }
	if err := w.savePlannerChoice(root, "claude"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	snap := providerSnapshot{Loaded: true, At: now}
	for _, name := range v2ProviderOrder {
		snap.Providers = append(snap.Providers, store.ProviderStatus{Provider: name, VerifiedAt: now})
	}
	w.provSource = fakePickerProviders{ps: snap.Providers}
	w.prov.snap = snap
	w.usage.readFn = func(time.Time) []usage.Quota { return nil }

	pref := settingscatalog.DefaultConsolePreference()
	pref.Layout = settingscatalog.StatusLayout("rate", "engine", "mode")
	pref.Layout[0].Enabled = false
	path, err := settingscatalog.PreferencesPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := settingscatalog.ApplyConsolePreference(path, pref, "owner", 0); err != nil {
		t.Fatal(err)
	}

	// The host's journal has a reply of 84 tokens in 2s.
	h := &namedHost{&journalHost{hub: control.NewHub("one", 32), epoch: "one", process: 1}}
	h.add(control.JournalRecord{Generation: 1, Turn: "m1", State: "running", Text: "one"},
		control.JournalRecord{Generation: 1, Turn: "m1", Kind: "result", Usage: usedBy(84, 2*time.Second)})
	w.executionClient = h
	if _, err := w.selectTerminalView(t.Context(), "console"); err != nil {
		t.Fatal(err)
	}
	w.terminal = NewTerminal(os.Stdin, os.Stdout)
	w.uiEvents = make(chan func(), 64)
	w.attachNativeChat(journalChat{newFakeChatTransport()}, root, nil, nil, nil, nil, "", false, "claude")
	log := w.consoleThreadCurrent()
	chatWaitFor(t, "the journal", func() bool { return log.place().Seq == 2 && w.v2LiveChat().Facts != nil })
	w.refreshV2Marshal(t.Context(), w.v2ProbeInput(w.v2LiveChat()))
	b := w.boardV2()
	if rate := vm.ProjectConsole(b).Status.Rate; rate == nil || *rate != 42 {
		t.Fatal("missing measured speed")
	}
	engines := vm.ProjectFirstUse(b.Limits, nil).Engines
	if len(engines) != len(v2ProviderOrder) {
		t.Fatalf("incomplete readiness: %v", engines)
	}
	for _, row := range engines {
		if row.State != vm.EngineReady {
			t.Fatalf("engine unavailable: %v", row)
		}
	}
	if err := w.runRawTerminal(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// namedHost says which model its conversation uses.
type namedHost struct{ *journalHost }

func (h *namedHost) SessionOperation(ctx context.Context, c control.SessionCommand) (control.SessionReply, error) {
	if _, ok := c.Operation.(control.ReadFacts); ok {
		return control.SessionReply{Facts: &control.SessionFacts{RunsModel: "fixture-model-long"}}, nil
	}
	return h.journalHost.SessionOperation(ctx, c)
}
