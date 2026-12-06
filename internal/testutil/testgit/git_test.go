package testgit

import "testing"

// The fixture writes its settings straight into .git/config; Git must read
// them back exactly as `git config` would have stored them.
func TestNewConfiguresIdentityAndMaintenance(t *testing.T) {
	repo := New(t)
	for key, want := range map[string]string{
		"gc.auto":          "0",
		"gc.autoDetach":    "false",
		"maintenance.auto": "false",
		"user.name":        "MARSHAL Test",
		"user.email":       "marshal-test@example.invalid",
	} {
		if got := run(t, repo.Path(), "git", "config", "--local", "--get", key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if got := run(t, repo.Path(), "git", "symbolic-ref", "--short", "HEAD"); got != "main" {
		t.Errorf("branch = %q, want main", got)
	}
	if got := run(t, repo.Path(), "git", "log", "--format=%an <%ae> %s"); got != "MARSHAL Test <marshal-test@example.invalid> initial" {
		t.Errorf("initial commit = %q", got)
	}
}
