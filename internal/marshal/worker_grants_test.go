package marshal

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkerGrantsReadDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	specs := filepath.Join(home, "work", "specs")
	if err := os.MkdirAll(specs, 0700); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(specs)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{specs, "~/work/specs"} {
		got, err := WorkerGrants(input, true)
		if err != nil || len(got) != 1 || got[0] != want {
			t.Errorf("WorkerGrants(%q, true) = %q, %v, want [%q], nil", input, got, err, want)
		}
	}

	for _, tc := range []struct{ input, want string }{
		{"relative/dir", "worker-read-dirs: relative/dir is not a folder."},
		{home + "/nonexistent/../x", `worker-read-dirs: ~/nonexistent/../x must be a full path without "..".`},
		{"~/a..b", `worker-read-dirs: ~/a..b must be a full path without "..".`},
		{"~/.ssh", "worker-read-dirs: ~/.ssh holds credentials or Marshal's own state and cannot be granted to workers."},
	} {
		_, err := WorkerGrants(tc.input, true)
		if _, ok := err.(*WorkerReadDirError); !ok || err.Error() != tc.want {
			t.Errorf("WorkerGrants(%q, true) error = %T %v, want *WorkerReadDirError %q", tc.input, err, err, tc.want)
		}
	}
}

func TestWorkerGrantsNameTheRootCommand(t *testing.T) {
	for _, name := range []string{"sudo", "doas", "su", "pkexec", "run0"} {
		want := "worker-allow-commands cannot use " + name + ". Marshal never uses sudo; run that command yourself."
		for _, entry := range []string{name + " make", "/usr/bin/" + name} {
			if _, err := WorkerGrants("make, "+entry, false); err == nil || err.Error() != want {
				t.Errorf("%s: %v", entry, err)
			}
		}
	}
}
