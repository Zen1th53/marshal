package acpadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

const (
	installTimeout = 10 * time.Minute
	stagingPrefix  = ".staging-"
)

func (m *Manager) folder(a Adapter) string { return filepath.Join(m.Dir, string(a.ID)) }

func (m *Manager) versionFolder(a Adapter, version string) string {
	return filepath.Join(m.folder(a), version)
}

// entry returns the program of the version installed in dir, after checking
// that it is that version.
func entry(a Adapter, dir, version string) (string, error) {
	home := filepath.Join(dir, "node_modules", filepath.FromSlash(a.Package))
	data, err := os.ReadFile(filepath.Join(home, "package.json"))
	if err != nil {
		return "", errors.New("the package is not there")
	}
	var info struct {
		Name    string          `json:"name"`
		Version string          `json:"version"`
		Bin     json.RawMessage `json:"bin"`
	}
	if err := json.Unmarshal(data, &info); err != nil {
		return "", errors.New("the package cannot be read")
	}
	if info.Name != a.Package || info.Version != version {
		return "", fmt.Errorf("the package is %s, not %s", oneLine(info.Name+" "+info.Version), a.Package+" "+version)
	}
	var program string
	if json.Unmarshal(info.Bin, &program) != nil {
		var named map[string]string
		_ = json.Unmarshal(info.Bin, &named)
		program = named[path.Base(a.Package)]
		for _, only := range named {
			if len(named) == 1 {
				program = only // whatever it is called
			}
		}
	}
	if program = filepath.FromSlash(program); !filepath.IsLocal(program) {
		return "", errors.New("the package names no program")
	}
	program = filepath.Join(home, program)
	if stat, err := os.Stat(program); err != nil || !stat.Mode().IsRegular() {
		return "", errors.New("the program of the package is not there")
	}
	return program, nil
}

func (m *Manager) installed(a Adapter, version string) bool {
	if version == "" {
		return false
	}
	_, err := entry(a, m.versionFolder(a, version), version)
	return err == nil
}

// sweep removes what an interrupted install left. The caller holds the lock of
// the adapter, so no install is running.
func (m *Manager) sweep(a Adapter) {
	left, _ := filepath.Glob(filepath.Join(m.folder(a), stagingPrefix+"*"))
	for _, dir := range left {
		_ = os.RemoveAll(dir)
	}
}

// discard removes a version folder. It moves it away first, so that no half of
// a version is ever found under its name.
func (m *Manager) discard(a Adapter, version string) error {
	away, err := os.MkdirTemp(m.folder(a), stagingPrefix+"old-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(away)
	err = os.Rename(m.versionFolder(a, version), filepath.Join(away, version))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// installError is a failed download. Everything installed before is untouched.
type installError struct {
	offline bool
	detail  string
}

func (e *installError) Error() string {
	if e.offline {
		return "no network"
	}
	return e.detail
}

// install downloads one version beside the others. The caller holds the lock.
func (m *Manager) install(ctx context.Context, a Adapter, version string, say func(string)) error {
	npm := m.lookPath("npm")
	if npm == "" {
		return &Problem{Reason: NoNPM, Adapter: a}
	}
	staging := filepath.Join(m.folder(a), fmt.Sprintf("%s%d", stagingPrefix, os.Getpid()))
	if err := os.Mkdir(staging, 0o700); err != nil {
		return &installError{detail: "Marshal's adapter folder cannot be written"}
	}
	defer os.RemoveAll(staging)

	say("Installing " + a.Package + " " + version)
	limited, cancel := context.WithTimeout(ctx, m.installTimeout)
	defer cancel()
	// The user's own program does the work of the adapter, so the second copy
	// that the package offers as an option is left out.
	cmd := exec.CommandContext(limited, npm, "install", "--prefix", staging,
		"--save-exact", "--omit=optional", "--no-audit", "--no-fund", "--loglevel=error",
		a.Package+"@"+version)
	// npm reads settings from the folder it is started in: never a project's.
	cmd.Dir, cmd.Env, cmd.WaitDelay = staging, m.environment(), 2*time.Second
	var said npmOutput
	out := &lines{line: func(line string) {
		if line = oneLine(line); line != "" {
			said.add(line)
			say(line)
		}
	}}
	cmd.Stdout, cmd.Stderr = out, out
	session, err := processgroup.StartSession(cmd, processgroup.SessionOptions{})
	if err != nil {
		return &installError{detail: "npm could not be started"}
	}
	err = session.Wait()
	out.flush()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if limited.Err() != nil {
		return &installError{detail: "npm did not finish in time"}
	}
	if err != nil {
		return said.failure()
	}
	if _, err := entry(a, staging, version); err != nil {
		return &installError{detail: err.Error()}
	}
	// Only a broken copy can be there: a good one is never installed again.
	if err := m.discard(a, version); err != nil {
		return &installError{detail: "the broken copy cannot be replaced"}
	}
	if err := os.Rename(staging, m.versionFolder(a, version)); err != nil {
		return &installError{detail: "Marshal's adapter folder cannot be written"}
	}
	return nil
}

// npmOutput keeps what explains a failure.
type npmOutput struct {
	reason  string // the first line of npm that says what is wrong
	last    string
	offline bool
}

func (o *npmOutput) add(line string) {
	for _, code := range []string{"ENOTFOUND", "EAI_AGAIN", "ECONNREFUSED", "ENETUNREACH", "EHOSTUNREACH", "ENETDOWN", "ETIMEDOUT", "ERR_SOCKET_TIMEOUT"} {
		o.offline = o.offline || strings.Contains(line, code)
	}
	text := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "npm error"), "npm ERR!"))
	first, rest, _ := strings.Cut(text, " ")
	switch first {
	case "code", "errno", "syscall", "path", "dest", "type":
		return
	case "network", "notarget", "enoent", "nospc":
		text = rest
	}
	// The last line of npm is always the place of its log file.
	if text == "" || strings.HasPrefix(text, "A complete log") {
		return
	}
	o.last = text
	if o.reason == "" && strings.HasPrefix(strings.ToLower(line), "npm err") {
		o.reason = text
	}
}

func (o *npmOutput) failure() error {
	detail := o.reason
	if detail == "" {
		detail = o.last
	}
	if detail == "" {
		detail = "npm failed without a reason"
	}
	return &installError{offline: o.offline, detail: strings.TrimSuffix(detail, ".")}
}
