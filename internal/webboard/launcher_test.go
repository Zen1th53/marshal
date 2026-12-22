//go:build unix

package webboard

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// launcherFolder is the private folder of a fresh home where an app window's
// launcher pages go.
func launcherFolder(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", "")
	cache := ".cache"
	if runtime.GOOS == "darwin" {
		cache = "Library/Caches"
	}
	dir := filepath.Join(home, cache, "marshal", "board-launch")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// leaveLauncher is the page another Marshal process wrote to open link.
func leaveLauncher(t *testing.T, dir, name, link string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	page := `<meta http-equiv="refresh" content="0;url=` + link + `">`
	if err := os.WriteFile(path, []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func launcherStays(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// The launcher page's redirect reaches the Board as a cross-site navigation. It
// opens the page as a pasted link does, and redeeming the link removes the
// launcher page, and only that one.
func TestRedeemedLinkRemovesItsLauncherPage(t *testing.T) {
	dir := launcherFolder(t)
	s := startTest(t, nil)
	link, err := s.Link()
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Link()
	if err != nil {
		t.Fatal(err)
	}
	mine := leaveLauncher(t, dir, "board.html", link+"#architecture")
	theirs := leaveLauncher(t, dir, "board-2.html", other)
	q, err := http.NewRequest(http.MethodGet, link, nil)
	if err != nil {
		t.Fatal(err)
	}
	q.Header.Set("Sec-Fetch-Site", "cross-site")
	q.Header.Set("Sec-Fetch-Mode", "navigate")
	q.Header.Set("Sec-Fetch-Dest", "document")
	r, err := noRedirect.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK || !launcherStays(mine) {
		t.Fatalf("page load: %d, launcher stays %v", r.StatusCode, launcherStays(mine))
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	if r := spend(t, s, u.Query().Get("t")); r.StatusCode != http.StatusOK {
		t.Fatalf("session: %d", r.StatusCode)
	}
	for end := time.Now().Add(5 * time.Second); launcherStays(mine); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the redeemed link's launcher page stayed")
		}
	}
	if !launcherStays(theirs) {
		t.Fatal("another link's launcher page was removed")
	}
}

func TestBoardStartAndStopCleanLauncherPages(t *testing.T) {
	dir := launcherFolder(t)
	elsewhere := "http://127.0.0.1:1/?t=another-project"
	leftover := leaveLauncher(t, dir, "board.html", elsewhere)
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(leftover, old, old); err != nil {
		t.Fatal(err)
	}
	theirs := leaveLauncher(t, dir, "board-2.html", elsewhere)
	s := startTest(t, nil)
	if launcherStays(leftover) || !launcherStays(theirs) {
		t.Fatalf("after start: leftover %v, another project's open %v", launcherStays(leftover), launcherStays(theirs))
	}
	link, err := s.Link()
	if err != nil || !strings.HasPrefix(link, "http://"+s.Addr()+"/?t=") {
		t.Fatalf("link error %v", err)
	}
	mine := leaveLauncher(t, dir, "board.html", link)
	s.Close()
	if launcherStays(mine) || !launcherStays(theirs) {
		t.Fatalf("after stop: own page %v, another project's open %v", launcherStays(mine), launcherStays(theirs))
	}
}
