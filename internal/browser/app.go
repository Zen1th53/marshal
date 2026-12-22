package browser

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ErrKeptClosed reports that MARSHAL_WEB_OPEN=0 kept the browser closed.
var ErrKeptClosed = errors.New("MARSHAL_WEB_OPEN=0 keeps the browser closed")

// appBrowsers are the browsers that can show a page as its own window, in the
// order they are tried: Chrome, Edge, Brave, Chromium. Each is named by the
// absolute path its package installs, never looked up on PATH, for the reason
// opener gives. Snap and flatpak browsers are left out: their sandbox keeps
// them from reading the launcher page, so they get a tab.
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
	// Where this exists, /usr/bin/chromium-browser is a script that starts it.
	snapChromium = "/snap/bin/chromium"
	openInTab    = Open
)

// OpenApp opens a one-use Web Board link in a window of its own, without tabs
// or an address bar, when Chrome, Edge, Brave or Chromium is installed.
// Without one, and for any other link, it opens a tab as Open does.
// MARSHAL_WEB_OPEN=0 opens neither.
func OpenApp(ctx context.Context, link string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(os.Getenv("MARSHAL_WEB_OPEN")) == "0" {
		return ErrKeptClosed
	}
	browser := appBrowser(link)
	if browser == "" {
		return openInTab(ctx, link)
	}
	page, err := writeLauncher(link)
	if err != nil {
		return openInTab(ctx, link)
	}
	time.AfterFunc(launcherLifetime, func() { ForgetLink(link) })
	// The link works once: a tab follows only a launch that failed, never one
	// that is merely slow.
	command, args := appCommand(browser, page)
	if err := launch(ctx, platform != "darwin", command, args...); err != nil {
		ForgetLink(link)
		return openInTab(ctx, link)
	}
	return nil
}

// appBrowser is the installed browser that can show link in an app window, or
// "" when a tab is the way.
func appBrowser(link string) string {
	if !boardLink(link) {
		return ""
	}
	if platform == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return ""
	}
	for _, path := range appBrowsers[platform] {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			continue
		}
		if filepath.Base(path) == "chromium-browser" {
			if _, err := os.Lstat(snapChromium); err == nil {
				continue
			}
		}
		return path
	}
	return ""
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
