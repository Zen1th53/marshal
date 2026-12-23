//go:build unix

package browser

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func mustWrite(t *testing.T, link string) string {
	t.Helper()
	page, err := writeLauncher(link)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestLauncherPageIsPrivate(t *testing.T) {
	dir := privateHome(t)
	page := mustWrite(t, testLink)
	for path, want := range map[string]os.FileMode{dir: os.ModeDir | 0o700, page: 0o600} {
		if info, err := os.Lstat(path); err != nil || info.Mode() != want {
			t.Errorf("%s: %v, error %v, want %v", path, info.Mode(), err, want)
		}
	}
	if filepath.Dir(page) != dir || strings.Contains(page, testKey) {
		t.Errorf("page at %q", page)
	}
}

// The link cannot end the redirect early or add anything to the page.
func TestLauncherPageEscapesTheLink(t *testing.T) {
	page := launcherPage(`http://127.0.0.1:1/?t=a"><script>&b`)
	if strings.Contains(page, "<script>") || !strings.Contains(page, `url=http://127.0.0.1:1/?t=a&#34;&gt;&lt;script&gt;&amp;b"`) {
		t.Fatalf("page %q", page)
	}
	if got := fileURL("/a folder/50%#?.html"); got != "file:///a%20folder/50%25%23%3F.html" {
		t.Fatalf("file link %q", got)
	}
}

func TestLauncherRefusesAnUnsafeFolder(t *testing.T) {
	for name, arrange := range map[string]func(t *testing.T, dir string){
		"readable by others": func(t *testing.T, dir string) {
			chmod(t, dir, 0o750)
		},
		"a symlink": func(t *testing.T, dir string) {
			moved := filepath.Join(t.TempDir(), "elsewhere")
			if err := os.Rename(dir, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, dir); err != nil {
				t.Fatal(err)
			}
		},
		"others can replace it": func(t *testing.T, dir string) {
			chmod(t, filepath.Dir(dir), 0o777)
		},
		"others can replace its parent": func(t *testing.T, dir string) {
			chmod(t, filepath.Dir(filepath.Dir(dir)), 0o770)
		},
		"a file": func(t *testing.T, dir string) {
			if err := os.Remove(dir); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dir, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := privateHome(t)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			arrange(t, dir)
			if page, err := writeLauncher(testLink); err == nil {
				t.Fatalf("wrote %q", page)
			}
			if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
				t.Fatalf("left %q", files)
			}
		})
	}
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// A symlink planted under a page's name is never written or read through.
func TestLauncherDoesNotFollowASymlink(t *testing.T) {
	dir := privateHome(t)
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, launcherPages[0])); err != nil {
		t.Fatal(err)
	}
	page := mustWrite(t, testLink)
	if info, err := os.Lstat(page); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("%v, error %v", info, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "untouched" {
		t.Fatalf("target %q, error %v", data, err)
	}
}

// Two opens at once never share a page: that would spend one link twice.
func TestLaunchersAtOnceHaveTheirOwnPages(t *testing.T) {
	privateHome(t)
	var pages []string
	link := func(i int) string { return "http://127.0.0.1:1/?t=key" + string(rune('a'+i)) }
	for i := range launcherPages {
		page := mustWrite(t, link(i))
		if slices.Contains(pages, page) {
			t.Fatalf("%q used twice", page)
		}
		pages = append(pages, page)
	}
	if page, err := writeLauncher(link(9)); err == nil {
		t.Fatalf("one page too many: %q", page)
	}
	ForgetLink(link(1) + "#work/T1")
	for i, page := range pages {
		if exists(page) != (i != 1) {
			t.Errorf("page %d: exists %v", i, exists(page))
		}
	}
	if page := mustWrite(t, link(9)); page != pages[1] {
		t.Fatalf("the free page is %q, got %q", pages[1], page)
	}
}

func TestForgetLinkMatchesTheWholeLink(t *testing.T) {
	privateHome(t)
	page := mustWrite(t, testLink)
	for _, other := range []string{
		"http://127.0.0.1:12345/?t=fixture-board", "http://127.0.0.1:12345/?t=" + testKey + "x",
		"http://127.0.0.1:1234/?t=" + testKey, "http://127.0.0.1:12345/?t=",
	} {
		if ForgetLink(other); !exists(page) {
			t.Fatalf("%q removed another link's page", other)
		}
	}
	if ForgetBoard("http://127.0.0.1:1234/"); !exists(page) {
		t.Fatal("another Board's stop removed the page")
	}
	// The Board knows the link without its #fragment.
	if ForgetLink("http://127.0.0.1:12345/?t=" + testKey); exists(page) {
		t.Fatal("the redeemed link's page stayed")
	}
	page = mustWrite(t, testLink)
	if ForgetBoard("http://127.0.0.1:12345/"); exists(page) {
		t.Fatal("the stopped Board's page stayed")
	}
}

func TestLeftoverLauncherIsSweptAndAFreshOneStays(t *testing.T) {
	dir := privateHome(t)
	SweepLaunchers()
	ForgetLink(testLink)
	if exists(dir) || exists(filepath.Dir(dir)) {
		t.Fatal("the sweep created its folder")
	}
	age := func(page string) {
		t.Helper()
		old := time.Now().Add(-launcherLifetime - time.Second)
		if err := os.Chtimes(page, old, old); err != nil {
			t.Fatal(err)
		}
	}
	old, fresh := mustWrite(t, testLink), mustWrite(t, "http://127.0.0.1:1/?t=other")
	age(old)
	if SweepLaunchers(); exists(old) || !exists(fresh) {
		t.Fatalf("old stays: %v, fresh stays: %v", exists(old), exists(fresh))
	}
	// The next open sweeps too.
	age(fresh)
	if mustWrite(t, testLink); exists(fresh) {
		t.Fatal("the next open left the leftover")
	}
}

// A page nobody loads goes after its lifetime, by the opener's own timer or,
// when that process has ended, by the Board's.
func TestLauncherIsRemovedAfterItsLifetime(t *testing.T) {
	old := launcherLifetime
	t.Cleanup(func() { launcherLifetime = old })
	gone := func(what string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); len(launcherFiles(t)) != 0; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: the page stayed", what)
			}
		}
	}
	dir, tabs := standIns(t, "linux")
	standIn(t, filepath.Join(dir, "/usr/bin/google-chrome"), "")
	launcherLifetime = 500 * time.Millisecond
	if err := OpenApp(t.Context(), testLink); err != nil || len(*tabs) != 0 {
		t.Fatalf("error %v, tabs %q", err, *tabs)
	}
	gone("opener")
	mustWrite(t, testLink)
	if len(launcherFiles(t)) != 1 {
		t.Fatal("no page")
	}
	SweepLaunchersLater()
	gone("Board")
}
