package acpadapter

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

const askTimeout = 20 * time.Second

// npmVariables are npm's own settings, which a company network can depend on.
var npmVariables = []string{
	"npm_config_registry", "NPM_CONFIG_REGISTRY",
	"npm_config_userconfig", "NPM_CONFIG_USERCONFIG",
	"npm_config_cache", "NPM_CONFIG_CACHE",
	"VOLTA_HOME", "NVM_DIR", "FNM_DIR", "ASDF_DATA_DIR", "MISE_DATA_DIR",
}

// environment is what npm and an adapter get: what a provider needs, without
// the user's other secrets.
func (m *Manager) environment(more ...string) []string {
	return append(append(workerenv.Safe(m.Env, npmVariables), "NO_COLOR=1"), more...)
}

// lookPath finds a program on Marshal's PATH. Relative folders are skipped:
// they would mean a program from the project.
func (m *Manager) lookPath(name string) string {
	path := ""
	for _, entry := range m.Env {
		if value, ok := strings.CutPrefix(entry, "PATH="); ok {
			path = value
		}
	}
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if found, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return found
		}
	}
	return ""
}

// ask runs a program for a short answer, outside every project.
func (m *Manager) ask(ctx context.Context, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = m.Dir, m.environment(), time.Second
	out, err := processgroup.SessionOutput(cmd)
	return strings.TrimSpace(string(out)), err
}

var versionNumber = regexp.MustCompile(`\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?`)

// findNode returns the program of a Node.js that is new enough.
func (m *Manager) findNode(ctx context.Context, a Adapter) (string, error) {
	node := m.lookPath("node")
	if node == "" {
		return "", &Problem{Reason: NoNode, Adapter: a}
	}
	out, _ := m.ask(ctx, node, "--version")
	if err := ctx.Err(); err != nil {
		return "", err
	}
	version := versionNumber.FindString(out)
	if version == "" {
		return "", &Problem{Reason: NodeUnreadable, Adapter: a}
	}
	parts := strings.Split(version, ".")
	if major, err := strconv.Atoi(parts[0]); err != nil || major < a.MinNode {
		return "", &Problem{Reason: NodeTooOld, Adapter: a, Found: parts[0] + "." + parts[1]}
	}
	// A version manager puts a small program on the PATH that chooses by the
	// folder it is started in. The adapter is started in the project, so it
	// gets the Node.js that was just checked.
	if real, err := m.ask(ctx, node, "-p", "process.execPath"); err == nil && filepath.IsAbs(real) {
		if info, err := os.Stat(real); err == nil && info.Mode().IsRegular() {
			node = real
		}
	}
	return node, ctx.Err()
}

// lines hands on what is written to it line by line.
type lines struct {
	buf  []byte
	line func(string)
}

func (l *lines) Write(p []byte) (int, error) {
	for _, b := range p {
		if b == '\n' || b == '\r' {
			l.flush()
		} else if len(l.buf) < 1<<20 {
			l.buf = append(l.buf, b)
		}
	}
	return len(p), nil
}

func (l *lines) flush() {
	if len(l.buf) > 0 {
		l.line(string(l.buf))
		l.buf = l.buf[:0]
	}
}

// oneLine makes text of another program fit for one line on the screen.
func oneLine(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, text)
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) > 200 {
		return string(runes[:199]) + "…"
	}
	return string(runes)
}

// Runner reports as a *Problem what this machine lacks to install an adapter
// and run it: Node.js or npm. It starts nothing and reads no network.
func (m *Manager) Runner(ctx context.Context, id ID) error {
	a, ok := Lookup(id)
	if !ok {
		return nil
	}
	if _, err := m.findNode(ctx, a); err != nil {
		return err
	}
	if m.lookPath("npm") == "" {
		return &Problem{Reason: NoNPM, Adapter: a}
	}
	return nil
}
