package webboard

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// A preferences record as release 1.0.6 wrote it: no Console entry yet.
const settingsAdapterRecord106 = `{"revision":7,"values":{"notifications":"off","display-theme":"light"},` +
	`"changes":[{"id":"c106","key":"notifications","old":"on","new":"off","actor":"owner","at":"2026-12-01T10:00:00Z","revision":7}]}`

// TestConsoleSettingsAdapter runs the Settings adapter in Node against this
// live server. The page side is the Board's own request code from app.js;
// the server side is the real preview, confirmation, commit and receipt
// path, with the Console record written to a 1.0.6 preferences file.
func TestConsoleSettingsAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	wholeFrames(t)
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(path, []byte(settingsAdapterRecord106), 0o600); err != nil {
		t.Fatal(err)
	}
	st := freshSettingsStore(t)
	var active atomic.Bool
	active.Store(true)
	rev := new(atomic.Uint64)
	ctx := context.Background()

	// Rows and capabilities as the terminal host builds them: the work mode
	// is locked and offers no edit while a goal is active.
	board := func() vm.Board {
		rec, err := st.GetMarshalSettings(ctx, "project")
		if err != nil {
			return vm.Board{}
		}
		rows := settingscatalog.Rows(rec.Value, rec.Revision)
		for i := range rows {
			if active.Load() && rows[i].Key == "work-mode" {
				rows[i].LockedReason = marshal.ErrWorkModeLocked.Error()
			}
		}
		return vm.Board{Settings: settingscatalog.Snapshot{Revision: rec.Revision, Rows: rows}}
	}
	s, err := Start(board, func(_ context.Context, a Action) Result {
		return a.Commit(func() Result {
			defer rev.Add(1)
			if a.Command.Key == settingscatalog.ConsolePreferenceKey {
				return ApplyConsoleEdit(st, path, *a.Command)
			}
			if _, err := st.ApplyWebSetting(ctx, *a.Command); err != nil {
				// The terminal host answers every refusal with this one code.
				_, _ = st.RefuseWebSetting(ctx, *a.Command, "stale_or_locked")
				return Result{Status: "refused"}
			}
			return Result{Status: "done"}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	err = s.ConfigureSettings(SettingsConfig{Store: st, Revision: rev.Load, Source: func() SettingsState {
		rec, err := st.GetMarshalSettings(ctx, "project")
		if err != nil {
			return SettingsState{ProjectID: "project", Fence: "session"}
		}
		state := SettingsState{ProjectID: "project", Fence: "session", Capabilities: []SettingCapability{}}
		state.EnableConsole(path, rec.Revision)
		for _, d := range settingscatalog.Catalogue() {
			if (d.Key == "work-mode" && !active.Load()) || d.Key == "rework-limit" || d.Key == "manual-build-minutes" {
				state.Capabilities = append(state.Capabilities, SettingCapability{Op: "settings/set", Target: Target{"setting", d.Key}, Revision: rec.Revision, Values: d.Values})
			}
		}
		return state
	}})
	if err != nil {
		t.Fatal(err)
	}

	runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, node, "testdata/console-settings-adapter.cjs")
	cmd.Env = append(os.Environ(), "MARSHAL_WEB_OPEN=0", "MARSHAL_CLOUD_ENDPOINT=off")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	hello, _ := json.Marshal(map[string]string{"base": "http://" + s.Addr(), "token": s.token})
	fmt.Fprintf(stdin, "%s\n", hello)

	steps := map[string]func() error{
		"backdrop-off": func() error { return checkAdapterPreferences(path, true, 8) },
		"end-goal": func() error {
			active.Store(false)
			rev.Add(1)
			s.invalidateFrame()
			return nil
		},
		"second-client": func() error {
			rec, err := st.GetMarshalSettings(ctx, "project")
			if err != nil {
				return err
			}
			if rec.Value.WorkMode != marshal.WorkModeManual {
				return fmt.Errorf("work mode %q was not saved", rec.Value.WorkMode)
			}
			next := rec.Value
			next.ReworkLimit = 5
			if _, err := st.SetMarshalSettings(ctx, "project", next, rec.Revision); err != nil {
				return err
			}
			rev.Add(1)
			s.invalidateFrame()
			return nil
		},
		"rework-3": func() error {
			rec, err := st.GetMarshalSettings(ctx, "project")
			if err == nil && rec.Value.ReworkLimit != 3 {
				err = fmt.Errorf("rework limit %d after the reloaded edit", rec.Value.ReworkLimit)
			}
			return err
		},
		// A goal starts in the terminal; the page has no newer frame yet.
		"lock-mode": func() error {
			active.Store(true)
			rev.Add(1)
			s.invalidateFrame()
			return nil
		},
		"unlock-mode": func() error {
			active.Store(false)
			rev.Add(1)
			s.invalidateFrame()
			return nil
		},
		"done": func() error { return nil },
	}
	scan := bufio.NewScanner(stdout)
	for scan.Scan() {
		var msg struct{ Step string }
		if json.Unmarshal(scan.Bytes(), &msg) != nil || steps[msg.Step] == nil {
			t.Fatalf("unexpected page output %q", scan.Text())
		}
		if err := steps[msg.Step](); err != nil {
			t.Fatalf("%s: %v", msg.Step, err)
		}
		fmt.Fprintln(stdin, "ok")
	}
	stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("%v\n%s", err, stderr.String())
	}
	if strings.Contains(stderr.String(), s.token) {
		t.Fatal("session secret printed")
	}
	if err := checkAdapterPreferences(path, false, 15); err != nil {
		t.Fatal(err)
	}
}

// wholeFrames makes every frame wait for its settings read. A real page gets
// a late read with its stream's next frame; these pages have no stream and
// read one frame after each change. Call it before the server starts.
func wholeFrames(t *testing.T) {
	t.Helper()
	saved := frameSettingsWait
	frameSettingsWait = time.Minute
	t.Cleanup(func() { frameSettingsWait = saved })
}

// The upgraded record keeps every 1.0.6 value and its history; only the
// backdrop flag and the revision move.
func checkAdapterPreferences(path string, hideDots bool, revision int64) error {
	p, err := settingscatalog.ReadPreferences(path)
	if err != nil {
		return err
	}
	pref, err := settingscatalog.ConsolePreferenceFor(p)
	if err != nil {
		return err
	}
	want := settingscatalog.DefaultConsolePreference()
	want.HideDots = hideDots
	if fmt.Sprint(pref) != fmt.Sprint(want) {
		return fmt.Errorf("console preference %+v, want %+v", pref, want)
	}
	if p.Revision != revision || p.Values["notifications"] != "off" || p.Values["display-theme"] != "light" {
		return fmt.Errorf("1.0.6 values lost: revision %d values %v", p.Revision, p.Values)
	}
	if len(p.Changes) == 0 || p.Changes[0].ID != "c106" {
		return fmt.Errorf("1.0.6 history lost: %+v", p.Changes)
	}
	return nil
}
