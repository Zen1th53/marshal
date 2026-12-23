package browser

import (
	"errors"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A browser that Marshal starts keeps its arguments in its process title, which
// other users of this machine can read. The one-use link is therefore written
// into a page only the owner can read, whose sole content is a redirect to the
// link, and the browser is given the page's path.

// launcherPages are the names a launcher page can have. An open takes the first
// free one, so two opens never share a page, and the few fixed names keep the
// browser's history and saved window positions from growing with every open.
var launcherPages = []string{"board.html", "board-2.html", "board-3.html", "board-4.html"}

// launcherLifetime is how long a page waits for a browser that never loads it:
// as long as its link works, since a browser that first asks which profile to
// use, or shows its first-run questions, loads it only after the answer. The
// Board removes the page earlier, when its link is redeemed. Tests shorten it.
var launcherLifetime = 5 * time.Minute

const maxLauncherBytes = 16 << 10

var errNoLauncher = errors.New("no private place for the Web Board launcher page")

// launcherDir is a folder of its own, so its privacy does not depend on the
// other files Marshal caches.
func launcherDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", errNoLauncher
	}
	return filepath.Join(base, "marshal", "board-launch"), nil
}

// launcherRefresh is the page's redirect to link.
func launcherRefresh(link string) string {
	return `<meta http-equiv="refresh" content="0;url=` + html.EscapeString(link) + `">`
}

func launcherPage(link string) string {
	return `<!doctype html><html lang="en"><head><meta charset="utf-8">` +
		`<meta name="referrer" content="no-referrer"><title>Marshal</title>` +
		launcherRefresh(link) + "</head></html>\n"
}

// launcherHolds reports whether page redirects to link, whatever the link's
// #fragment.
func launcherHolds(page, link string) bool {
	link, _, _ = strings.Cut(link, "#")
	start := strings.TrimSuffix(launcherRefresh(link), `">`)
	return strings.Contains(page, start+`"`) || strings.Contains(page, start+"#")
}

func fileURL(path string) string {
	return (&url.URL{Scheme: "file", Path: path}).String()
}

// ForgetLink removes the launcher page of link, if there is one. The Board
// calls it once the link is redeemed or can no longer be used, also for a page
// another Marshal process wrote.
func ForgetLink(link string) {
	removeLaunchers(func(page string, _ time.Duration) bool { return launcherHolds(page, link) })
}

// ForgetBoard removes every launcher page to the Board at base, such as
// http://127.0.0.1:PORT/, which has stopped.
func ForgetBoard(base string) {
	start := strings.TrimSuffix(launcherRefresh(base), `">`)
	removeLaunchers(func(page string, _ time.Duration) bool { return strings.Contains(page, start) })
}

// SweepLaunchers removes pages left behind by a Marshal that ended before it
// could. A younger page may belong to an open in progress and stays.
func SweepLaunchers() { removeLaunchers(olderThan(launcherLifetime)) }

// SweepLaunchersLater does so once a page written about now is due. The Board
// calls it for each link it issues: marshal board --open ends right after
// handing the link over, before its own timer.
func SweepLaunchersLater() {
	due := olderThan(launcherLifetime)
	time.AfterFunc(launcherLifetime+launcherLifetime/4, func() { removeLaunchers(due) })
}

func olderThan(limit time.Duration) func(page string, age time.Duration) bool {
	return func(_ string, age time.Duration) bool { return age > limit }
}
