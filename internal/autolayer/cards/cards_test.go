package cards

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/autolayer/detect"
)

// syntheticFacts describes a hand-made machine that has only the named
// programs. No command can run.
func syntheticFacts(goos, release, programs string, uid int) detect.Facts {
	return detect.Detect(context.Background(), detect.Host{
		OS: goos, Arch: "amd64", UID: uid,
		Root: fstest.MapFS{"etc/os-release": {Data: []byte(release)}},
		Look: func(name string) (string, error) {
			if slices.Contains(strings.Fields(programs), name) {
				return "/bin/" + name, nil
			}
			return "", exec.ErrNotFound
		},
	})
}

func TestEveryToolHasOneCard(t *testing.T) {
	var tools, rows []string
	for _, spec := range detect.Specs() {
		tools = append(tools, spec.ID)
	}
	for _, row := range table {
		rows = append(rows, row.id)
		if row.name == "" || row.reason == "" || strings.Contains(row.reason, "\n") {
			t.Errorf("%s: name %q, reason %q", row.id, row.name, row.reason)
		}
		if row.page != "" && !strings.HasPrefix(row.page, "https://") {
			t.Errorf("%s: page %q", row.id, row.page)
		}
		for manager := range row.packages {
			if _, ok := install[manager]; !ok {
				t.Errorf("%s names the unknown manager %s", row.id, manager)
			}
		}
	}
	if !slices.Equal(tools, rows) {
		t.Errorf("tools %q\ncards %q", tools, rows)
	}
}

// The provider list and its one package command live in another ring, which
// this layer may not import. This keeps the two from drifting apart.
func TestProviderRowsMatchTheProviders(t *testing.T) {
	facts := syntheticFacts("linux", "ID=debian\n", "npm node", 1000)
	for _, want := range provider.All() {
		i := slices.IndexFunc(detect.Specs(), func(s detect.Spec) bool { return s.ID == want.ID })
		if i < 0 {
			t.Errorf("%s has no row", want.ID)
			continue
		}
		if got := detect.Specs()[i].Binary; got != want.Binary {
			t.Errorf("%s: program %q, want %q", want.ID, got, want.Binary)
		}
		if got, _ := For(facts, want.ID); got.Command != "" && got.Command != want.InstallHint {
			t.Errorf("%s: command %q, want %q", want.ID, got.Command, want.InstallHint)
		}
	}
	if got, _ := For(facts, "codex"); got.Command == "" {
		t.Error("codex has no command")
	}
}

func TestCommands(t *testing.T) {
	const (
		debian = "ID=debian\n"
		fedora = "ID=fedora\n"
		arch   = "ID=arch\n"
		suse   = "ID=opensuse-leap\nID_LIKE=\"suse opensuse\"\n"
		nixos  = "ID=nixos\n"
	)
	for _, tt := range []struct {
		goos, release, programs string
		uid                     int
		want                    map[string]string // tool -> command
	}{
		{"linux", debian, "apt sudo npm node", 1000, map[string]string{
			"git": "sudo apt install git", "bubblewrap": "sudo apt install bubblewrap",
			"lm-sensors": "sudo apt install lm-sensors", "notify-send": "sudo apt install libnotify-bin",
			"codex": "npm i -g @openai/codex"}},
		{"linux", fedora, "dnf sudo", 1000, map[string]string{
			"git": "sudo dnf install git", "bubblewrap": "sudo dnf install bubblewrap",
			"lm-sensors": "sudo dnf install lm_sensors", "notify-send": "sudo dnf install libnotify"}},
		{"linux", arch, "pacman sudo", 1000, map[string]string{
			"git": "sudo pacman -S git", "bubblewrap": "sudo pacman -S bubblewrap",
			"lm-sensors": "sudo pacman -S lm_sensors", "notify-send": "sudo pacman -S libnotify"}},
		{"linux", suse, "zypper sudo", 1000, map[string]string{
			"git": "sudo zypper install git", "bubblewrap": "sudo zypper install bubblewrap",
			"lm-sensors": "sudo zypper install sensors", "notify-send": "sudo zypper install libnotify-tools"}},
		{"linux", debian, "apt", 0, map[string]string{
			"git": "apt install git", "bubblewrap": "apt install bubblewrap",
			"lm-sensors": "apt install lm-sensors", "notify-send": "apt install libnotify-bin"}},
		{"linux", nixos, "brew", 1000, map[string]string{
			"git": "brew install git", "bubblewrap": "brew install bubblewrap",
			"lm-sensors": "brew install lm-sensors", "notify-send": "brew install libnotify"}},
		{"darwin", "", "brew npm node", 501, map[string]string{
			"git": "xcode-select --install", "codex": "npm i -g @openai/codex"}},
		{"darwin", "", "", 501, map[string]string{"git": "xcode-select --install"}},

		// Nothing certain to say: no command at all.
		{"linux", debian, "apt npm", 1000, nil},                           // no sudo, no Node.js
		{"linux", nixos, "apt dnf pacman zypper sudo", 1000, nil},         // managers of other systems
		{"linux", debian, "pacman sudo", 1000, nil},                       // not this distribution's manager
		{"linux", "ID=steamos\nID_LIKE=arch\n", "pacman sudo", 1000, nil}, // image-based
		{"linux", nixos, "brew", 0, nil},                                  // Homebrew refuses root
	} {
		facts := syntheticFacts(tt.goos, tt.release, tt.programs, tt.uid)
		for _, tool := range facts.Tools {
			got, ok := For(facts, tool.ID)
			if ok != (tool.State == detect.Missing) {
				t.Errorf("%s is %s, card %v", tool.ID, tool.State, ok)
			}
			if !ok {
				continue
			}
			if got.Command != tt.want[tool.ID] {
				t.Errorf("%s %q with %q: %s: command %q, want %q", tt.goos, tt.release, tt.programs, tool.ID, got.Command, tt.want[tool.ID])
			}
			if (got.Command == "") == (got.NoCommand == "") {
				t.Errorf("%s: command %q and reason for none %q", tool.ID, got.Command, got.NoCommand)
			}
			if strings.ContainsAny(got.Command, "|&;<>$`\n") {
				t.Errorf("%s: %q is more than one command", tool.ID, got.Command)
			}
		}
	}
}

func TestReasonForNoCommand(t *testing.T) {
	for _, tt := range []struct {
		goos, release, programs, tool, want string
	}{
		{"linux", "ID=debian\n", "apt", "git", "apt needs administrator rights, and sudo was not found"},
		{"linux", "ID=debian\n", "apt sudo", "claude", "its own page explains how to install it"},
		{"linux", "ID=debian\n", "apt sudo npm", "codex", "npm with Node.js was not found"},
		{"linux", "ID=nixos\n", "apt sudo", "git", "the package manager of this distribution is not known"},
		{"darwin", "", "brew", "osascript", "osascript is part of the system and cannot be installed on its own"},
	} {
		card, ok := For(syntheticFacts(tt.goos, tt.release, tt.programs, 1000), tt.tool)
		if !ok || card.Command != "" || card.NoCommand != tt.want {
			t.Errorf("%s: %+v, %v", tt.tool, card, ok)
		}
	}
}

func TestNoCardUnlessMissing(t *testing.T) {
	facts := syntheticFacts("linux", "ID=debian\n", "git apt sudo", 1000)
	for _, id := range []string{"git", "osascript", "no-such-tool"} { // present, not used, not known
		if card, ok := For(facts, id); ok {
			t.Errorf("%s has the card %+v", id, card)
		}
	}
	if card, ok := For(detect.Facts{}, "git"); ok {
		t.Errorf("empty facts gave %+v", card)
	}
	failed := detect.Detect(context.Background(), detect.Host{OS: "linux", UID: 1000,
		Look: func(string) (string, error) { return "", errors.New("lookup failed") }})
	if card, ok := For(failed, "git"); ok {
		t.Errorf("a failed lookup gave %+v", card)
	}
}
