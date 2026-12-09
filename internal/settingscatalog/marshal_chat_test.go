package settingscatalog

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

// The Marshal's own model and effort are catalogue settings: listed, set,
// reset to the provider's default, and bound to the provider they were
// chosen for.
func TestMarshalChatSettingsAreInTheCatalogue(t *testing.T) {
	for _, key := range []string{MarshalModelKey, MarshalEffortKey} {
		d, err := Find(key)
		if err != nil {
			t.Fatalf("%s is not in the catalogue: %v", key, err)
		}
		if d.LockReason != "" || d.Scope != "project" || d.Applies != "next Marshal chat start" {
			t.Fatalf("%s descriptor = %+v", key, d)
		}
		if got := Effective(marshal.DefaultSettings(), key); got != "provider default" {
			t.Fatalf("%s with no choice shows %q", key, got)
		}
	}
	s := marshal.DefaultSettings()
	s.BindMarshalChatChoice("claude")
	s, err := Apply(s, MarshalModelKey, "opus")
	if err != nil {
		t.Fatal(err)
	}
	if s, err = Apply(s, MarshalEffortKey, "high"); err != nil {
		t.Fatal(err)
	}
	if m, e := s.MarshalChatChoice("claude"); m != "opus" || e != "high" {
		t.Fatalf("claude choice = %q %q", m, e)
	}
	// A choice made for one provider is no choice for another.
	if m, e := s.MarshalChatChoice("codex"); m != "" || e != "" {
		t.Fatalf("codex read claude's choice: %q %q", m, e)
	}
	if Effective(s, MarshalModelKey) != "opus" || Effective(s, MarshalEffortKey) != "high" {
		t.Fatalf("effective = %q %q", Effective(s, MarshalModelKey), Effective(s, MarshalEffortKey))
	}
	// A value a CLI would read as a flag is refused and changes nothing.
	for _, bad := range []string{"--dangerously-skip-permissions", "opus high", "-m"} {
		next, err := Apply(s, MarshalModelKey, bad)
		if err == nil || !strings.Contains(err.Error(), MarshalModelKey) {
			t.Fatalf("%q accepted: %v", bad, err)
		}
		if next.MarshalModel != "opus" {
			t.Fatalf("refused value %q changed the model to %q", bad, next.MarshalModel)
		}
	}
	// default returns to the provider's own.
	if s, err = Apply(s, MarshalModelKey, "default"); err != nil || s.MarshalModel != "" {
		t.Fatalf("default left %q: %v", s.MarshalModel, err)
	}
	// Binding another provider drops what was chosen for the first.
	s.BindMarshalChatChoice("codex")
	if s.MarshalEffort != "" || s.MarshalModelProvider != "codex" {
		t.Fatalf("rebinding kept %+v", s)
	}
}
