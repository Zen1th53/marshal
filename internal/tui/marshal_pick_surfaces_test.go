package tui

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/startup"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
)

// onlyPickerStubs makes exactly names the installed coding CLIs.
func onlyPickerStubs(t *testing.T, names ...string) {
	t.Helper()
	t.Setenv("PATH", "")
	installPickerStubs(t, names...)
	t.Setenv("PATH", strings.TrimSuffix(os.Getenv("PATH"), string(os.PathListSeparator)))
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
}

// servedWorkspace is the workspace behind the Web Board of `marshal serve`,
// which has no terminal.
func servedWorkspace(t *testing.T) *Workspace {
	t.Helper()
	repo := testgit.New(t)
	if _, err := app.Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.OpenWithOptions(t.Context(), repo.Path(), app.Options{RequireLifecycleOwner: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	host, err := app.NewExecutionHost(runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	board, err := StartHostBoard(t.Context(), runtime, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { board.Close() })
	return board.workspace
}

// The terminal and the served Web Board name the same automatic Marshal for the
// same installed CLIs, and none of them names one that is not installed.
func TestAutomaticMarshalIsTheSameOnEverySurface(t *testing.T) {
	for _, tc := range []struct {
		installed     []string
		want, blocker string
	}{
		{[]string{"claude", "codex", "agy", "opencode"}, "claude", ""},
		{[]string{"codex", "agy"}, "codex", ""},
		{[]string{"agy", "opencode"}, "agy", ""},
		{[]string{"opencode"}, "", marshal.OpenCodeOnlyBlocker},
		{nil, "", marshal.NoProviderBlocker},
	} {
		t.Run("installed "+strings.Join(tc.installed, "+"), func(t *testing.T) {
			_, terminal, _ := acceptanceWorkspace(t)
			surfaces := map[string]*Workspace{"terminal": terminal, "serve and Web": servedWorkspace(t)}
			onlyPickerStubs(t, tc.installed...)
			for name, w := range surfaces {
				root := w.providerRoot()
				if pick := app.PickMarshal(t.Context(), root, nil); pick.Provider != tc.want || pick.Blocker != tc.blocker {
					t.Fatalf("%s: rule says %+v", name, pick)
				}
				got, note := w.chooseMarshalProvider(t.Context())
				if got != tc.want || tc.blocker != "" && note != tc.blocker {
					t.Errorf("%s: Marshal %q, %q", name, got, note)
				}
				if saved := project.SavedPlanner(root); saved != tc.want {
					t.Errorf("%s: saved %q", name, saved)
				}
			}
		})
	}
}

// The launch check and Manual planning rank providers by readiness first; the
// order they fall back to must stay the order of the automatic pick.
func TestLaunchRankFollowsTheMarshalPickOrder(t *testing.T) {
	if rank, order := plannerRank(app.PlannerProviders()), app.MarshalPickOrder(); !slices.Equal(rank, order) {
		t.Fatalf("launch rank %v, automatic pick %v", rank, order)
	}
}

// A project from an earlier release keeps its saved Marshal when a CLI that
// comes first in the automatic order is installed.
func TestSavedMarshalSurvivesTheAutomaticPick(t *testing.T) {
	_, w, _ := acceptanceWorkspace(t)
	onlyPickerStubs(t, "claude", "codex")
	root := w.providerRoot()
	if err := saveDefaultProvider(root, "codex"); err != nil {
		t.Fatal(err)
	}
	if got, note := w.chooseMarshalProvider(t.Context()); got != "codex" || note != "Marshal model: the default provider." {
		t.Fatalf("Marshal %q, %q", got, note)
	}
	if loadDefaultProvider(root) != "codex" || project.SavedPlanner(root) != "codex" {
		t.Fatal("the saved choice changed")
	}
}

// Opening the chat with a saved Marshal and no CLI at all says what to install,
// not that the saved one is missing.
func TestOpenChatWithoutAnyCLINamesTheSetupStep(t *testing.T) {
	_, w, _ := acceptanceWorkspace(t)
	onlyPickerStubs(t)
	if err := saveDefaultProvider(w.providerRoot(), "codex"); err != nil {
		t.Fatal(err)
	}
	w.openChatFromBoard(t.Context())
	w.mu.RLock()
	got, isError := w.state.LastOutput, w.state.LastOutputIsError
	w.mu.RUnlock()
	if want := startup.NoProviderBlockerFor(marshal.NoProviderBlocker, startup.NoProviderAfterBoard); got != want || !isError {
		t.Fatalf("answer %q, error %v", got, isError)
	}
}

// The automatic pick outside the launch check skips a provider that is out of
// limit, as the launch check does, and still names the first installed one
// when none is ready.
func TestAutomaticMarshalSkipsAProviderOutOfLimit(t *testing.T) {
	onlyPickerStubs(t, "claude", "codex")
	reset := time.Now().Add(3 * time.Hour)
	for _, tc := range []struct {
		claude, codex float64
		want          string
	}{{50, 94, "claude"}, {0, 94, "codex"}, {0, 0, "claude"}} {
		w := pickerWorkspace(t, quotaLeft("claude", tc.claude, reset), quotaLeft("codex", tc.codex, reset))
		if got, note := w.chooseMarshalProvider(t.Context()); got != tc.want || project.SavedPlanner(w.providerRoot()) != tc.want {
			t.Errorf("claude %v%%, codex %v%%: Marshal %q (%s), want %q", tc.claude, tc.codex, got, note, tc.want)
		}
	}
}
