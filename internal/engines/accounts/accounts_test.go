package accounts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestList(t *testing.T) {
	home := t.TempDir()
	for _, folder := range []string{".codex/sessions", ".codex-2/sessions", ".codex-someone@example.org/sessions", ".codex-empty", ".codexlike/sessions"} {
		if err := os.MkdirAll(filepath.Join(home, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(home, ".codex-2"), filepath.Join(home, ".codex-same")); err != nil {
		t.Fatal(err)
	}
	names := func(env ...string) (out string) {
		ids := map[string]bool{}
		for _, a := range List(append(env, "HOME="+home)) {
			if out += a.Name + " "; a.Usual {
				out += "(usual) "
			}
			if ids[a.ID] || a.ID == "" {
				t.Errorf("the ID %q is not its own", a.ID)
			}
			ids[a.ID] = true
		}
		return out
	}
	if got := names(); got != "~/.codex (usual) ~/.codex-2 ~/.codex-som…@example.org " {
		t.Error(got)
	}
	if got := names("CODEX_HOME=" + filepath.Join(home, ".codex-2")); got != "~/.codex-2 (usual) ~/.codex ~/.codex-som…@example.org " {
		t.Error(got)
	}
}

// A folder is found by the name that an earlier Marshal had for it, but never guessed.
func TestEarlier(t *testing.T) {
	home := t.TempDir()
	add := func(folder string) {
		if err := os.MkdirAll(filepath.Join(home, folder, "sessions"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	add(".codex")
	add(".codex-2")
	add(".codex-someone@example.org")
	env := []string{"HOME=" + home}
	all := List(env)
	for name, want := range map[string]string{"~/.codex": all[0].ID, "~/.codex-2": all[1].ID, "~/.codex-…": all[2].ID, "~/.codex-3": "", "": ""} {
		if got := Earlier(env, name); got != want {
			t.Errorf("%q is %q instead of %q", name, got, want)
		}
	}
	add(".codex-other@example.org")
	if got := Earlier(env, "~/.codex-…"); got != "" {
		t.Errorf("one of two was taken: %q", got)
	}
}

func TestMasked(t *testing.T) {
	for text, want := range map[string]string{"someone@example.org": "som…@example.org", "abc@example.org": "a…@example.org", "a@example.org": "…@example.org", "ChatGPT Plus": "ChatGPT Plus"} {
		if got := Masked(text); got != want {
			t.Errorf("%q became %q", text, got)
		}
	}
}
