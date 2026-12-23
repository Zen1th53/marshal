package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// syntheticCLIs makes exactly names the installed coding CLIs. Each one fails
// the test when it is run: a pick only looks the files up.
func syntheticCLIs(t *testing.T, names ...string) {
	t.Helper()
	bin, ran := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n: > '"+ran+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	t.Cleanup(func() {
		if _, err := os.Stat(ran); err == nil {
			t.Error("the pick started a provider")
		}
	})
}

// savedChoices is a project whose state directory holds files.
func savedChoices(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, value := range files {
		path := statepath.Path(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestMarshalPickForEveryInstalledSet(t *testing.T) {
	order := []string{"claude", "codex", "agy"}
	if got := MarshalPickOrder(); !slices.Equal(got, order) {
		t.Fatalf("order %v", got)
	}
	all := append(slices.Clone(order), "opencode")
	for set := range 1 << len(all) {
		var installed []string
		for i, name := range all {
			if set&(1<<i) != 0 {
				installed = append(installed, name)
			}
		}
		t.Run("installed "+strings.Join(installed, "+"), func(t *testing.T) {
			syntheticCLIs(t, installed...)
			want := MarshalPick{}
			for _, name := range order {
				if slices.Contains(installed, name) {
					want.Provider = name
					break
				}
			}
			switch {
			case want.Provider != "":
			case len(installed) == 0:
				want.Blocker = marshal.NoProviderBlocker
			default:
				want.Blocker = marshal.OpenCodeOnlyBlocker
			}
			root := savedChoices(t, nil)
			for _, got := range []MarshalPick{PickInstalledMarshal(t.Context()), PickMarshal(t.Context(), root), PickMarshal(t.Context(), "")} {
				if got != want || got.SetupNeeded() != (want.Blocker != "") {
					t.Fatalf("pick %+v, want %+v", got, want)
				}
			}
			if left, err := os.ReadDir(root); err != nil || len(left) != 0 {
				t.Fatalf("the pick wrote %v, %v", left, err)
			}
		})
	}
}

// A project that already has a choice keeps it, whatever is installed now.
func TestMarshalPickKeepsSavedChoices(t *testing.T) {
	for _, tc := range []struct {
		name      string
		files     map[string]string
		installed []string
		want      MarshalPick
	}{
		{"0.9.2 project", map[string]string{"default-provider": "codex\n"}, []string{"claude", "codex"}, MarshalPick{Provider: "codex", Saved: true}},
		{"1.0 project", map[string]string{"marshal-provider": "agy\n", "default-provider": "agy\n"}, []string{"claude", "agy"}, MarshalPick{Provider: "agy", Saved: true}},
		{"1.0 project with a plain OpenCode default", map[string]string{"marshal-provider": "codex\n", "default-provider": "opencode\n"}, []string{"claude", "codex", "opencode"}, MarshalPick{Provider: "codex", Saved: true}},
		{"saved CLI is missing", map[string]string{"marshal-provider": "codex\n"}, []string{"claude"}, MarshalPick{Provider: "codex", Saved: true}},
		{"old OpenCode Marshal", map[string]string{"default-provider": "opencode\n"}, []string{"codex", "opencode"}, MarshalPick{Provider: "codex"}},
		{"old OpenCode Marshal alone", map[string]string{"default-provider": "opencode\n"}, []string{"opencode"}, MarshalPick{Blocker: marshal.OpenCodeOnlyBlocker}},
		{"unknown saved name", map[string]string{"default-provider": "synthetic\n"}, nil, MarshalPick{Blocker: marshal.NoProviderBlocker}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			syntheticCLIs(t, tc.installed...)
			root := savedChoices(t, tc.files)
			if got := PickMarshal(t.Context(), root); got != tc.want {
				t.Fatalf("pick %+v, want %+v", got, tc.want)
			}
			for name, value := range tc.files {
				if data, err := os.ReadFile(statepath.Path(root, name)); err != nil || string(data) != value {
					t.Fatalf("%s is now %q, %v", name, data, err)
				}
			}
		})
	}
}

// Work that was cancelled names no provider, so nobody starts or saves one.
func TestMarshalPickAfterCancel(t *testing.T) {
	syntheticCLIs(t, "claude")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := PickInstalledMarshal(ctx); !got.SetupNeeded() {
		t.Fatalf("pick %+v", got)
	}
}

// With a readiness check the only ready CLI is taken, and the owner chooses in
// every other case; a saved choice is never changed.
func TestMarshalPickPrefersAReadyProvider(t *testing.T) {
	syntheticCLIs(t, "claude", "codex", "agy")
	ready := func(names ...string) func(string) bool {
		return func(p string) bool { return slices.Contains(names, p) }
	}
	root := savedChoices(t, nil)
	for _, tc := range []struct {
		name    string
		canPlan func(string) bool
		want    string
	}{
		{"one is ready", ready("codex"), "codex"},
		{"no check", nil, "claude"},
	} {
		if got := PickReadyMarshal(t.Context(), root, tc.canPlan); got != (MarshalPick{Provider: tc.want}) {
			t.Errorf("%s: pick %+v, want %s", tc.name, got, tc.want)
		}
	}
	for ids, canPlan := range map[string]func(string) bool{"codex|agy": ready("agy", "codex"), "claude|codex|agy": ready()} {
		if got := PickReadyMarshal(t.Context(), root, canPlan); got.Provider != "" || !strings.Contains(got.Blocker, "Choose your engine in the Console ("+strings.ReplaceAll(ids, "|", ", ")+")") {
			t.Errorf("the owner's choice of %s: pick %+v", ids, got)
		}
	}
	saved := savedChoices(t, map[string]string{"marshal-provider": "claude\n"})
	if got := PickReadyMarshal(t.Context(), saved, ready("codex")); got != (MarshalPick{Provider: "claude", Saved: true}) {
		t.Errorf("saved: pick %+v", got)
	}
	syntheticCLIs(t, "codex")
	asked := false
	if got := PickReadyMarshal(t.Context(), root, func(string) bool { asked = true; return false }); !got.SetupNeeded() || !asked {
		t.Errorf("only one installed: pick %+v, asked %v", got, asked)
	}
}

// The first architecture is drafted by the provider that would be the Marshal.
func TestArchitectureDrafterFollowsTheSharedOrder(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	t.Setenv("PATH", t.TempDir())
	_, err := h.runtime.ArchitectureDrafter(t.Context())
	if err == nil {
		t.Fatal("a drafter without any CLI")
	}
	text := strings.ToLower(err.Error())
	if claude, codex := strings.Index(text, "claude"), strings.Index(text, "codex"); claude < 0 || codex < claude {
		t.Fatalf("order of the tries: %v", err)
	}
}
