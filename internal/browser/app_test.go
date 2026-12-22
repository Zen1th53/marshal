package browser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

const testLink = "http://127.0.0.1:12345/?t=fixture-board-key#architecture"

// standIns points OpenApp at a temporary folder with no browser in it and
// records the links that fall back to a tab. No test here reaches a real
// browser.
func standIns(t *testing.T, system string) (dir string, tabs *[]string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in browsers are shell scripts")
	}
	oldPlatform, oldBrowsers, oldMac, oldTab, oldWait := platform, appBrowsers, macOpen, openInTab, openWait
	t.Cleanup(func() {
		platform, appBrowsers, macOpen, openInTab, openWait = oldPlatform, oldBrowsers, oldMac, oldTab, oldWait
	})
	dir, tabs = t.TempDir(), new([]string)
	moved := map[string][]string{}
	for name, paths := range oldBrowsers {
		for _, path := range paths {
			moved[name] = append(moved[name], filepath.Join(dir, path))
		}
	}
	platform, appBrowsers, macOpen = system, moved, filepath.Join(dir, "/usr/bin/open")
	openInTab = func(_ context.Context, link string) error { *tabs = append(*tabs, link); return nil }
	t.Setenv("MARSHAL_WEB_OPEN", "")
	t.Setenv("DISPLAY", ":0")
	return dir, tabs
}

// standIn writes a command that records its arguments, one per line, and then
// runs body.
func standIn(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$0.tmp\" && mv \"$0.tmp\" \"$0.args\"\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func received(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path + ".args")
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func TestOpenAppPrefersChromeThenEdgeBraveChromium(t *testing.T) {
	for system, paths := range map[string][]string{
		"darwin": {
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		},
		"linux": {"/usr/bin/google-chrome", "/usr/bin/microsoft-edge", "/usr/bin/brave-browser", "/usr/bin/chromium"},
	} {
		t.Run(system, func(t *testing.T) {
			dir, _ := standIns(t, system)
			for _, path := range paths {
				standIn(t, filepath.Join(dir, path), "")
			}
			// Remove the first choice each time; the next one takes over.
			for _, path := range paths {
				path = filepath.Join(dir, path)
				wantCommand, wantArgs := path, []string{"--app=" + testLink}
				if system == "darwin" {
					bundle, _, _ := strings.Cut(path, "/Contents/")
					wantCommand, wantArgs = macOpen, []string{"-n", "-a", bundle, "--args", "--app=" + testLink}
				}
				if command, args := appOpener(testLink); command != wantCommand || !reflect.DeepEqual(args, wantArgs) {
					t.Fatalf("got %q %q, want %q %q", command, args, wantCommand, wantArgs)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if command, _ := appOpener(testLink); command != "" {
				t.Fatalf("no browser left, got %q", command)
			}
		})
	}
}

func TestOpenAppPassesExactArguments(t *testing.T) {
	t.Run("linux", func(t *testing.T) {
		dir, tabs := standIns(t, "linux")
		chrome := filepath.Join(dir, "/usr/bin/google-chrome")
		standIn(t, chrome, "")
		if err := OpenApp(t.Context(), testLink); err != nil {
			t.Fatal(err)
		}
		if got := received(t, chrome); !reflect.DeepEqual(got, []string{"--app=" + testLink}) || len(*tabs) != 0 {
			t.Fatalf("arguments %q, tabs %q", got, *tabs)
		}
	})
	t.Run("darwin", func(t *testing.T) {
		dir, tabs := standIns(t, "darwin")
		chrome := filepath.Join(dir, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
		standIn(t, chrome, "")
		standIn(t, macOpen, "")
		if err := OpenApp(t.Context(), testLink); err != nil {
			t.Fatal(err)
		}
		want := []string{"-n", "-a", filepath.Join(dir, "/Applications/Google Chrome.app"), "--args", "--app=" + testLink}
		if got := received(t, macOpen); !reflect.DeepEqual(got, want) || received(t, chrome) != nil || len(*tabs) != 0 {
			t.Fatalf("arguments %q, tabs %q", got, *tabs)
		}
	})
}

func TestOpenAppFallsBackToOneTab(t *testing.T) {
	for name, arrange := range map[string]func(t *testing.T, chrome string){
		"no browser": func(*testing.T, string) {},
		"browser fails": func(t *testing.T, chrome string) {
			standIn(t, chrome, "exit 1")
		},
		"browser cannot start": func(t *testing.T, chrome string) {
			standIn(t, chrome, "")
			if err := os.WriteFile(chrome, []byte("#!/nonexistent/interpreter\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"not executable": func(t *testing.T, chrome string) {
			standIn(t, chrome, "")
			if err := os.Chmod(chrome, 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"no display": func(t *testing.T, chrome string) {
			standIn(t, chrome, "")
			t.Setenv("DISPLAY", "")
			t.Setenv("WAYLAND_DISPLAY", "")
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, tabs := standIns(t, "linux")
			arrange(t, filepath.Join(dir, "/usr/bin/google-chrome"))
			if err := OpenApp(t.Context(), testLink); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(*tabs, []string{testLink}) {
				t.Fatalf("tabs %q", *tabs)
			}
		})
	}
}

// A browser that keeps running is an opened window. A tab as well would spend
// the one-use link twice and sign the page out.
func TestOpenAppRunningBrowserGetsNoSecondTab(t *testing.T) {
	dir, tabs := standIns(t, "linux")
	openWait = 300 * time.Millisecond
	chrome := filepath.Join(dir, "/usr/bin/google-chrome")
	standIn(t, chrome, "exec sleep 2")
	if err := OpenApp(t.Context(), testLink); err != nil || len(*tabs) != 0 {
		t.Fatalf("error %v, tabs %q", err, *tabs)
	}
}

// Only a one-use Board link gets the window: links whose key stays valid must
// not sit in a browser's process arguments, and outside pages keep their
// address bar.
func TestOpenAppKeepsOtherLinksInATab(t *testing.T) {
	dir, tabs := standIns(t, "linux")
	chrome := filepath.Join(dir, "/usr/bin/google-chrome")
	standIn(t, chrome, "")
	links := []string{
		"http://127.0.0.1:12345/?token=fixture-review-key",
		"http://127.0.0.1:12345/?t=fixture-board-key#architecture/r=fixture-review-address",
		"http://127.0.0.1:12345/",
		"https://github.com/example/project/issues/new?t=x",
		"http://127.0.0.1@example.com/?t=x",
		"http://127.0.0.1.example.com/?t=x",
		"file:///tmp/page.html?t=x",
	}
	for _, link := range links {
		if err := OpenApp(t.Context(), link); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(*tabs, links) || received(t, chrome) != nil {
		t.Fatalf("tabs %q", *tabs)
	}
	for _, link := range []string{testLink, "http://localhost:1/?t=x", "http://[::1]:1/?t=x#work/1"} {
		if !boardLink(link) {
			t.Errorf("%q is a Board link", link)
		}
	}
}

func TestOpenAppOffSwitchOpensNothing(t *testing.T) {
	for _, system := range []string{"linux", "darwin"} {
		dir, tabs := standIns(t, system)
		chrome := filepath.Join(dir, "/usr/bin/google-chrome")
		standIn(t, chrome, "")
		standIn(t, filepath.Join(dir, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"), "")
		standIn(t, macOpen, "")
		t.Setenv("MARSHAL_WEB_OPEN", "0")
		for _, link := range []string{testLink, "http://127.0.0.1:1/?token=x"} {
			if err := OpenApp(t.Context(), link); !errors.Is(err, ErrKeptClosed) {
				t.Fatalf("%s: error %v", system, err)
			}
		}
		if len(*tabs) != 0 || received(t, chrome) != nil || received(t, macOpen) != nil {
			t.Fatalf("%s: something was opened", system)
		}
	}
}

// A browser is found where its package installs it, so a program planted on
// PATH never receives the one-use link.
func TestOpenAppIgnoresPATH(t *testing.T) {
	for system, paths := range appBrowsers {
		for _, path := range paths {
			if !strings.HasPrefix(path, "/") {
				t.Errorf("%s: %q is not absolute", system, path)
			}
		}
	}
	_, tabs := standIns(t, "linux")
	bin := t.TempDir()
	for _, name := range []string{"google-chrome", "google-chrome-stable", "microsoft-edge", "brave-browser", "chromium"} {
		standIn(t, filepath.Join(bin, name), "")
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if err := OpenApp(t.Context(), testLink); err != nil || !reflect.DeepEqual(*tabs, []string{testLink}) {
		t.Fatalf("error %v, tabs %q", err, *tabs)
	}
	if got, _ := filepath.Glob(filepath.Join(bin, "*.args")); len(got) != 0 {
		t.Fatalf("a planted browser was run: %q", got)
	}
}

func TestLaunchErrorsNameNoLink(t *testing.T) {
	dir, _ := standIns(t, "linux")
	failing := filepath.Join(dir, "failing")
	standIn(t, failing, "exit 3")
	for _, command := range []string{failing, filepath.Join(dir, "missing")} {
		err := launch(t.Context(), true, command, "--app="+testLink)
		if err == nil || strings.Contains(err.Error(), "fixture-board-key") {
			t.Fatalf("error %v", err)
		}
	}
}
