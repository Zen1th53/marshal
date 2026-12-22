package browser

import (
	"context"
	"errors"
	"net/url"
	"os"
	"runtime"
	"strings"
)

// ErrKeptClosed reports that MARSHAL_WEB_OPEN=0 kept the browser closed.
var ErrKeptClosed = errors.New("MARSHAL_WEB_OPEN=0 keeps the browser closed")

// appBrowsers are the browsers that can show a page as its own window, in the
// order they are tried: Chrome, Edge, Brave, Chromium. Each is named by the
// absolute path its package installs, never looked up on PATH, for the reason
// opener gives.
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
		"/var/lib/flatpak/exports/bin/com.google.Chrome",
		"/usr/bin/microsoft-edge-stable",
		"/usr/bin/microsoft-edge",
		"/opt/microsoft/msedge/microsoft-edge",
		"/var/lib/flatpak/exports/bin/com.microsoft.Edge",
		"/usr/bin/brave-browser-stable",
		"/usr/bin/brave-browser",
		"/usr/bin/brave",
		"/opt/brave.com/brave/brave-browser",
		"/snap/bin/brave",
		"/var/lib/flatpak/exports/bin/com.brave.Browser",
		"/usr/bin/chromium",
		"/snap/bin/chromium",
		"/usr/bin/chromium-browser",
		"/var/lib/flatpak/exports/bin/org.chromium.Chromium",
	},
}

// Tests replace these, so none of them starts a real browser.
var (
	platform  = runtime.GOOS
	macOpen   = "/usr/bin/open"
	openInTab = Open
)

// OpenApp opens a one-use Web Board link in a window of its own, without tabs
// or an address bar, when Chrome, Edge, Brave or Chromium is installed.
// Without one, and for any other link, it opens a tab as Open does. MARSHAL_WEB_OPEN=0 opens neither.
func OpenApp(ctx context.Context, link string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(os.Getenv("MARSHAL_WEB_OPEN")) == "0" {
		return ErrKeptClosed
	}
	command, args := appOpener(link)
	if command == "" {
		return openInTab(ctx, link)
	}
	// The link works once: a tab follows only a launch that failed, never one
	// that is merely slow.
	if err := launch(ctx, platform != "darwin", command, args...); err != nil {
		return openInTab(ctx, link)
	}
	return nil
}

// appOpener is the command that opens link in an app window, or "" when a tab
// is the way.
func appOpener(link string) (string, []string) {
	if !boardLink(link) {
		return "", nil
	}
	if platform == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return "", nil
	}
	for _, path := range appBrowsers[platform] {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			continue
		}
		if platform == "darwin" {
			// open starts the browser outside this terminal. -n hands the
			// arguments over even when the browser is already running; that
			// running browser then shows the window.
			bundle, _, _ := strings.Cut(path, "/Contents/")
			return macOpen, []string{"-n", "-a", bundle, "--args", "--app=" + link}
		}
		return path, []string{"--app=" + link}
	}
	return "", nil
}

// boardLink reports whether link is a one-use link to the Web Board on this
// machine. A browser started for an app window can keep the link in its process
// arguments, which other users of this machine may read, for as long as it
// runs. That is acceptable only for a key spent when the page loads: a page
// whose key stays valid (an architecture review's ?token=, or one handed to the
// Board in #architecture/r=) keeps its tab. So does an outside page, whose
// address bar says where it is.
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
