package browser

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// ErrKeptClosed reports that MARSHAL_WEB_OPEN=0 kept the browser closed.
var ErrKeptClosed = errors.New("MARSHAL_WEB_OPEN=0 keeps the browser closed")

// appBrowsers are the browsers that can show a page as its own window, in the
// order they are tried: Chrome, Edge, Brave, Chromium. Each is named by the
// absolute path its package installs, never looked up on PATH, for the reason
// opener gives. Snap and flatpak browsers are left out: their sandbox keeps
// them from reading the launcher page, so they get a tab with the link.
var appBrowsers = map[string][]string{
	"darwin": {
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
	},
	"linux": {
		"/usr/bin/google-chrome-stable",
		"/usr/bin/google-chrome",
		"/opt/google/chrome/google-chrome",
		"/usr/bin/microsoft-edge-stable",
		"/usr/bin/microsoft-edge",
		"/opt/microsoft/msedge/microsoft-edge",
		"/usr/bin/brave-browser-stable",
		"/usr/bin/brave-browser",
		"/usr/bin/brave",
		"/opt/brave.com/brave/brave-browser",
		"/usr/bin/chromium",
		"/usr/bin/chromium-browser",
	},
}

// Tests replace these, so none of them starts a real browser.
var (
	platform = runtime.GOOS
	macOpen  = "/usr/bin/open"
	// Where chromium is in here, /usr/bin/chromium-browser is a script that
	// starts it; the same goes for firefox.
	snapBin = "/snap/bin"
	// openInTab passes the link itself to the system's opener.
	openInTab = Open
)

// OpenApp opens a one-use Web Board link in a window of its own, without tabs
// or an address bar, when Chrome, Edge, Brave or Chromium is installed, and
// otherwise in a tab of the default browser. Either is given the launcher page,
// not the link. Where neither can read that page, and for any other link, it
// opens a tab as Open does. MARSHAL_WEB_OPEN=0 opens nothing.
func OpenApp(ctx context.Context, link string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if keptClosed() {
		return ErrKeptClosed
	}
	if browser := appBrowser(link); browser != "" && openPage(ctx, link, browser, appCommand) {
		return nil
	}
	if browser := tabBrowser(ctx, link); browser != "" && openPage(ctx, link, browser, tabCommand) {
		return nil
	}
	return openInTab(ctx, link)
}

// openPage starts browser on link's launcher page. False means that nothing
// was opened and no page is left: the link works once, so another way to open
// it follows only a launch that failed, never one that is merely slow.
func openPage(ctx context.Context, link, browser string, command func(browser, page string) (string, []string)) bool {
	page, err := writeLauncher(link)
	if err != nil {
		return false
	}
	time.AfterFunc(launcherLifetime, func() { ForgetLink(link) })
	program, args := command(browser, page)
	if err := launch(ctx, platform != "darwin", program, args...); err != nil {
		ForgetLink(link)
		return false
	}
	return true
}

func keptClosed() bool { return strings.TrimSpace(os.Getenv("MARSHAL_WEB_OPEN")) == "0" }

func noDisplay() bool {
	return platform == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == ""
}

// appBrowser is the installed browser that can show link in an app window, or
// "" when a tab is the way.
func appBrowser(link string) string {
	if !boardLink(link) || noDisplay() {
		return ""
	}
	for _, path := range installedAt(appBrowsers[platform]) {
		if !executable(path) || filepath.Base(path) == "chromium-browser" && startsSnap(path) || pagesBlocked(path) {
			continue
		}
		return path
	}
	return ""
}

// installedAt is paths and, on macOS, the same applications in the owner's own
// Applications folder, where a browser installed without an administrator is.
func installedAt(paths []string) []string {
	home, err := os.UserHomeDir()
	if platform != "darwin" || err != nil {
		return paths
	}
	all := slices.Clone(paths)
	for _, path := range paths {
		if _, app, ok := strings.Cut(path, "/Applications/"); ok {
			all = append(all, filepath.Join(home, "Applications", app))
		}
	}
	return all
}

// appCommand opens the launcher page at page in an app window of browser. It
// is given the page's path only, never the link.
func appCommand(browser, page string) (string, []string) {
	app := "--app=" + fileURL(page)
	if platform == "darwin" {
		// open starts the browser outside this terminal. -n hands the
		// arguments over even when the browser is already running; that
		// running browser then shows the window.
		bundle, _, _ := strings.Cut(browser, "/Contents/")
		return macOpen, []string{"-n", "-a", bundle, "--args", app}
	}
	return browser, []string{app}
}

// boardLink reports whether link is a one-use link to the Web Board on this
// machine. Only such a link may lie in the launcher page for a moment: a key
// that stays valid (an architecture review's ?token=, or one handed to the
// Board in #architecture/r=) is never written to disk and keeps its tab. So
// does an outside page, whose address bar says where it is.
func boardLink(link string) bool {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "http" || u.User != nil {
		return false
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
	default:
		return false
	}
	q := u.Query()
	return q.Get("t") != "" && len(q) == 1 && !strings.Contains(u.Fragment, "r=")
}
