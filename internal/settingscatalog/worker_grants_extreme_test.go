//go:build !governed

package settingscatalog

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestWorkerGrantValidation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{"project/.marshal", "shared specs", ".ssh", ".codex-other", ".codex", ".gemini", ".claude", ".config/opencode", ".local/share/opencode"} {
		if err := os.MkdirAll(filepath.Join(home, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	s := marshal.DefaultSettings()
	for _, dir := range []string{"/", "~", home, filepath.Dir(home), "~/.ssh", "~/.codex", "~/.codex-other", "~/.gemini", "~/.claude", "~/.config", "~/.local/share", "~/project", "~/project/.marshal", "~/missing", "relative"} {
		if _, err := Apply(s, WorkerDirsKey, dir); err == nil {
			t.Errorf("accepted %q", dir)
		}
	}
	for _, raw := range []string{"~/shared specs,", "~/shared specs,,~/shared specs"} {
		if _, err := Apply(s, WorkerDirsKey, raw); err == nil || err.Error() != "worker-read-dirs: empty entry. Give each folder as its own entry, separated by commas." {
			t.Errorf("%q: %v", raw, err)
		}
	}
	for _, cmd := range []string{"npm test && rm -rf x", "sh", "bash", "zsh", "rm", "sudo", "doas", "/usr/bin/sudo", "node,,php", "php,", "x;y", "x&", "x|y", "x<", "x>", "x\x60", "x$(", "x*", "x?", "x\ny", "\n", "r''m", "/bin/bash -c"} {
		if _, err := Apply(s, WorkerCommandsKey, cmd); err == nil {
			t.Errorf("accepted %q", cmd)
		}
	}
	for key, value := range map[string]string{WorkerDirsKey: filepath.Join(home, "shared specs"), WorkerCommandsKey: "php, node, npx"} {
		next, err := Apply(s, key, value)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := Get(next, key); got != marshal.DisplayWorkerGrant(value) || !OwnerOnlyKey(key) {
			t.Fatal(got)
		}
		for _, empty := range []string{"", `""`} {
			cleared, err := Apply(next, key, empty)
			if got, _ := Get(cleared, key); err != nil || got != "" {
				t.Fatalf("clear %s: %q %v", key, got, err)
			}
		}
	}
}
