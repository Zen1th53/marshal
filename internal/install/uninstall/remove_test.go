package uninstall

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestOtherProgramNameNeedsManualRemoval(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", home)
	path := filepath.Join(home, "marshal-darwin-arm64")
	history := filepath.Join(home, "reports-sent.jsonl")
	for _, file := range []string{path, history} {
		if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	original := launched
	t.Cleanup(func() { launched = original })
	launched = capture(path, nil)

	err := Remove(home)
	if err == nil || err.Error() != "Marshal did not install this program file. Delete it by hand." {
		t.Errorf("unexpected removal advice: %v", err)
	}
	for _, file := range []string{path, history} {
		if data, err := os.ReadFile(file); err != nil || string(data) != "keep" {
			t.Errorf("changed %s", file)
		}
	}
}

func TestRemovalCanResume(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	reports := filepath.Join(home, "reports")
	put := func(dir, name, text string) string {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	path := put(bin, "marshal", "program")
	old := put(bin, "marshal.20261220-010203", "program")
	other := put(bin, "marshal.20261220-010204", "user file")
	partial := put(bin, ".marshal-update-123", "partial")
	preserve := put(home, ".profile.marshal.backup", "preserve")
	shellStage := put(home, ".profile.marshal-path-new.ABC123", "partial")
	duplicate := filepath.Join(bin, "marshal.20261220-010205")
	if err := os.Link(path, duplicate); err != nil {
		t.Fatal(err)
	}
	log := put(reports, "reports-sent.jsonl", "history")
	trace := put(reports, "crash-1.trace", "panic")
	draft := put(reports, "report-20261220-010203-1.new", "partial")
	link := filepath.Join(reports, "crash-2.trace")
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	block := "\n# Added by the Marshal installer\n"
	start := put(home, ".profile", "before"+block+"export PATH=\""+bin+":$PATH\"\nafter")
	fish := put(filepath.Join(home, ".config/fish/conf.d"), "marshal.fish", block+"fish_add_path \""+bin+"\"\n")
	run := func() error {
		return capture(path, nil).remove(home, home, reports, func(path string) bool { data, _ := os.ReadFile(path); return string(data) == "program" })
	}
	f, err := os.Open(trace)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX) != nil {
		t.Fatal("cannot lock trace")
	}
	if err := run(); err == nil || !strings.Contains(err.Error(), "sessions") {
		t.Fatal(err)
	}
	f.Close()
	in := capture(path, nil)
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if err := in.remove(home, home, reports, nil); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{path, old, partial, log, trace, draft, fish, shellStage, duplicate} {
		if _, err := os.Lstat(file); !os.IsNotExist(err) {
			t.Error("left", file)
		}
	}
	for file, want := range map[string]string{preserve: "preserve", other: "user file", link: "user file", start: "beforeafter"} {
		if data, err := os.ReadFile(file); err != nil || string(data) != want {
			t.Error("changed", file)
		}
	}
	put(bin, "marshal", "replacement")
	if err := in.remove(home, home, reports, func(string) bool { return true }); err == nil {
		t.Fatal("removed new installation")
	}
}
