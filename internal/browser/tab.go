package browser

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Without an app window the launcher page goes to the default web browser, by
// name. The system's opener would give a page on disk to the default program
// for HTML files, which can be an editor. Only browsers known to read the page
// are used; for any other the opener is given the link itself.

// macTabBrowsers are the bundle identifiers of those browsers on macOS.
var macTabBrowsers = []string{
	"com.apple.Safari", "org.mozilla.firefox", "com.google.Chrome", "com.microsoft.edgemac",
	"com.brave.Browser", "org.chromium.Chromium", "com.vivaldi.Vivaldi",
}

// linuxTabBrowsers are the programs a Linux browser's desktop entry can name,
// besides those of appBrowsers.
var linuxTabBrowsers = []string{
	"/usr/bin/firefox",
	"/usr/lib/firefox/firefox",
	"/usr/lib64/firefox/firefox",
	"/usr/bin/firefox-esr",
	"/usr/lib/firefox-esr/firefox-esr",
	"/usr/bin/vivaldi-stable",
	"/usr/bin/vivaldi",
}

// Tests replace these, so none of them asks for the real default browser.
var (
	osaScript   = "/usr/bin/osascript"
	xdgSettings = []string{"/usr/bin/xdg-settings", "/usr/local/bin/xdg-settings", "/bin/xdg-settings"}
)

// lookupWait is how long the system may take to name the default browser.
const lookupWait = 3 * time.Second

// macDefaultBrowser prints the identifier and the path of the default web
// browser. It is asked about a bare address, never about the link.
const macDefaultBrowser = `ObjC.import("AppKit");
var at = $.NSWorkspace.sharedWorkspace.URLForApplicationToOpenURL($.NSURL.URLWithString("http://127.0.0.1/"));
ObjC.unwrap($.NSBundle.bundleWithURL(at).bundleIdentifier) + "\n" + ObjC.unwrap(at.path)`

// tabBrowser is the default web browser if it can read the launcher page, or
// "": an application on macOS, a program on Linux.
func tabBrowser(ctx context.Context, link string) string {
	if !boardLink(link) || noDisplay() {
		return ""
	}
	switch platform {
	case "darwin":
		id, app, _ := strings.Cut(ask(ctx, osaScript, "-l", "JavaScript", "-e", macDefaultBrowser), "\n")
		if slices.Contains(macTabBrowsers, id) && filepath.IsAbs(app) && !pagesBlocked(app) {
			return app
		}
	case "linux":
		// Under WSL the opener starts a Windows browser, which cannot check
		// that the page is this user's.
		if os.Getenv("WSL_DISTRO_NAME") != "" {
			return ""
		}
		for _, path := range xdgSettings {
			if _, err := os.Stat(path); err == nil {
				if browser := desktopBrowser(ask(ctx, path, "get", "default-web-browser")); !pagesBlocked(browser) {
					return browser
				}
				return ""
			}
		}
	}
	return ""
}

// tabCommand opens the launcher page at page in a tab of browser.
func tabCommand(browser, page string) (string, []string) {
	if platform == "darwin" {
		return macOpen, []string{"-a", browser, fileURL(page)}
	}
	return browser, []string{fileURL(page)}
}

func ask(ctx context.Context, command string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, lookupWait)
	defer cancel()
	process := exec.CommandContext(ctx, command, args...)
	process.WaitDelay = 100 * time.Millisecond
	out, err := process.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// desktopBrowser is the known browser that the desktop entry called name
// starts, or "". The first entry of that name is the one the desktop uses, so
// a later one never stands in for it.
func desktopBrowser(name string) string {
	if !strings.HasSuffix(name, ".desktop") || strings.ContainsAny(name, "/\n") {
		return ""
	}
	home := os.Getenv("XDG_DATA_HOME")
	if home == "" {
		home = filepath.Join(os.Getenv("HOME"), ".local", "share")
	}
	shared := os.Getenv("XDG_DATA_DIRS")
	if shared == "" {
		shared = "/usr/local/share:/usr/share"
	}
	for _, dir := range append([]string{home}, filepath.SplitList(shared)...) {
		data, err := os.ReadFile(filepath.Join(dir, "applications", name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return ""
		}
		return knownProgram(desktopExec(string(data)))
	}
	return ""
}

// desktopExec is the program of a desktop entry that starts it with the link
// and nothing else, or "". A wrapper (snap, flatpak, env) or an own option
// makes the entry one that Marshal does not imitate.
func desktopExec(entry string) string {
	main := false
	for line := range strings.Lines(entry) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			main = line == "[Desktop Entry]"
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		if !main || strings.TrimSpace(key) != "Exec" {
			continue
		}
		words := strings.Fields(value)
		if len(words) == 2 && (words[1] == "%u" || words[1] == "%U") {
			return words[0]
		}
		return ""
	}
	return ""
}

// knownProgram is the listed browser that program names, or "". A bare name
// means what the desktop would find on PATH, but only a listed path is ever
// started, so a program planted on PATH is not.
func knownProgram(program string) string {
	if program == "" {
		return ""
	}
	path := program
	if !filepath.IsAbs(program) {
		found, err := exec.LookPath(program)
		if err != nil {
			return ""
		}
		path = found
	}
	if !slices.Contains(linuxTabBrowsers, path) && !slices.Contains(appBrowsers["linux"], path) {
		return ""
	}
	if !executable(path) || startsSnap(path) {
		return ""
	}
	return path
}

// startsSnap reports whether the browser at path may be the script Ubuntu
// installs to start the snap of the same name.
func startsSnap(path string) bool {
	_, err := os.Lstat(filepath.Join(snapBin, strings.TrimSuffix(filepath.Base(path), "-browser")))
	return err == nil
}

func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// LinkNote is a sentence for an owner who asks for a Board link on a computer
// where opening the Board has to pass the link as a program argument. It is ""
// where the launcher page is used, or where Marshal opens nothing. On Windows
// other users cannot read a program's arguments.
func LinkNote(ctx context.Context, link string) string {
	if keptClosed() || !boardLink(link) || noDisplay() || platform == "windows" {
		return ""
	}
	if launcherReady() && (appBrowser(link) != "" || tabBrowser(ctx, link) != "") {
		return ""
	}
	return "When Marshal itself opens the Board here, other users of this computer may be able to read its one-use link in the process list."
}
