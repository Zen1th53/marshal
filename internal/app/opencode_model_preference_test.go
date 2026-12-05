package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

// TestOpenCodeModelChoiceIsDurable: OpenCode reports no current model, so the
// owner's choice (/model select opencode) is saved as the project's OpenCode
// model preference, checked against `opencode models`. The harness check
// probes it ahead of MARSHAL_OPENCODE_MODEL, and the model a launch runs is
// the choice, else the variable, else the last checked model.
func TestOpenCodeModelChoiceIsDurable(t *testing.T) {
	if !slices.Contains(ModelPreferenceAdapters, "opencode") {
		t.Fatal("opencode takes no model preference")
	}
	bin := t.TempDir()
	stub := "#!/bin/sh\nif [ \"$1\" = models ]; then printf 'opencode/alpha-free\\nopencode/beta\\n'; exit 0; fi\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MARSHAL_OPENCODE_MODEL", "opencode/from-env")

	repo := runtimeRepo(t)
	if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	r, err := Open(t.Context(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	if got := r.OpenCodeModel(t.Context()); got != "opencode/from-env" {
		t.Fatalf("no choice saved: launch model %q, want the variable", got)
	}
	if _, err := r.SetOpenCodeModelPreference(t.Context(), "opencode/not-offered", 0); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("a model OpenCode does not offer was saved: %v", err)
	}
	if _, err := r.SetOpenCodeModelPreference(t.Context(), "--model", 0); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("a flag was saved as a model: %v", err)
	}
	preference, err := r.SetOpenCodeModelPreference(t.Context(), "opencode/alpha-free", 0)
	if err != nil || preference.Model != "opencode/alpha-free" || preference.Revision != 1 {
		t.Fatalf("choice not saved: %+v %v", preference, err)
	}
	if revision, current, err := r.ModelPreferenceRevision(t.Context(), "opencode"); err != nil || revision != 1 || current != "opencode/alpha-free" {
		t.Fatalf("revision: %d %q %v", revision, current, err)
	}
	if got := r.OpenCodeModel(t.Context()); got != "opencode/alpha-free" {
		t.Fatalf("launch model %q, want the saved choice", got)
	}
	if got, err := r.harnessProbeModel(t.Context(), "opencode", ""); err != nil || got != "opencode/alpha-free" {
		t.Fatalf("the check would probe %q (%v), want the saved choice", got, err)
	}
	if got, err := r.harnessProbeModel(t.Context(), "opencode", "opencode/beta"); err != nil || got != "opencode/beta" {
		t.Fatalf("an explicit model was overridden: %q %v", got, err)
	}
}
