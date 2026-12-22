// Package cards holds the compiled card of each tool Marshal can use: what it
// is for, and how the user installs it. A card is text for the user. Nothing
// here, or anywhere in Marshal, runs its command.
//
// The table changes only with a release; the package offers no way to add or
// edit a card.
package cards

import (
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/autolayer/detect"
)

// Card tells the user how to get one missing tool.
type Card struct {
	Tool string // the ID in detect.Specs
	Name string
	// Reason is one line: what the tool is for.
	Reason string
	// Command is the one command that installs the tool on this machine, or
	// "" when none is certain. NoCommand then says why.
	Command   string
	NoCommand string
	// Page is the tool's own page; "" for a part of the system.
	Page string
}

// card is one compiled row. packages maps a package manager to the package
// that holds the program; a manager that is not listed gives no command.
type card struct {
	id, name, reason, page string
	packages               map[string]string
}

func everywhere(name string) map[string]string {
	return map[string]string{"apt": name, "dnf": name, "pacman": name, "zypper": name, "brew": name}
}

// Package names were checked against the package lists of Debian, Fedora, Arch
// Linux, openSUSE Tumbleweed and Homebrew on 2026-12-22.
var table = []card{
	{id: "git", name: "Git", reason: "Marshal works inside Git repositories",
		page: "https://git-scm.com/downloads", packages: everywhere("git")},
	{id: "claude", name: "Claude Code", reason: "Marshal can plan and build with it",
		page: "https://code.claude.com/docs/en/setup"},
	{id: "codex", name: "Codex", reason: "Marshal can plan and build with it",
		page: "https://github.com/openai/codex", packages: map[string]string{"npm": "@openai/codex"}},
	{id: "agy", name: "Antigravity", reason: "Marshal can plan and build with it",
		page: "https://antigravity.google"},
	{id: "opencode", name: "OpenCode", reason: "Marshal can build with it, as a worker only",
		page: "https://opencode.ai"},
	{id: "bubblewrap", name: "bubblewrap", reason: "it isolates workers from the rest of the system",
		page: "https://github.com/containers/bubblewrap", packages: everywhere("bubblewrap")},
	{id: "lm-sensors", name: "lm-sensors", reason: "it reads the temperature of this computer",
		page: "https://github.com/lm-sensors/lm-sensors", packages: map[string]string{
			"apt": "lm-sensors", "dnf": "lm_sensors", "pacman": "lm_sensors", "zypper": "sensors", "brew": "lm-sensors"}},
	{id: "notify-send", name: "notify-send", reason: "it shows desktop notices",
		page: "https://gitlab.gnome.org/GNOME/libnotify", packages: map[string]string{
			"apt": "libnotify-bin", "dnf": "libnotify", "pacman": "libnotify", "zypper": "libnotify-tools", "brew": "libnotify"}},
	{id: "osascript", name: "osascript", reason: "it shows desktop notices"},
	{id: "notifyutil", name: "notifyutil", reason: "it reads how warm this Mac is"},
}

// install is how each manager is told to install a package.
var install = map[string]struct {
	command string
	system  bool // needs administrator rights
}{
	"apt":    {"apt install", true},
	"dnf":    {"dnf install", true},
	"pacman": {"pacman -S", true},
	"zypper": {"zypper install", true},
	"brew":   {"brew install", false},
	"npm":    {"npm i -g", false},
}

// For returns the card of a tool that is missing from this machine. There is
// no card for a tool that is present, not used here, or not known to be
// missing. Whether Marshal needs the tool at all is the caller's question.
func For(facts detect.Facts, id string) (Card, bool) {
	i := slices.IndexFunc(table, func(c card) bool { return c.id == id })
	tool, found := facts.Tool(id)
	if i < 0 || !found || tool.State != detect.Missing {
		return Card{}, false
	}
	row := table[i]
	out := Card{Tool: row.id, Name: row.name, Reason: row.reason, Page: row.page}
	out.Command, out.NoCommand = command(row, facts)
	return out, true
}

func command(row card, facts detect.Facts) (cmd, why string) {
	if row.page == "" {
		return "", row.name + " is part of the system and cannot be installed on its own"
	}
	if len(row.packages) == 0 {
		return "", "its own page explains how to install it"
	}
	if name, ok := row.packages["npm"]; ok {
		switch {
		case !facts.Managers.Known:
			return "", facts.Managers.Why
		case !slices.Contains(facts.Managers.Value, "npm"):
			return "", "npm with Node.js was not found"
		}
		return install["npm"].command + " " + name, ""
	}
	// Git is missing on a Mac only without Apple's developer tools, and
	// Homebrew needs those too.
	if row.id == "git" && facts.OS.Value == "darwin" {
		return "xcode-select --install", ""
	}
	if !facts.Manager.Known {
		return "", facts.Manager.Why
	}
	manager := facts.Manager.Value
	name, listed := row.packages[manager]
	how, supported := install[manager]
	if !listed || !supported {
		return "", "its package name for " + manager + " is not known"
	}
	parts := []string{how.command, name}
	if how.system {
		switch {
		case !facts.Rights.Known:
			return "", manager + " needs administrator rights, and " + facts.Rights.Why
		case facts.Rights.Value == detect.RightsSudo:
			parts = slices.Insert(parts, 0, "sudo")
		}
	}
	return strings.Join(parts, " "), ""
}
