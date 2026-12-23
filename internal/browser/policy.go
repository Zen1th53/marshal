package browser

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// An organisation can forbid its browsers to open pages on disk. Such a browser
// would show an error in place of the launcher page, so it gets the link itself.

// managedBrowsers says where the policies of the browsers built on Chromium are,
// by a part of the browser's path: a folder of JSON files on Linux, the name of
// a property list on macOS.
var managedBrowsers = []struct{ mac, linux, plist, folder string }{
	{"Google Chrome", "chrome", "com.google.Chrome.plist", "/etc/opt/chrome/policies"},
	{"Microsoft Edge", "edge", "com.microsoft.Edge.plist", "/etc/opt/edge/policies"},
	{"Brave Browser", "brave", "com.brave.Browser.plist", "/etc/brave/policies"},
	{"Chromium", "chromium", "org.chromium.Chromium.plist", "/etc/chromium/policies"},
}

// Tests move these into a folder of their own.
var (
	policyRoot      = "/"
	macPreferences  = "/Library/Managed Preferences"
	macPropertyList = "/usr/bin/plutil"
)

// pagesBlocked reports whether a policy on this machine keeps browser, a program
// or an application, from opening pages on disk. A policy that cannot be read
// counts as none.
func pagesBlocked(browser string) bool {
	for _, managed := range managedBrowsers {
		switch platform {
		case "darwin":
			if !strings.Contains(browser, "/"+managed.mac+".app") {
				continue
			}
			lists, _ := filepath.Glob(filepath.Join(macPreferences, "*", managed.plist))
			for _, list := range append(lists, filepath.Join(macPreferences, managed.plist)) {
				if _, err := os.Stat(list); err != nil {
					continue
				}
				// Only the two lists are asked for: a property list with a date
				// or data in it has no JSON form as a whole.
				ctx := context.Background()
				var p urlPolicy
				_ = json.Unmarshal([]byte(ask(ctx, macPropertyList, "-extract", "URLBlocklist", "json", "-o", "-", list)), &p.Block)
				_ = json.Unmarshal([]byte(ask(ctx, macPropertyList, "-extract", "URLAllowlist", "json", "-o", "-", list)), &p.Allow)
				if p.blocksPages() {
					return true
				}
			}
			return false
		case "linux":
			if !strings.Contains(filepath.Base(browser), managed.linux) {
				continue
			}
			files, _ := filepath.Glob(filepath.Join(policyRoot, managed.folder, "managed", "*.json"))
			var all urlPolicy
			for _, file := range files {
				var p urlPolicy
				if data, err := os.ReadFile(file); err == nil && json.Unmarshal(data, &p) == nil {
					all.Block, all.Allow = append(all.Block, p.Block...), append(all.Allow, p.Allow...)
				}
			}
			return all.blocksPages()
		}
	}
	return false
}

type urlPolicy struct {
	Block []string `json:"URLBlocklist"`
	Allow []string `json:"URLAllowlist"`
}

// blocksPages reports whether every page on disk is blocked. An exception wins
// over a rule that is as wide.
func (p urlPolicy) blocksPages() bool {
	pages := func(rule string) bool {
		rule = strings.ToLower(strings.TrimSpace(rule))
		return slices.Contains([]string{"file://*", "file:///*", "file://", "file:///", "file:*"}, rule)
	}
	return (slices.ContainsFunc(p.Block, pages) || slices.Contains(p.Block, "*")) && !slices.ContainsFunc(p.Allow, pages)
}
