package browser

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// defaultBrowser makes the stand-in system name what as its default browser.
// On Linux entry is the Exec line of its desktop entry in folder.
func defaultBrowser(t *testing.T, name, folder, exec string) {
	t.Helper()
	if platform == "darwin" {
		standIn(t, osaScript, "printf '%s\\n' '"+name+"' '"+exec+"'")
		return
	}
	standIn(t, xdgSettings[0], "echo '"+name+"'")
	writeEntry(t, folder, name, "[Desktop Action new]\nExec=/other/program %u\n[Desktop Entry]\nName=Fixture\nExec="+exec+"\n[Desktop Action old]\nExec=/other/program %u\n")
}

func writeEntry(t *testing.T, folder, name, entry string) {
	t.Helper()
	path := filepath.Join(folder, "applications", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(entry), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Every way OpenApp can open the Board. Every program is a stand-in that is
// really started and records what it was given.
func TestEveryOpenerPathKeepsTheKeyOutOfItsArguments(t *testing.T) {
	const safari, firefoxApp = "/Applications/Safari.app", "/Applications/Firefox.app"
	for _, c := range []struct {
		name, system string
		arrange      func(t *testing.T, dir string)
		program      string // given the launcher page; "" is the opener with the link
		args         []string
		off          bool
	}{
		{name: "macOS, app window", system: "darwin", program: "/usr/bin/open",
			args: []string{"-n", "-a", "DIR/Applications/Google Chrome.app", "--args", "--app=PAGE"},
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(dir, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"), "")
				defaultBrowser(t, "com.apple.Safari", "", safari)
			}},
		{name: "macOS, tab in Safari", system: "darwin", program: "/usr/bin/open", args: []string{"-a", safari, "PAGE"},
			arrange: func(t *testing.T, _ string) { defaultBrowser(t, "com.apple.Safari", "", safari) }},
		{name: "macOS, tab in Firefox", system: "darwin", program: "/usr/bin/open", args: []string{"-a", firefoxApp, "PAGE"},
			arrange: func(t *testing.T, _ string) { defaultBrowser(t, "org.mozilla.firefox", "", firefoxApp) }},
		{name: "macOS, another program takes web links", system: "darwin",
			arrange: func(t *testing.T, _ string) { defaultBrowser(t, "com.example.picker", "", "/Applications/Picker.app") }},
		{name: "macOS, no answer", system: "darwin",
			arrange: func(t *testing.T, _ string) { standIn(t, osaScript, "exit 1") }},
		{name: "Linux, app window", system: "linux", program: "/usr/bin/google-chrome", args: []string{"--app=PAGE"},
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(dir, "/usr/bin/google-chrome"), "")
				standIn(t, filepath.Join(dir, "/usr/bin/firefox"), "")
				defaultBrowser(t, "firefox.desktop", filepath.Join(dir, "usr/share"), filepath.Join(dir, "/usr/bin/firefox")+" %u")
			}},
		{name: "Linux, app window fails", system: "linux", program: "/usr/bin/firefox", args: []string{"PAGE"},
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(dir, "/usr/bin/google-chrome"), "exit 1")
				standIn(t, filepath.Join(dir, "/usr/bin/firefox"), "")
				defaultBrowser(t, "firefox.desktop", filepath.Join(dir, "usr/share"), filepath.Join(dir, "/usr/bin/firefox")+" %u")
			}},
		{name: "Linux, tab in Firefox", system: "linux", program: "/usr/lib/firefox/firefox", args: []string{"PAGE"},
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(dir, "/usr/lib/firefox/firefox"), "")
				defaultBrowser(t, "firefox.desktop", filepath.Join(dir, "usr/share"), filepath.Join(dir, "/usr/lib/firefox/firefox")+" %U")
			}},
		{name: "Linux, tab in Firefox by its bare name", system: "linux", program: "/usr/bin/firefox", args: []string{"PAGE"},
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(dir, "/usr/bin/firefox"), "")
				t.Setenv("PATH", filepath.Join(dir, "/usr/bin")+":"+os.Getenv("PATH"))
				defaultBrowser(t, "org.mozilla.firefox.desktop", filepath.Join(dir, "usr/share"), "firefox %u")
			}},
		{name: "Linux, a planted program comes first on PATH", system: "linux",
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(dir, "/usr/bin/firefox"), "")
				standIn(t, filepath.Join(dir, "/planted/firefox"), "")
				t.Setenv("PATH", filepath.Join(dir, "/planted")+":"+filepath.Join(dir, "/usr/bin")+":"+os.Getenv("PATH"))
				defaultBrowser(t, "firefox.desktop", filepath.Join(dir, "usr/share"), "firefox %u")
			}},
		{name: "Linux, snap", system: "linux",
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(snapBin, "firefox"), "")
				defaultBrowser(t, "firefox_firefox.desktop", filepath.Join(dir, "usr/share"), filepath.Join(snapBin, "firefox")+" %u")
			}},
		{name: "Linux, a script that starts the snap", system: "linux",
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(snapBin, "firefox"), "")
				standIn(t, filepath.Join(dir, "/usr/bin/firefox"), "")
				defaultBrowser(t, "firefox.desktop", filepath.Join(dir, "usr/share"), filepath.Join(dir, "/usr/bin/firefox")+" %u")
			}},
		{name: "Linux, flatpak", system: "linux",
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(dir, "/usr/bin/firefox"), "")
				defaultBrowser(t, "org.mozilla.firefox.desktop", filepath.Join(dir, "usr/share"), "/usr/bin/flatpak run --file-forwarding org.mozilla.firefox @@u %u @@")
			}},
		{name: "Linux, the owner's own entry comes first", system: "linux",
			arrange: func(t *testing.T, dir string) {
				firefox := filepath.Join(dir, "/usr/bin/firefox")
				standIn(t, firefox, "")
				defaultBrowser(t, "firefox.desktop", filepath.Join(dir, "usr/share"), firefox+" %u")
				writeEntry(t, filepath.Join(dir, "home/share"), "firefox.desktop", "[Desktop Entry]\nExec="+firefox+" -P work %u\n")
			}},
		{name: "Linux, unknown browser", system: "linux",
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(dir, "/usr/bin/other"), "")
				defaultBrowser(t, "other.desktop", filepath.Join(dir, "usr/share"), filepath.Join(dir, "/usr/bin/other")+" %u")
			}},
		{name: "Linux, no such entry", system: "linux",
			arrange: func(t *testing.T, _ string) { standIn(t, xdgSettings[0], "echo missing.desktop") }},
		{name: "Linux, Windows browser under WSL", system: "linux",
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(dir, "/usr/bin/firefox"), "")
				defaultBrowser(t, "firefox.desktop", filepath.Join(dir, "usr/share"), filepath.Join(dir, "/usr/bin/firefox")+" %u")
				t.Setenv("WSL_DISTRO_NAME", "fixture")
			}},
		{name: "Linux, browser fails", system: "linux",
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(dir, "/usr/bin/firefox"), "exit 1")
				defaultBrowser(t, "firefox.desktop", filepath.Join(dir, "usr/share"), filepath.Join(dir, "/usr/bin/firefox")+" %u")
			}},
		{name: "Linux, no private folder", system: "linux",
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(dir, "/usr/bin/firefox"), "")
				defaultBrowser(t, "firefox.desktop", filepath.Join(dir, "usr/share"), filepath.Join(dir, "/usr/bin/firefox")+" %u")
				folder, _ := launcherDir()
				if err := os.MkdirAll(folder, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(folder, 0o755); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "macOS, MARSHAL_WEB_OPEN=0", system: "darwin", off: true,
			arrange: func(t *testing.T, _ string) { defaultBrowser(t, "com.apple.Safari", "", safari) }},
		{name: "Linux, MARSHAL_WEB_OPEN=0", system: "linux", off: true,
			arrange: func(t *testing.T, dir string) {
				standIn(t, filepath.Join(dir, "/usr/bin/firefox"), "")
				defaultBrowser(t, "firefox.desktop", filepath.Join(dir, "usr/share"), filepath.Join(dir, "/usr/bin/firefox")+" %u")
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, direct := standIns(t, c.system)
			standIn(t, macOpen, "")
			c.arrange(t, dir)
			folder, _ := launcherDir()
			page := filepath.Join(folder, "board.html")

			if c.off {
				t.Setenv("MARSHAL_WEB_OPEN", "0")
				note := LinkNote(t.Context(), testLink)
				if err := OpenApp(t.Context(), testLink); !errors.Is(err, ErrKeptClosed) || note != "" {
					t.Fatalf("error %v, note %q", err, note)
				}
				if got := calls(t, dir); len(got) != 0 || len(*direct) != 0 {
					t.Fatalf("something was started: %q, %q", got, *direct)
				}
				return
			}
			if err := OpenApp(t.Context(), testLink); err != nil {
				t.Fatal(err)
			}
			for path, args := range calls(t, dir) {
				if all := strings.Join(args, " "); strings.Contains(all, testKey) || strings.Contains(all, "12345") {
					t.Errorf("%s was given the link: %q", path, args)
				}
			}
			if c.program == "" {
				if !reflect.DeepEqual(*direct, []string{testLink}) || len(launcherFiles(t)) != 0 {
					t.Fatalf("opener got %q, pages %q", *direct, launcherFiles(t))
				}
				return
			}
			var want []string
			for _, arg := range c.args {
				want = append(want, strings.NewReplacer("PAGE", fileURL(page), "DIR", dir).Replace(arg))
			}
			if got := received(t, filepath.Join(dir, c.program)); !slices.Equal(got, want) || len(*direct) != 0 {
				t.Fatalf("arguments %q, want %q, opener got %q", got, want, *direct)
			}
			if data, err := os.ReadFile(page); err != nil || string(data) != launcherPage(testLink) {
				t.Fatalf("page %q, error %v", data, err)
			}
			if note := LinkNote(t.Context(), testLink); note != "" {
				t.Fatalf("note %q", note)
			}
		})
	}
}

// calls are the arguments of every stand-in that was started in dir.
func calls(t *testing.T, dir string) map[string][]string {
	t.Helper()
	got := map[string][]string{}
	err := filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
		if program, ok := strings.CutSuffix(path, ".args"); ok {
			got[program] = received(t, program)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// The note is there exactly when opening the Board hands over the link, and
// asking for it opens nothing and writes no page.
func TestLinkNoteOnlyWhereTheLinkIsShown(t *testing.T) {
	dir, direct := standIns(t, "linux")
	if note := LinkNote(t.Context(), testLink); note == "" || strings.Contains(note, "\n") || strings.Contains(note, testKey) {
		t.Fatalf("no known browser: note %q", note)
	}
	for _, link := range []string{"http://127.0.0.1:1/?token=x", "https://example.com/"} {
		if note := LinkNote(t.Context(), link); note != "" {
			t.Errorf("%s: note %q", link, note)
		}
	}
	firefox := filepath.Join(dir, "/usr/bin/firefox")
	standIn(t, firefox, "")
	defaultBrowser(t, "firefox.desktop", filepath.Join(dir, "usr/share"), firefox+" %u")
	if note := LinkNote(t.Context(), testLink); note != "" {
		t.Fatalf("Firefox reads the page: note %q", note)
	}
	if received(t, firefox) != nil || len(*direct) != 0 || len(launcherFiles(t)) != 0 {
		t.Fatal("the note opened something")
	}
	folder, _ := launcherDir()
	if err := os.Chmod(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if note := LinkNote(t.Context(), testLink); note == "" {
		t.Fatal("no private folder: no note")
	}
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	if note := LinkNote(t.Context(), testLink); note != "" {
		t.Fatalf("no display: note %q", note)
	}
	platform = "windows"
	if note := LinkNote(t.Context(), testLink); note != "" {
		t.Fatalf("Windows: note %q", note)
	}
}
