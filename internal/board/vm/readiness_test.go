package vm

import (
	"reflect"
	"testing"

	"github.com/Zen1th53/marshal/internal/adapter/provider"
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
		{"agy", EngineUnknown}, {"opencode", EngineUnknown},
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
