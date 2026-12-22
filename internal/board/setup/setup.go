// Package setup checks executable presence without running any program.
// Command strings are display text for the owner alone.
package setup

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/adapter/provider"
)

type presence uint8

const (
	unknown presence = iota
	absent
	present
)

// Snapshot is immutable. All facts describe this process's host PATH, never
// a project, account, provider diagnostic or browser-supplied value.
type Snapshot struct {
	programs map[string]presence
	commands map[string]string
}

var host atomic.Pointer[Snapshot]

// Current reads memory only. A nil snapshot means no host check yet.
func Current() *Snapshot { return host.Load() }

// Check is for host startup and explicit rechecks, off the paint path.
func Check() *Snapshot { return inspect(runtime.GOOS, os.Getuid(), lookup) }

// Publish makes a completed check available to both local clients.
func Publish(s *Snapshot) { host.Store(s) }

func lookup(name string) presence {
	path, err := exec.LookPath(name)
	switch {
	case err == nil && filepath.IsAbs(path):
		return present
	case errors.Is(err, exec.ErrNotFound):
		return absent
	default:
		return unknown
	}
}

func inspect(platform string, uid int, find func(string) presence) *Snapshot {
	s := &Snapshot{programs: make(map[string]presence), commands: make(map[string]string)}
	for _, spec := range provider.All() {
		s.programs[spec.ID] = find(spec.Binary)
	}
	for _, id := range []string{"git", "tmux"} {
		s.programs[id] = find(id)
	}
	if platform != "linux" && platform != "darwin" {
		return s
	}
	// Only the scoped npm hint is a standalone supported provider command.
	if s.Missing("codex") && find("npm") == present && find("node") == present {
		s.commands["codex"] = provider.Must("codex").InstallHint
	}
	if !s.Missing("git") && !s.Missing("tmux") {
		return s
	}

	// install.sh:195-240. Linux prefers system managers over Linuxbrew.
	managers := []string{"pacman", "apt-get", "apt", "dnf", "zypper"}
	if platform == "darwin" {
		managers = append([]string{"brew"}, managers...)
	} else {
		managers = append(managers, "brew")
	}
	manager := ""
	for _, name := range managers {
		state := find(name)
		if state == unknown {
			return s
		}
		if state == present {
			manager = name
			break
		}
	}
	if s.Missing("git") && platform == "darwin" && manager != "brew" && find("xcode-select") == present {
		s.commands["git"] = "xcode-select --install"
	}
	prefix := ""
	if manager != "brew" && uid != 0 {
		if uid < 0 || find("sudo") != present {
			return s
		}
		prefix = "sudo "
	}
	switch manager {
	case "brew":
		prefix = "brew install "
	case "pacman":
		prefix += "pacman -S --needed --noconfirm "
	case "apt-get", "apt", "dnf", "zypper":
		prefix += manager + " install -y "
	default:
		return s
	}
	for _, id := range []string{"git", "tmux"} {
		if s.Missing(id) && !(id == "git" && platform == "darwin" && manager != "brew") {
			s.commands[id] = prefix + id
		}
	}
	return s
}

func (s *Snapshot) Missing(id string) bool { return s != nil && s.programs[id] == absent }

func (s *Snapshot) Installed(id string) (installed, known bool) {
	if s == nil {
		return false, false
	}
	p := s.programs[id]
	return p == present, p != unknown
}

func (s *Snapshot) VerifiedInstallCommand(id string) (string, bool) {
	if !s.Missing(id) {
		return "", false
	}
	cmd := s.commands[id]
	return cmd, cmd != ""
}
