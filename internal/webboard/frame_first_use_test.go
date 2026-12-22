package webboard

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/board/vm"
)

// Inspect just the optional card. The existing limits section has its own
// contract for account details and diagnostics.
func firstUseJSON(t *testing.T, limits ...vm.ProviderLimits) string {
	t.Helper()
	body, err := encodeFrame(FromBoard(vm.Board{Limits: limits}))
	if err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Version int             `json:"v"`
		Card    json.RawMessage `json:"firstUse"`
	}
	if err := json.Unmarshal(body, &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Version != 1 {
		t.Fatalf("frame version %d", frame.Version)
	}
	return string(frame.Card)
}

func TestFrameFirstUseDispatch(t *testing.T) {
	if got := firstUseJSON(t); got != "" {
		t.Fatalf("empty board: %s", got)
	}
	other := vm.ProviderLimits{Provider: "codex", State: vm.LimitUsable}
	if got := firstUseJSON(t, other,
		vm.ProviderLimits{Provider: "antigravity", Dispatch: true, State: vm.LimitUsable},
		vm.ProviderLimits{Provider: "codex\nprivate", Dispatch: true, State: vm.LimitNotInstalled},
	); got != "" {
		t.Fatalf("no canonical dispatch rows: %s", got)
	}

	// The command is the provider table's own. Collector text supplies nothing.
	current := vm.ProviderLimits{
		Provider: "codex", Dispatch: true, State: vm.LimitNotInstalled,
		Account: "private", Email: "private", Label: "untrusted", Model: "/private/model",
		Reason: "npm i -g untrusted",
	}
	if got := firstUseJSON(t, other, current); got != `{"engines":[{"label":"Codex","state":"missing","reason":"Codex was not found on PATH.","install":"npm i -g @openai/codex"}]}` {
		t.Fatalf("without platform verification: %s", got)
	}
	current.Dispatch, other.Dispatch = false, true
	if got := firstUseJSON(t, other, current); got != `{"engines":[{"label":"Codex","state":"ready"}]}` {
		t.Fatalf("after dispatch change: %s", got)
	}
}

func TestFrameFirstUseUnknown(t *testing.T) {
	got := firstUseJSON(t,
		vm.ProviderLimits{Provider: "agy", Dispatch: true, State: vm.LimitUsable},
		vm.ProviderLimits{Provider: "claude", Dispatch: true, State: vm.LimitNotInstalled, Stale: true},
		vm.ProviderLimits{Provider: "agy", Dispatch: true, State: vm.LimitNotInstalled},
		vm.ProviderLimits{Provider: "opencode", Dispatch: true, State: "untrusted"},
		vm.ProviderLimits{Provider: "codex", Dispatch: true, State: vm.LimitUsable, Err: "/private/error"},
	)
	const want = `{"engines":[{"label":"Antigravity","state":"unknown"},{"label":"Claude","state":"missing","reason":"Claude was not found on PATH.","install":"curl -fsSL https://claude.ai/install.sh | bash"},{"label":"OpenCode (worker only)","state":"unknown"},{"label":"Codex","state":"unknown"}]}`
	if got != want {
		t.Fatalf("ambiguous or unreliable readiness: %s", got)
	}
}

type firstUseSetup struct{}

func (firstUseSetup) VerifiedInstallCommand(id string) (string, bool) {
	return provider.Must("codex").InstallHint, id == "codex"
}

func TestFrameFirstUseVerifiedCopy(t *testing.T) {
	rows := []vm.ProviderLimits{
		{Provider: "agy", Dispatch: true, State: vm.LimitNotInstalled},
		{Provider: "codex", Dispatch: true, State: vm.LimitNotInstalled, Reason: "untrusted"},
	}
	got, err := json.Marshal(firstUseFrame(rows, firstUseSetup{}))
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"engines":[{"label":"Antigravity","state":"missing","reason":"Antigravity (agy) isn't on PATH.","install":"https://antigravity.google"},{"label":"Codex","state":"missing"}],"guidance":{"label":"Codex","reason":"codex was not found on PATH.","copyCommand":"npm i -g @openai/codex"}}`
	if string(got) != want {
		t.Fatalf("verified guidance: %s", got)
	}

	// Quota age cannot invalidate confirmed absence or keep obsolete
	// installation guidance alive once a recheck finds the engine.
	rows[1].Stale = true
	got, err = json.Marshal(firstUseFrame(rows, firstUseSetup{}))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("verified guidance with stale quota: %s", got)
	}
	rows[1].Stale, rows[1].State = false, vm.LimitUsable
	got, err = json.Marshal(firstUseFrame(rows, firstUseSetup{}))
	if err != nil {
		t.Fatal(err)
	}
	const ready = `{"engines":[{"label":"Antigravity","state":"missing","reason":"Antigravity (agy) isn't on PATH.","install":"https://antigravity.google"},{"label":"Codex","state":"ready"}]}`
	if string(got) != ready {
		t.Fatalf("after recheck: %s", got)
	}
}

func TestFrameFirstUseMissingReasons(t *testing.T) {
	for _, tc := range []struct{ id, label, reason string }{
		{"claude", "Claude", "Claude was not found on PATH."},
		{"agy", "Antigravity", "Antigravity (agy) isn't on PATH."},
		{"opencode", "OpenCode (worker only)", "OpenCode was not found on PATH."},
	} {
		row := vm.ProviderLimits{Provider: tc.id, Dispatch: true, State: vm.LimitNotInstalled, Reason: "private"}
		var install bytes.Buffer
		enc := json.NewEncoder(&install)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(provider.Must(tc.id).InstallHint); err != nil {
			t.Fatal(err)
		}
		want := `{"engines":[{"label":"` + tc.label + `","state":"missing","reason":"` + tc.reason + `","install":` + strings.TrimSpace(install.String()) + `}]}`
		if got := firstUseJSON(t, row); got != want {
			t.Errorf("missing %s: %s", tc.id, got)
		}
		row.State, row.Stale = vm.LimitUsable, true
		if got := firstUseJSON(t, row); got != `{"engines":[{"label":"`+tc.label+`","state":"unknown"}]}` {
			t.Errorf("after recheck: %s", got)
		}
	}
}
