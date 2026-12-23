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

const (
	testKey  = "fixture-board-key"
	testLink = "http://127.0.0.1:12345/?t=" + testKey + "#architecture"
)

// standIns points OpenApp at a temporary folder with no browser in it and
// records the links handed to the system's opener as they are. No test here reaches a real
// browser.
func standIns(t *testing.T, system string) (dir string, tabs *[]string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in browsers are shell scripts")
	}
	oldPlatform, oldBrowsers, oldMac, oldSnap, oldTab, oldWait := platform, appBrowsers, macOpen, snapBin, openInTab, openWait
	oldScript, oldSettings, oldLinux := osaScript, xdgSettings, linuxTabBrowsers
	oldRoot, oldPreferences := policyRoot, macPreferences
	t.Cleanup(func() {
		policyRoot, macPreferences = oldRoot, oldPreferences
		osaScript, xdgSettings, linuxTabBrowsers = oldScript, oldSettings, oldLinux
		platform, appBrowsers, macOpen, snapBin, openInTab, openWait = oldPlatform, oldBrowsers, oldMac, oldSnap, oldTab, oldWait
	})
	dir, tabs = t.TempDir(), new([]string)
	policyRoot, macPreferences = dir, filepath.Join(dir, oldPreferences)
	privateHome(t)
	snapBin = filepath.Join(dir, oldSnap)
	// Nothing is the default browser until a test names one.
	osaScript, xdgSettings = filepath.Join(dir, oldScript), []string{filepath.Join(dir, oldSettings[0])}
	linuxTabBrowsers = nil
	for _, path := range oldLinux {
		linuxTabBrowsers = append(linuxTabBrowsers, filepath.Join(dir, path))
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "home/share"))
	t.Setenv("XDG_DATA_DIRS", filepath.Join(dir, "local/share")+":"+filepath.Join(dir, "usr/share"))
	t.Setenv("WSL_DISTRO_NAME", "")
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

// privateHome gives the test its own cache folder and returns the folder the
// launcher pages go to, which does not exist yet.
func privateHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", "")
	dir, err := launcherDir()
	if err != nil || !strings.HasPrefix(dir, home) {
		t.Fatalf("launcher folder %q, error %v", dir, err)
	}
	return dir
}

func launcherFiles(t *testing.T) []string {
	t.Helper()
	dir, err := launcherDir()
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	return files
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
		"linux": {"/usr/bin/google-chrome", "/usr/bin/microsoft-edge", "/usr/bin/brave-browser", "/usr/bin/chromium", "/usr/bin/chromium-browser"},
	} {
		t.Run(system, func(t *testing.T) {
			dir, _ := standIns(t, system)
			for _, path := range paths {
				standIn(t, filepath.Join(dir, path), "")
			}
			// Remove the first choice each time; the next one takes over.
			for _, path := range paths {
				path = filepath.Join(dir, path)
				if got := appBrowser(testLink); got != path {
					t.Fatalf("got %q, want %q", got, path)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if got := appBrowser(testLink); got != "" {
				t.Fatalf("no browser left, got %q", got)
			}
		})
	}
}

// Every browser Marshal knows, on both systems, is really started here: it gets
// the exact arguments, the key is in none of them, and the page it is given
// leads to the link.
func TestOpenAppNeverPassesTheKeyAsAnArgument(t *testing.T) {
	for system, paths := range appBrowsers {
		for _, path := range paths {
			t.Run(system+path, func(t *testing.T) {
				dir, tabs := standIns(t, system)
				program, want := filepath.Join(dir, path), []string(nil)
				standIn(t, program, "")
				if system == "darwin" {
					bundle, _, _ := strings.Cut(program, "/Contents/")
					program, want = macOpen, []string{"-n", "-a", bundle, "--args"}
					standIn(t, macOpen, "")
				}
				folder, _ := launcherDir()
				page := filepath.Join(folder, "board.html")
				want = append(want, "--app="+fileURL(page))
				if err := OpenApp(t.Context(), testLink); err != nil {
					t.Fatal(err)
				}
				got := received(t, program)
				if !reflect.DeepEqual(got, want) || len(*tabs) != 0 {
					t.Fatalf("arguments %q, want %q, tabs %q", got, want, *tabs)
				}
				if all := strings.Join(got, " "); strings.Contains(all, testKey) || strings.Contains(all, "12345") {
					t.Fatalf("the link is in the arguments: %q", got)
				}
				if data, err := os.ReadFile(page); err != nil || string(data) != launcherPage(testLink) {
					t.Fatalf("page %q, error %v", data, err)
				}
			})
		}
	}
}

// A snap or flatpak browser cannot read the launcher page, so it is not used,
// not even through the script Ubuntu installs as chromium-browser.
func TestOpenAppLeavesSandboxedBrowsersToTheTab(t *testing.T) {
	for _, paths := range appBrowsers {
		for _, path := range paths {
			if strings.Contains(path, "/snap/") || strings.Contains(path, "/flatpak/") {
				t.Errorf("%q cannot read the launcher page", path)
			}
		}
	}
	dir, tabs := standIns(t, "linux")
	script := filepath.Join(dir, "/usr/bin/chromium-browser")
	standIn(t, script, "")
	standIn(t, filepath.Join(snapBin, "chromium"), "")
	if err := OpenApp(t.Context(), testLink); err != nil || !reflect.DeepEqual(*tabs, []string{testLink}) || received(t, script) != nil {
		t.Fatalf("error %v, tabs %q", err, *tabs)
	}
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
		"no private folder": func(t *testing.T, chrome string) {
			standIn(t, chrome, "")
			folder, _ := launcherDir()
			if err := os.MkdirAll(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(folder, 0o755); err != nil {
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
			if left := launcherFiles(t); len(left) != 0 {
				t.Fatalf("a launcher page stayed behind: %q", left)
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

// Only a one-use Board link gets the window: links whose key stays valid are
// never written to disk, and outside pages keep their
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
	if !reflect.DeepEqual(*tabs, links) || received(t, chrome) != nil || len(launcherFiles(t)) != 0 {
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

// A browser installed without an administrator is in the owner's own
// Applications folder. The one for everybody is still tried first.
func TestOpenAppFindsABrowserInTheOwnersApplications(t *testing.T) {
	dir, _ := standIns(t, "darwin")
	const chrome = "Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	own := filepath.Join(os.Getenv("HOME"), chrome)
	standIn(t, own, "")
	if got := appBrowser(testLink); got != own {
		t.Fatalf("got %q, want %q", got, own)
	}
	shared := filepath.Join(dir, chrome)
	standIn(t, shared, "")
	if got := appBrowser(testLink); got != shared {
		t.Fatalf("got %q, want %q", got, shared)
	}
	platform = "linux"
	if got := appBrowser(testLink); got != "" {
		t.Fatalf("Linux has no such folder, got %q", got)
	}
}

// A browser that may not open pages on disk would show an error in the window.
func TestOpenAppAvoidsABrowserThatMayNotOpenPages(t *testing.T) {
	const list = `<?xml version="1.0"?><plist version="1.0"><dict><key>URLBlocklist</key><array><string>file://*</string></array></dict></plist>`
	for name, c := range map[string]struct {
		system, browser, policy, text string
		blocked                       bool
	}{
		"Linux, pages":           {"linux", "/usr/bin/google-chrome", "etc/opt/chrome/policies/managed/a.json", `{"URLBlocklist":["example.com","file://*"]}`, true},
		"Linux, everything":      {"linux", "/usr/bin/chromium", "etc/chromium/policies/managed/a.json", `{"URLBlocklist":["*"],"URLAllowlist":["127.0.0.1"]}`, true},
		"Linux, pages allowed":   {"linux", "/usr/bin/chromium", "etc/chromium/policies/managed/a.json", `{"URLBlocklist":["*"],"URLAllowlist":["file:///*"]}`, false},
		"Linux, a site":          {"linux", "/usr/bin/google-chrome", "etc/opt/chrome/policies/managed/a.json", `{"URLBlocklist":["example.com"]}`, false},
		"Linux, another browser": {"linux", "/usr/bin/brave-browser", "etc/opt/chrome/policies/managed/a.json", `{"URLBlocklist":["file://*"]}`, false},
		"Linux, not readable":    {"linux", "/usr/bin/google-chrome", "etc/opt/chrome/policies/managed/a.json", `{"URLBlocklist":`, false},
		"macOS, pages":           {"darwin", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "Library/Managed Preferences/com.google.Chrome.plist", list, true},
		"macOS, one user":        {"darwin", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "Library/Managed Preferences/someone/com.google.Chrome.plist", list, true},
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := standIns(t, c.system)
			if _, err := os.Stat(macPropertyList); c.system == "darwin" && err != nil {
				t.Skip("no property lists here")
			}
			path := filepath.Join(dir, c.browser)
			standIn(t, path, "")
			if got := appBrowser(testLink); got != path {
				t.Fatalf("without a policy: %q", got)
			}
			policy := filepath.Join(dir, c.policy)
			if err := os.MkdirAll(filepath.Dir(policy), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(policy, []byte(c.text), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := appBrowser(testLink); (got == "") != c.blocked {
				t.Fatalf("blocked %v, got %q", c.blocked, got)
			}
		})
	}
}

func TestLaunchErrorsNameNoLink(t *testing.T) {
	dir, _ := standIns(t, "linux")
	failing := filepath.Join(dir, "failing")
	standIn(t, failing, "exit 3")
	for _, command := range []string{failing, filepath.Join(dir, "missing")} {
		err := launch(t.Context(), true, command, "--app="+testLink)
		if err == nil || strings.Contains(err.Error(), testKey) {
			t.Fatalf("error %v", err)
		}
	}
}
