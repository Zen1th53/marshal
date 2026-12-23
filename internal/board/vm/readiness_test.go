package vm

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/board/setup"
)

type setupFixture struct {
	id       string
	command  string
	verified bool
}

func (s setupFixture) VerifiedInstallCommand(id string) (string, bool) {
	return s.command, s.verified && id == s.id
}

func TestFirstUseDispatchFacts(t *testing.T) {
	if got := ProjectFirstUse(nil, nil); got.Engines != nil || got.Guidance != nil {
		t.Fatalf("empty snapshot: %+v", got)
	}
	limits := []ProviderLimits{
		{Provider: "claude", Dispatch: true, State: LimitUsable, Account: "private"},
		{Provider: "codex", State: LimitUsable},
		{Provider: "codex", Dispatch: true, State: LimitNotInstalled, Reason: provider.Must("codex").InstallHint},
		{Provider: "agy", Dispatch: true, State: LimitNotChecked, Reason: "private diagnostic"},
		{Provider: "opencode", Dispatch: true, State: LimitNotSignedIn},
		{Provider: "codex\nprivate", Dispatch: true, State: LimitNotInstalled},
		{Provider: "other", Dispatch: true, State: LimitUsable},
	}
	want := FirstUse{Engines: []EngineReadiness{
		{"claude", EngineReady}, {"codex", EngineMissing},
		{"agy", EngineUnknown}, {"opencode", EngineSignedOut},
	}}
	if got := ProjectFirstUse(limits, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("without platform verification: %+v", got)
	}
}

func TestFirstUseRecheck(t *testing.T) {
	setup := setupFixture{"codex", provider.Must("codex").InstallHint, true}
	limits := []ProviderLimits{
		{Provider: "agy", Dispatch: true, State: LimitNotInstalled},
		{Provider: "codex", Dispatch: true, State: LimitNotInstalled, Reason: "private\ndiagnostic"},
	}
	first := ProjectFirstUse(limits, setup)
	want := SetupGuidance{"codex", "codex was not found on PATH.", setup.command}
	if first.Guidance == nil || *first.Guidance != want {
		t.Fatalf("guidance: %+v", first.Guidance)
	}
	limits[1].State = LimitUsable
	next := ProjectFirstUse(limits, setup)
	if next.Guidance != nil || len(next.Engines) != 2 || next.Engines[1].State != EngineReady || first.Engines[1].State != EngineMissing {
		t.Fatalf("before %+v, after %+v", first, next)
	}
}

func TestFirstUseUnknown(t *testing.T) {
	setup := setupFixture{"codex", provider.Must("codex").InstallHint, true}
	missing := ProviderLimits{Provider: "codex", Dispatch: true, State: LimitNotInstalled}
	for _, rows := range [][]ProviderLimits{
		{{Provider: "codex", Dispatch: true}},
		{{Provider: "codex", Dispatch: true, State: "private diagnostic"}},
		{{Provider: "codex", Dispatch: true, State: LimitOut}},
		{{Provider: "codex", Dispatch: true, State: LimitUsable, Stale: true}},
		{{Provider: "codex", Dispatch: true, State: LimitNotInstalled, Err: "private diagnostic"}},
		{missing, {Provider: "codex", Dispatch: true, State: LimitUsable}},
	} {
		want := FirstUse{Engines: []EngineReadiness{{"codex", EngineUnknown}}}
		if got := ProjectFirstUse(rows, setup); !reflect.DeepEqual(got, want) {
			t.Errorf("rows %+v: got %+v", rows, got)
		}
	}
}

func TestFirstUseRejectsUnsafeGuidance(t *testing.T) {
	cmd := provider.Must("codex").InstallHint
	for _, setup := range []setupFixture{
		{"codex", cmd, false},
		{"codex", "", true},
		{"codex", cmd + "\nsecond", true},
		{"codex", cmd + "\r", true},
		{"codex", cmd + "\x1b[0m", true},
		{"codex", cmd + "; second", true},
		{"codex", cmd + " $(second)", true},
		{"codex", "npm i -g @other/package", true},
		{"codex", "arbitrary command", true},
		{"claude", provider.Must("claude").InstallHint, true},
		{"agy", provider.Must("agy").InstallHint, true},
		{"opencode", cmd, true},
	} {
		rows := []ProviderLimits{{Provider: setup.id, Dispatch: true, State: LimitNotInstalled}}
		if got := ProjectFirstUse(rows, setup); got.Guidance != nil {
			t.Errorf("unexpected guidance: %+v", got.Guidance)
		}
	}
}

func TestFirstUseWorkerLabel(t *testing.T) {
	for _, state := range []LimitState{LimitUsable, LimitNotInstalled, LimitNotSignedIn} {
		card := ProjectFirstUse([]ProviderLimits{{Provider: "opencode", Dispatch: true, State: state}}, nil)
		if len(card.Engines) != 1 || card.Engines[0].Label() != "OpenCode (worker only)" {
			t.Fatalf("missing role for %s", state)
		}
	}
	if (EngineReadiness{Provider: "codex"}).Label() != "Codex" || (EngineReadiness{Provider: "unknown"}).Label() != "" {
		t.Fatal("unexpected label")
	}
}

func TestFirstUseMissingWithStaleQuota(t *testing.T) {
	rows := []ProviderLimits{{Provider: "codex", Dispatch: true, State: LimitNotInstalled, Stale: true}}
	setup := setupFixture{"codex", provider.Must("codex").InstallHint, true}
	want := FirstUse{Engines: []EngineReadiness{{"codex", EngineMissing}}}
	for _, source := range []PlatformSetup{nil, setupFixture{"codex", setup.command, false}} {
		if got := ProjectFirstUse(rows, source); !reflect.DeepEqual(got, want) {
			t.Fatalf("unverified guidance: %+v", got)
		}
	}
	want.Guidance = &SetupGuidance{"codex", "codex was not found on PATH.", setup.command}
	if got := ProjectFirstUse(rows, setup); !reflect.DeepEqual(got, want) {
		t.Fatalf("verified guidance: %+v", got)
	}
	rows[0].Stale = false
	rows[0].State = LimitUsable
	want = FirstUse{Engines: []EngineReadiness{{"codex", EngineReady}}}
	if got := ProjectFirstUse(rows, setup); !reflect.DeepEqual(got, want) {
		t.Fatalf("recheck: %+v", got)
	}
}

func TestFirstUseMissingReasons(t *testing.T) {
	for id, want := range map[string]string{
		"claude":   "Claude was not found on PATH.",
		"agy":      "Antigravity (agy) isn't on PATH.",
		"opencode": "OpenCode was not found on PATH.",
	} {
		rows := []ProviderLimits{{Provider: id, Dispatch: true, State: LimitNotInstalled, Stale: true, Reason: "private"}}
		source := setupFixture{id, provider.Must(id).InstallHint, true}
		card := ProjectFirstUse(rows, source)
		if len(card.Engines) != 1 || card.Guidance != nil || card.RowReason(card.Engines[0]) != want {
			t.Fatalf("%s: %+v", id, card)
		}
		rows[0].State = LimitUsable
		for _, stale := range []bool{true, false} {
			rows[0].Stale = stale
			next := ProjectFirstUse(rows, source)
			if next.Guidance != nil || next.RowReason(next.Engines[0]) != "" {
				t.Fatalf("stale reason after recheck: %+v", next)
			}
		}
	}
}

func TestFirstUseHostReasonPriority(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("unsupported installer platform")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	add := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0755); err != nil {
			t.Fatal(err)
		}
	}
	rows := []ProviderLimits{{Provider: "codex", Dispatch: true, State: LimitNotInstalled}}
	card := ProjectFirstUse(rows, setup.Check())
	if card.Guidance != nil || len(card.Engines) != 2 {
		t.Fatalf("no package manager: %+v", card)
	}
	for i, name := range []string{"Codex", "Git"} {
		if got := card.RowReason(card.Engines[i]); got != name+" was not found on PATH." {
			t.Fatalf("%s: %q", name, got)
		}
	}
	add("brew")
	add("xcode-select") // what brings Git on a Mac
	add("npm")
	add("node")
	for _, id := range []string{"git", "codex"} {
		card = ProjectFirstUse(rows, setup.Check())
		if g := card.Guidance; g == nil || g.Provider != id || g.CopyCommand == "" || g.Reason == "" {
			t.Fatalf("want %s guidance, got %+v", id, g)
		}
		for _, e := range card.Engines {
			if (card.RowReason(e) == "") != (e.Provider == id) {
				t.Fatalf("missing or duplicate reason for %s", e.Provider)
			}
		}
		add(id)
	}
	card = ProjectFirstUse(rows, setup.Check())
	if card.Guidance != nil || card.Engines[0].State != EngineUnknown || card.RowReason(card.Engines[0]) != "" {
		t.Fatalf("delayed missing row after recheck: %+v", card)
	}
}

// Each missing engine offers the provider table's own command or link, the
// text Home lists, whether or not the host could verify one.
func TestFirstUseRowInstall(t *testing.T) {
	for id, command := range map[string]bool{"claude": false, "codex": true, "agy": false, "opencode": false} {
		rows := []ProviderLimits{{Provider: id, Dispatch: true, State: LimitNotInstalled, Reason: "npm i -g private"}}
		card := ProjectFirstUse(rows, nil)
		if text, isCommand := card.RowInstall(card.Engines[0]); text != provider.Must(id).InstallHint || isCommand != command {
			t.Fatalf("%s: %q %v", id, text, isCommand)
		}
		rows[0].State = LimitUsable
		card = ProjectFirstUse(rows, nil)
		if text, _ := card.RowInstall(card.Engines[0]); text != "" {
			t.Fatalf("install text for a ready %s", id)
		}
	}
	rows := []ProviderLimits{{Provider: "codex", Dispatch: true, State: LimitNotInstalled}}
	card := ProjectFirstUse(rows, setupFixture{"codex", provider.Must("codex").InstallHint, true})
	if text, _ := card.RowInstall(card.Engines[0]); card.Guidance == nil || text != "" {
		t.Fatalf("command shown twice: %+v", card)
	}
}

// A quota or a running chat outlives the program it came from.
func TestFirstUseRemovedProgram(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	rows := []ProviderLimits{{Provider: "codex", Dispatch: true, State: LimitUsable}}
	gone := setup.Check()
	for _, row := range []ProviderLimits{
		{State: LimitUsable}, {State: LimitUsable, Stale: true}, {State: LimitUsable, Err: "timeout"}, {State: LimitOut},
	} {
		row.Provider, row.Dispatch = "codex", true
		if got := ProjectFirstUse([]ProviderLimits{row}, gone).Engines[0].State; got != EngineMissing {
			t.Errorf("%+v: %s", row, got)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "codex"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ProjectFirstUse(rows, setup.Check()).Engines[0].State; got != EngineReady {
		t.Fatalf("installed again: %s", got)
	}
}
