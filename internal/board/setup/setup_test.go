package setup

import (
	"slices"
	"strings"
	"testing"
)

func TestFirstUseManagers(t *testing.T) {
	for _, tt := range []struct {
		platform  string
		uid       int
		path, git string
	}{
		{"darwin", 501, "brew apt-get xcode-select", "xcode-select --install"},
		{"darwin", 501, "xcode-select", "xcode-select --install"},
		{"darwin", 501, "apt sudo", ""},
		{"linux", 0, "brew pacman apt-get apt dnf zypper", "pacman -S --needed --noconfirm git"},
		{"linux", 1, "brew apt-get apt dnf zypper sudo", "sudo apt-get install -y git"},
		{"linux", 0, "apt dnf zypper", "apt install -y git"},
		{"linux", 1, "dnf zypper sudo", "sudo dnf install -y git"},
		{"linux", 0, "zypper brew", "zypper install -y git"},
		{"linux", 1, "brew", "brew install git"},
		{"linux", 1, "brew apt-get", ""},
		{"linux", 0, "", ""},
		{"linux", 0, "git apt-get", ""},
		{"freebsd", 0, "brew apt-get", ""},
	} {
		s := inspect(tt.platform, tt.uid, func(name string) presence {
			if slices.Contains(strings.Fields(tt.path), name) {
				return present
			}
			return absent
		})
		if got, ok := s.VerifiedInstallCommand("git"); got != tt.git || ok != (tt.git != "") {
			t.Errorf("%+v: git got %q, %v", tt, got, ok)
		}
	}
}

func TestFirstUsePrerequisites(t *testing.T) {
	for _, tt := range []struct {
		platform         string
		npm, node, codex presence
		want             bool
	}{
		{"darwin", present, present, absent, true},
		{"linux", present, present, absent, true},
		{"linux", unknown, present, absent, false},
		{"linux", absent, present, absent, false},
		{"linux", present, absent, absent, false},
		{"linux", present, present, present, false},
		{"linux", present, present, unknown, false},
		{"other", present, present, absent, false},
	} {
		s := inspect(tt.platform, 0, func(name string) presence {
			switch name {
			case "npm":
				return tt.npm
			case "node":
				return tt.node
			case "codex":
				return tt.codex
			case "curl", "bash":
				return present
			}
			return absent
		})
		if got, ok := s.VerifiedInstallCommand("codex"); ok != tt.want || ok && got != "npm i -g @openai/codex" || !ok && got != "" {
			t.Errorf("%+v: %q %v", tt, got, ok)
		}
		for _, name := range []string{"claude", "agy", "opencode", "codex; other", "git\nsecond"} {
			if cmd, ok := s.VerifiedInstallCommand(name); ok || cmd != "" {
				t.Errorf("%q: %q", name, cmd)
			}
		}
	}
}
