package setuphint

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

func TestInstallCommandForEachPackageManager(t *testing.T) {
	onPath := func(names ...string) func(string) error {
		return func(name string) error {
			for _, n := range names {
				if n == name {
					return nil
				}
			}
			return errors.New("not found")
		}
	}
	for _, tc := range []struct {
		name, pkg, distroID string
		look                func(string) error
		want                string
	}{
		{"arch", "git", "arch", onPath(), "sudo pacman -S git"},
		{"manjaro", "bubblewrap", "manjaro", onPath(), "sudo pacman -S bubblewrap"},
		{"endeavouros", "git", "endeavouros arch", onPath(), "sudo pacman -S git"},
		{"ubuntu", "git", "ubuntu", onPath(), "sudo apt install git"},
		{"debian family", "socat", "linuxmint ubuntu debian", onPath(), "sudo apt install socat"},
		{"fedora", "git", "fedora", onPath(), "sudo dnf install git"},
		{"rhel family", "git", "rocky rhel centos fedora", onPath(), "sudo dnf install git"},
		{"opensuse", "git", "opensuse suse", onPath(), "sudo zypper install git"},
		{"the distribution wins over PATH", "git", "fedora", onPath("pacman", "apt"), "sudo dnf install git"},
		{"pacman on PATH", "git", "", onPath("pacman"), "sudo pacman -S git"},
		{"apt on PATH", "git", "", onPath("apt", "apt-get"), "sudo apt install git"},
		{"apt-get on PATH", "git", "", onPath("apt-get"), "sudo apt-get install git"},
		{"dnf on PATH", "git", "", onPath("dnf"), "sudo dnf install git"},
		{"zypper on PATH", "git", "", onPath("zypper"), "sudo zypper install git"},
		{"brew on PATH", "git", "", onPath("brew"), "brew install git"},
		{"nothing known", "git", "", onPath(), "sudo apt install git"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := installCommandFor(tc.pkg, tc.distroID, tc.look); got != tc.want {
				t.Fatalf("installCommandFor(%q, %q) = %q, want %q", tc.pkg, tc.distroID, got, tc.want)
			}
		})
	}
}

func TestParseOsReleaseID(t *testing.T) {
	for _, tc := range []struct{ content, want string }{
		{"NAME=\"Ubuntu\"\nID=ubuntu\nID_LIKE=debian\n", "ubuntu debian"},
		{"ID=\"openSUSE-Leap\"\nID_LIKE='suse opensuse'\n", "opensuse-leap suse opensuse"},
		{"VERSION_ID=12\nID=debian\n", "debian "},
	} {
		if got := parseOsReleaseID(tc.content); got != tc.want {
			t.Errorf("parseOsReleaseID(%q) = %q, want %q", tc.content, got, tc.want)
		}
	}
}

func TestInstallCommandForThisMachine(t *testing.T) {
	got := InstallCommandFor("git")
	if runtime.GOOS == "darwin" && got != "brew install git" || !strings.HasSuffix(got, " git") {
		t.Fatalf("InstallCommandFor(git) = %q", got)
	}
}
