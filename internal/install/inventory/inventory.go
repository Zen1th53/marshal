package inventory

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Item is one line of the list.
type Item struct {
	Name    string
	Value   string // a version, or a few words
	From    string // where the value was read
	Problem string // one sentence when something is not as Marshal needs it
	Label   string // the button that helps, or ""
	Web     string // the page it opens
}

// Engine is an engine that is to be in the list.
type Engine struct {
	Name    string
	Found   bool
	Adapter string // the version of what connects it with Marshal, or ""
}

// Computer is where the list is read. This returns the one that Marshal runs on.
type Computer struct {
	System, Processor string // as Go names them
	Release           []string
	Look              func(name string) (string, error)
	// Run starts one of the few programs that are asked for their version, and
	// never an engine: only the engines branch talks with those.
	Run func(ctx context.Context, program string, args ...string) (string, error)
}

// This is the computer that Marshal runs on.
func This() Computer {
	return Computer{
		System: runtime.GOOS, Processor: runtime.GOARCH,
		Release: []string{"/etc/os-release", "/usr/lib/os-release"},
		Look:    exec.LookPath, Run: run,
	}
}

func run(ctx context.Context, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return string(out), err
}

const (
	notThere   = "not there"
	notKnown   = "there, version not known"
	oldestNode = 22 // the adapters of Claude Code and Codex need it
	nodePage   = "https://nodejs.org/en/download"
	searched   = "looked for on the PATH"
)

var number = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)+`)

// List reads everything anew. git says whether a Git that works was found: on a
// Mac without one the program of that name only offers to install it.
func (c Computer) List(ctx context.Context, git bool, engines []Engine) []Item {
	list := []Item{c.system(ctx), c.manager()}

	item := Item{Name: "Git", Value: notThere, From: searched, Problem: "Marshal needs Git to keep track of changes.", Label: "Get Git", Web: "https://git-scm.com/downloads"}
	if git {
		item = c.asked(ctx, "Git", "git")
	}
	list = append(list, item)

	item = c.asked(ctx, "Node.js", "node")
	major, _, _ := strings.Cut(item.Value, ".")
	if n, err := strconv.Atoi(major); item.Value == notThere || err == nil && n < oldestNode {
		item.Problem = "Claude Code and Codex need Node.js " + strconv.Itoa(oldestNode) + " or newer."
		item.Label, item.Web = "Get Node.js", nodePage
	}
	list = append(list, item)

	item = c.asked(ctx, "npm", "npm")
	if item.Value == notThere {
		item.Problem = "Claude Code and Codex need npm, which comes with Node.js."
		item.Label, item.Web = "Get Node.js", nodePage
	}
	list = append(list, item)

	for _, e := range engines {
		list = append(list, c.engine(e))
		if e.Found && e.Adapter != "" {
			from := "installed by Marshal"
			if number.FindString(e.Adapter) == "" { // such as "built-in"
				from = "part of the engine"
			}
			list = append(list, Item{Name: "Connection to " + e.Name, Value: e.Adapter, From: from})
		}
	}
	return list
}

// asked runs a program for its version.
func (c Computer) asked(ctx context.Context, name, program string) Item {
	path, err := c.Look(program)
	if err != nil {
		return Item{Name: name, Value: notThere, From: searched}
	}
	item := Item{Name: name, Value: notKnown, From: program + " --version"}
	if out, err := c.Run(ctx, path, "--version"); err == nil {
		if version := number.FindString(out); version != "" {
			item.Value = version
		}
	}
	return item
}

func (c Computer) system(ctx context.Context) Item {
	item := Item{Name: "System", From: "the system"}
	name := c.System
	switch c.System {
	case "darwin":
		name = "macOS"
		if out, err := c.Run(ctx, "/usr/bin/sw_vers", "-productVersion"); err == nil {
			name += " " + number.FindString(out)
		}
	case "linux":
		name = "Linux"
		for _, file := range c.Release {
			if data, err := os.ReadFile(file); err == nil {
				if title := title(string(data)); title != "" {
					name, item.From = title, file
				}
				break
			}
		}
	}
	item.Value = strings.TrimSpace(name) + ", " + c.Processor
	return item
}

// title reads the name of a Linux system.
func title(release string) string {
	for line := range strings.Lines(release) {
		if value, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(strings.TrimSpace(value), `"'`)
		}
	}
	return ""
}

// manager finds the program with which the user installs others. On Linux the
// one of the system goes before Homebrew.
func (c Computer) manager() Item {
	names := []string{"pacman", "apt-get", "dnf", "zypper", "apk", "brew"}
	if c.System == "darwin" {
		names = []string{"brew", "port"}
	}
	for _, name := range names {
		if _, err := c.Look(name); err == nil {
			return Item{Name: "Package manager", Value: name, From: searched}
		}
	}
	return Item{Name: "Package manager", Value: "none found", From: searched}
}
