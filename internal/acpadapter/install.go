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
	"regexp"
	"slices"
	"strings"
	"sync"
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
		"--save-exact", "--omit=optional", "--ignore-scripts", "--no-audit", "--no-fund", "--no-update-notifier", "--loglevel=error",
		// Left alone, npm waits 70 seconds between its tries.
		"--fetch-retries=2", "--fetch-retry-mintimeout=1000", "--fetch-retry-maxtimeout=2000",
		a.Package+"@"+version)
	// npm reads settings from the folder it is started in: never a project's.
	cmd.Dir, cmd.Env, cmd.WaitDelay = staging, m.environment(), 2*time.Second
	var said npmOutput
	out := &lines{line: said.add}
	cmd.Stdout, cmd.Stderr = out, out
	session, err := processgroup.StartSession(cmd, processgroup.SessionOptions{})
	if err != nil {
		return &installError{detail: "npm could not be started"}
	}
	quiet := m.saySince(say)
	err = session.Wait()
	quiet()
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

// saySince shows, while npm works, that something still happens. What npm
// prints is not for the screen: adverts, checksums, places of log files.
func (m *Manager) saySince(say func(string)) (stop func()) {
	started, done := time.Now(), make(chan struct{})
	var ticking sync.WaitGroup
	ticking.Go(func() {
		ticker := time.NewTicker(m.sayEvery)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				say(fmt.Sprintf("Downloading, %d seconds so far", int(time.Since(started).Seconds())))
			}
		}
	})
	return func() { close(done); ticking.Wait() }
}

// npmFailures are the failures of npm in Marshal's words. The first one whose
// code is in the output counts.
var npmFailures = []struct {
	why   string
	codes []string
}{
	{"the download was damaged", []string{"EINTEGRITY", "Z_DATA_ERROR", "Z_BUF_ERROR", "TAR_BAD_ARCHIVE", "incorrect data check"}},
	{"the disk is full", []string{"ENOSPC"}},
	{"npm does not have this version", []string{"ETARGET", "E404"}},
	{"npm may not write to its folders", []string{"EACCES", "EPERM", "EROFS"}},
	{"the npm registry refused the download", []string{"E401", "E403", "ENEEDAUTH"}},
	{"the npm registry's certificate was not accepted", []string{"SELF_SIGNED_CERT", "UNABLE_TO_VERIFY", "UNABLE_TO_GET_ISSUER", "CERT_HAS_EXPIRED"}},
	{"", []string{"ENOTFOUND", "EAI_AGAIN", "ECONNREFUSED", "ECONNRESET", "ENETUNREACH", "EHOSTUNREACH", "ENETDOWN", "ETIMEDOUT", "ERR_SOCKET_TIMEOUT"}}, // no network
}

// npmOutput finds out why npm failed.
type npmOutput struct {
	found int    // the failure, counted from 1
	code  string // npm's own name for one that Marshal does not know
}

var npmCode = regexp.MustCompile(`^npm (?:error|ERR!) code ([A-Z][A-Z0-9_]{1,30})$`)

func (o *npmOutput) add(line string) {
	if !strings.HasPrefix(line, "npm error") && !strings.HasPrefix(line, "npm ERR!") {
		return
	}
	for i, failure := range npmFailures {
		if o.found == 0 && slices.ContainsFunc(failure.codes, func(code string) bool { return strings.Contains(line, code) }) {
			o.found = i + 1
		}
	}
	if code := npmCode.FindStringSubmatch(strings.TrimSpace(line)); code != nil && o.code == "" {
		o.code = code[1]
	}
}

func (o *npmOutput) failure() error {
	switch {
	case o.found == len(npmFailures):
		return &installError{offline: true}
	case o.found > 0:
		return &installError{detail: npmFailures[o.found-1].why}
	case o.code != "":
		return &installError{detail: "npm failed with " + o.code}
	}
	return &installError{detail: "npm failed"}
}
