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
	// The installer writes the folder without links into the start file.
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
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

// installed makes a home with a program, a kept older program, two reports and
// a start file with the installer's line.
func installed(t *testing.T) (home, bin string, remove func() error) {
	t.Helper()
	// The installer writes the folder without links into the start file.
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin = filepath.Join(home, "bin")
	put(t, filepath.Join(bin, "marshal"), "program")
	put(t, filepath.Join(bin, "marshal.20261220-010203"), "program")
	put(t, filepath.Join(home, "reports", "crash-1.trace"), "panic")
	put(t, filepath.Join(home, "reports", "reports-sent.jsonl"), "history")
	put(t, filepath.Join(home, ".profile"), "before\n"+block(bin))
	program := func(path string) bool { data, _ := os.ReadFile(path); return string(data) == "program" }
	return home, bin, func() error {
		return capture(filepath.Join(bin, "marshal"), nil).remove(home, home, filepath.Join(home, "reports"), program)
	}
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func block(bin string) string {
	return "\n# Added by the Marshal installer\nexport PATH=\"" + bin + ":$PATH\"\n"
}

// contents reads every file below a folder.
func contents(t *testing.T, folder string) map[string]string {
	t.Helper()
	all := map[string]string{}
	err := filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		all[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestRefusedRemovalChangesNothing(t *testing.T) {
	for name, hinder := range map[string]func(t *testing.T, home, bin string){
		"a report is in use": func(t *testing.T, home, _ string) { hold(t, filepath.Join(home, "reports", "reports-sent.jsonl")) },
		"a kept program is in use": func(t *testing.T, _, bin string) {
			hold(t, filepath.Join(bin, "marshal.20261220-010203"))
		},
		"the program folder cannot be changed": func(t *testing.T, _, bin string) { lockFolder(t, bin) },
		"a start file cannot be written": func(t *testing.T, home, bin string) {
			fish := filepath.Join(home, ".config/fish/conf.d")
			put(t, filepath.Join(fish, "marshal.fish"), "\n# Added by the Marshal installer\nfish_add_path \""+bin+"\"\n")
			lockFolder(t, fish)
		},
	} {
		t.Run(name, func(t *testing.T) {
			home, bin, remove := installed(t)
			hinder(t, home, bin)
			before := contents(t, home)
			if err := remove(); err == nil {
				t.Fatal("removal was not refused")
			}
			after := contents(t, home)
			for path, text := range before {
				if now, there := after[path]; !there || now != text {
					t.Errorf("%s was changed by a refused removal", strings.TrimPrefix(path, home))
				}
			}
			if len(after) != len(before) {
				t.Errorf("%d files became %d", len(before), len(after))
			}
		})
	}
}

// hold locks a file the way another open Marshal does.
func hold(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
}

// lockFolder lets nobody make or remove files in a folder until the test ends.
func lockFolder(t *testing.T, folder string) {
	t.Helper()
	if err := os.Chmod(folder, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(folder, 0700) })
	if f, err := os.CreateTemp(folder, "x"); err == nil {
		f.Close()
		t.Skip("this user may write everywhere")
	}
}

// Start files kept elsewhere behind a link, and very long ones.
func TestUnusualStartFilesDoNotStopRemoval(t *testing.T) {
	for name, c := range map[string]struct {
		make func(t *testing.T, start, kept, bin string)
		want string // what the start file says after the removal
	}{
		"a link": {func(t *testing.T, start, kept, _ string) {
			put(t, kept, "mine\n")
			link(t, kept, start)
		}, "mine\n"},
		"a link to a file with the line of the installer": {func(t *testing.T, start, kept, bin string) {
			put(t, kept, "mine\n"+block(bin))
			link(t, kept, start)
		}, "mine\n"},
		"a link to a file with nothing else": {func(t *testing.T, start, kept, bin string) {
			put(t, kept, block(bin))
			link(t, kept, start)
		}, ""},
		"a link to nothing":         {func(t *testing.T, start, kept, _ string) { link(t, kept, start) }, ""},
		"a link to an empty device": {func(t *testing.T, start, _, _ string) { link(t, os.DevNull, start) }, ""},
		"a pipe": {func(t *testing.T, start, _, _ string) {
			if err := syscall.Mkfifo(start, 0600); err != nil {
				t.Fatal(err)
			}
		}, ""},
		"a file over 4 MB": {func(t *testing.T, start, _, bin string) {
			put(t, start, strings.Repeat("# line\n", 1<<20)+block(bin))
		}, strings.Repeat("# line\n", 1<<20)},
	} {
		t.Run(name, func(t *testing.T) {
			home, bin, remove := installed(t)
			start, kept := filepath.Join(home, ".zshrc"), filepath.Join(home, "dotfiles", "zshrc")
			c.make(t, start, kept, bin)
			before, err := os.Lstat(start)
			if err != nil {
				t.Fatal(err)
			}
			if err := remove(); err != nil {
				t.Fatal(err)
			}
			if after, err := os.Lstat(start); err != nil || after.Mode().Type() != before.Mode().Type() {
				t.Fatalf("the start file was replaced: %v", err)
			}
			if before.Mode().Type() == os.ModeNamedPipe || name == "a link to nothing" {
				return
			}
			if data, err := os.ReadFile(start); err != nil || string(data) != c.want {
				t.Errorf("the start file has %d bytes, want %d: %v", len(data), len(c.want), err)
			}
		})
	}
}

func link(t *testing.T, to, path string) {
	t.Helper()
	if err := os.Symlink(to, path); err != nil {
		t.Fatal(err)
	}
}

// On macOS a program started through a link is told the path of the link.
func TestRemovalWhenStartedThroughALink(t *testing.T) {
	home, bin, _ := installed(t)
	path := filepath.Join(home, "elsewhere", "marshal")
	put(t, filepath.Join(home, "elsewhere", "other"), "other")
	link(t, filepath.Join(bin, "marshal"), path)
	err := capture(path, nil).remove(home, home, filepath.Join(home, "reports"), func(path string) bool {
		data, _ := os.ReadFile(path)
		return string(data) == "program"
	})
	if err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(bin); err != nil || len(entries) != 0 {
		t.Errorf("left in the program folder: %v, %v", entries, err)
	}
	if data, err := os.ReadFile(filepath.Join(home, ".profile")); err != nil || string(data) != "before\n" {
		t.Errorf("the start file says %q, %v", data, err)
	}
}
