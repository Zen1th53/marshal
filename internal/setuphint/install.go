// Package setuphint names the command that installs a missing program. It
// installs nothing and imports only the standard library, so any package may
// use it.
package setuphint

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// InstallCommandFor returns a one-line install command for pkg on the detected
// OS distribution. It only names the command; nothing here runs it.
func InstallCommandFor(pkg string) string {
	if runtime.GOOS == "darwin" {
		// Git is missing on a Mac only without Apple's developer tools, and
		// Homebrew needs those too.
		if pkg == "git" {
			return "xcode-select --install"
		}
		return "brew install " + pkg
	}

	distroID := ""
	for _, releaseFile := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		data, err := os.ReadFile(releaseFile)
		if err == nil {
			distroID = parseOsReleaseID(string(data))
			if distroID != "" {
				break
			}
		}
	}

	return installCommandFor(pkg, distroID, func(name string) error {
		_, err := exec.LookPath(name)
		return err
	})
}

// installCommandFor is the pure core of InstallCommandFor: it maps an
// os-release ID (and, failing that, which package manager look finds) to an
// install command for pkg. look reports whether a binary is on PATH.
func installCommandFor(pkg, distroID string, look func(string) error) string {
	switch {
	case strings.Contains(distroID, "arch") || strings.Contains(distroID, "manjaro") || strings.Contains(distroID, "endeavouros"):
		return "sudo pacman -S " + pkg
	case strings.Contains(distroID, "ubuntu") || strings.Contains(distroID, "debian") || strings.Contains(distroID, "pop") || strings.Contains(distroID, "mint"):
		return "sudo apt install " + pkg
	case strings.Contains(distroID, "fedora") || strings.Contains(distroID, "rhel") || strings.Contains(distroID, "centos") || strings.Contains(distroID, "rocky") || strings.Contains(distroID, "alma"):
		return "sudo dnf install " + pkg
	case strings.Contains(distroID, "suse") || strings.Contains(distroID, "opensuse") || strings.Contains(distroID, "sles"):
		return "sudo zypper install " + pkg
	}

	if look("pacman") == nil {
		return "sudo pacman -S " + pkg
	}
	if look("apt") == nil {
		return "sudo apt install " + pkg
	}
	if look("apt-get") == nil {
		return "sudo apt-get install " + pkg
	}
	if look("dnf") == nil {
		return "sudo dnf install " + pkg
	}
	if look("zypper") == nil {
		return "sudo zypper install " + pkg
	}
	if look("brew") == nil {
		return "brew install " + pkg
	}

	return "sudo apt install " + pkg
}

func parseOsReleaseID(content string) string {
	var id, idLike string
	lines := strings.Split(content, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "ID=") {
			id = strings.ToLower(strings.Trim(strings.TrimPrefix(line, "ID="), `"'`))
		} else if strings.HasPrefix(line, "ID_LIKE=") {
			idLike = strings.ToLower(strings.Trim(strings.TrimPrefix(line, "ID_LIKE="), `"'`))
		}
	}
	return id + " " + idLike
}
