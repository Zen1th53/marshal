//go:build unix || windows

package adapters

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/engines/adapters/npm"
	"github.com/Zen1th53/marshal/internal/engines/adapters/version"
)

const (
	askLimit = 20 * time.Second
	staging  = ".staging-"
)

// Keeper keeps the adapters in a folder that only Marshal writes to. Several
// Marshals can share it. An adapter is never put into a project.
type Keeper struct {
	Folder string   // absolute
	Env    []string // Marshal's environment; its PATH finds node, npm and the engines
	Run    npm.Run

	mu   sync.Mutex
	node string // the Node.js that was found; to ask for it takes a moment each time
}

// Problem says why there is no adapter to start: one sentence, and the page that
// one click opens where that helps.
type Problem struct {
	Text, Label, Page string
	Missing           bool // the engine's own program is not on this computer
}

func (p *Problem) Error() string { return p.Text }

// Launch is an installed adapter. It keeps its version on the disk until Release.
type Launch struct {
	Version string
	Program string   // node
	Args    []string // the program of the adapter
	Env     []string // what the adapter needs besides the usual
	Release func()
}

// Status is what the disk says about an engine.
type Status struct {
	Engine, Title string
	Found         bool   // the engine's own program is on this computer
	Program       string // the version of that program, or "" when the disk does not tell it
	Version       string // of the installed adapter, or ""
	Page          string // where the engine's own program is downloaded
}

// List reads the disk only and starts nothing.
func (k *Keeper) List() (all []Status) {
	for _, a := range Table {
		s := Status{Engine: a.Engine, Title: a.Title, Page: a.Page}
		if path := k.program(a); path != "" {
			// The executable belongs to the native dependency. Read the
			// version from the vendor's top-level package.
			if home := k.home(a, "program"); a.Own != "" && path == native(a, home) {
				path = filepath.Join(home, "node_modules", a.Own, "package.json")
			}
			s.Found, s.Program = true, version.Installed(version.Program{Path: path, Package: a.Own, Folders: a.Folders})
		}
		switch {
		case a.Package == "":
			if s.Found {
				s.Version = builtIn
			}
		default:
			if have := k.installed(a); len(have) > 0 {
				s.Version = have[0]
			}
		}
		all = append(all, s)
	}
	return all
}

// installed are the versions on the disk, the tested one first, then the newest.
func (k *Keeper) installed(a Adapter) (versions []string) {
	folders, _ := os.ReadDir(filepath.Join(k.Folder, a.Engine))
	for _, folder := range folders {
		if version := folder.Name(); numbers(version) != nil {
			if _, err := entry(a, k.home(a, version), version); err == nil {
				versions = append(versions, version)
			}
		}
	}
	slices.SortFunc(versions, func(x, y string) int {
		if x == a.Version || y == a.Version {
			return cmp.Compare(btoi(y == a.Version), btoi(x == a.Version))
		}
		return slices.Compare(numbers(y), numbers(x))
	})
	return versions
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// numbers are the parts of a plain version such as 1.20.3, or nil.
func numbers(version string) (out []int) {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return nil
	}
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || strconv.Itoa(n) != part {
			return nil
		}
		out = append(out, n)
	}
	return out
}

func (k *Keeper) home(a Adapter, version string) string {
	return filepath.Join(k.Folder, a.Engine, version)
}

// Prepare returns the adapter to start. It installs the tested version when that
// is not there. When it cannot, an older one that is there is used. without is a
// version that has just failed to start. say is told in plain sentences what
// happens while the user waits. The error is a *Problem or the end of ctx.
func (k *Keeper) Prepare(ctx context.Context, engine, without string, say func(line string)) (*Launch, error) {
	a, ok := lookup(engine)
	if !ok {
		return nil, &Problem{Text: "Marshal does not know this engine."}
	}
	program := k.program(a)
	if program == "" {
		return nil, &Problem{Text: a.Title + " is not installed on this computer.", Label: "Install " + a.Title, Page: a.Page, Missing: true}
	}
	if a.Package == "" {
		if without == builtIn {
			return nil, &Problem{Text: a.Title + " did not start."}
		}
		return &Launch{Version: builtIn, Program: program, Args: slices.Clone(a.Args), Release: func() {}}, nil
	}
	if !filepath.IsAbs(k.Folder) {
		return nil, &Problem{Text: "Marshal has no folder for its adapters."}
	}
	folder := filepath.Join(k.Folder, a.Engine)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, &Problem{Text: "Marshal cannot write to its folder for the adapters."}
	}
	node, err := k.findNode(ctx, a)
	if err != nil {
		return nil, err
	}
	take := func(version string) *Launch {
		if l := k.take(a, version); l != nil {
			l.Program, l.Env = node, []string{a.Variable + "=" + program}
			return l
		}
		return nil
	}
	if a.Version != without {
		if l := take(a.Version); l != nil {
			return l, nil
		}
		err = k.install(ctx, a, folder, say)
		if err == nil {
			if l := take(a.Version); l != nil {
				say("Starting " + a.Title + "…")
				return l, nil
			}
			err = &npm.Failure{Why: "it is not complete"}
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	for _, version := range k.installed(a) {
		if version == without || version == a.Version {
			continue
		}
		if l := take(version); l != nil {
			var failed *npm.Failure
			if errors.As(err, &failed) {
				say("The newer adapter for " + a.Title + " could not be downloaded: " + failed.Why + ". Marshal uses " + version + ".")
			} else {
				say("Marshal went back to the " + a.Title + " adapter " + version + ".")
			}
			return l, nil
		}
	}
	var known *Problem
	var failed *npm.Failure
	switch {
	case errors.As(err, &known):
		return nil, known
	case errors.As(err, &failed):
		return nil, &Problem{Text: "The adapter for " + a.Title + " could not be downloaded: " + failed.Why + "."}
	}
	return nil, &Problem{Text: "The adapter for " + a.Title + " did not start."}
}

// take holds an installed version, or returns nil when it is not there.
func (k *Keeper) take(a Adapter, version string) *Launch {
	home := k.home(a, version)
	release, err := hold(home, true)
	if err != nil {
		return nil
	}
	// It can have been removed until the moment it was held.
	program, err := entry(a, home, version)
	if err != nil {
		release()
		return nil
	}
	return &Launch{Version: version, Args: []string{program}, Release: release}
}

// install downloads the tested version beside the others. A second Marshal waits
// and then finds it there.
func (k *Keeper) install(ctx context.Context, a Adapter, folder string, say func(string)) error {
	program := k.lookPath("npm")
	if program == "" {
		return &Problem{Text: a.Title + " needs npm, which comes with Node.js, and this computer has none.", Label: "Get Node.js", Page: nodePage}
	}
	doing := "Installing"
	if len(k.installed(a)) > 0 {
		doing = "Upgrading"
	}
	say(doing + " what " + a.Title + " needs. This can take some minutes.")
	// Also while another opening or another Marshal does the work.
	quiet := goesOn(func(seconds int) {
		say(doing + " what " + a.Title + " needs, " + strconv.Itoa(seconds) + " seconds so far.")
	})
	defer quiet()
	unlock, err := lock(ctx, filepath.Join(folder, ".lock"))
	if err != nil {
		return &npm.Failure{Why: "Marshal's folder for the adapters cannot be used"}
	}
	defer unlock()
	// A folder name can itself contain glob characters.
	left, _ := os.ReadDir(folder)
	for _, old := range left {
		if old.IsDir() && strings.HasPrefix(old.Name(), staging) {
			_ = os.RemoveAll(filepath.Join(folder, old.Name()))
		}
	}
	home := k.home(a, a.Version)
	if _, err := entry(a, home, a.Version); err == nil {
		return nil
	}
	unwritable := &npm.Failure{Why: "Marshal cannot write to its folder for the adapters"}
	place, err := os.MkdirTemp(folder, staging)
	if err != nil {
		return unwritable
	}
	defer os.RemoveAll(place)
	err = npm.Install(ctx, k.Run, npm.Order{NPM: program, Package: a.Package, Version: a.Version, Folder: place, Env: k.environment()})
	if err != nil {
		return err
	}
	if _, err := entry(a, place, a.Version); err != nil {
		return &npm.Failure{Why: "it is not complete"}
	}
	_ = os.RemoveAll(home) // only a broken copy can be there
	if os.Rename(place, home) != nil {
		return unwritable
	}
	return nil
}

// Worked says that a version opened a session. The tested version then stands
// alone: older ones that nobody uses are deleted.
func (k *Keeper) Worked(engine, version string) {
	a, ok := lookup(engine)
	if !ok || a.Package == "" || version != a.Version {
		return
	}
	for _, old := range k.installed(a) {
		if old == version {
			continue
		}
		release, err := hold(k.home(a, old), false)
		if err != nil {
			continue // a conversation runs on it
		}
		_ = os.RemoveAll(k.home(a, old))
		release()
	}
}

// entry returns the program of the version installed in home, after checking
// that it is that version.
func entry(a Adapter, home, version string) (string, error) {
	home = filepath.Join(home, "node_modules", filepath.FromSlash(a.Package))
	data, err := os.ReadFile(filepath.Join(home, "package.json"))
	if err != nil {
		return "", err
	}
	var info struct {
		Name    string          `json:"name"`
		Version string          `json:"version"`
		Bin     json.RawMessage `json:"bin"`
	}
	if json.Unmarshal(data, &info) != nil || info.Name != a.Package || info.Version != version {
		return "", errors.New("it is another package")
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

// lookPath finds a program on Marshal's PATH. Relative folders are left out: they
// would mean a program from the project.
func (k *Keeper) lookPath(name string) string {
	for _, entry := range k.Env {
		list, ok := pathList(entry)
		if !ok {
			continue
		}
		for _, folder := range filepath.SplitList(list) {
			if !filepath.IsAbs(folder) {
				continue
			}
			if found, err := exec.LookPath(filepath.Join(folder, name)); err == nil {
				return found
			}
		}
	}
	return ""
}

// findNode returns the program of a Node.js that is new enough. A version manager
// can put a small program on the PATH that chooses by the folder it is started
// in, so Node.js itself is asked where it is.
func (k *Keeper) findNode(ctx context.Context, a Adapter) (string, error) {
	needs := func(has string) error {
		return &Problem{Text: a.Title + " needs Node.js " + strconv.Itoa(oldestNode) + " or newer, and " + has + ".", Label: "Get Node.js", Page: nodePage}
	}
	node := k.lookPath("node")
	if node == "" {
		return "", needs("this computer has none")
	}
	k.mu.Lock()
	found := k.node
	k.mu.Unlock()
	if info, err := os.Stat(found); found != "" && err == nil && info.Mode().IsRegular() {
		return found, nil
	}
	limited, cancel := context.WithTimeout(ctx, askLimit)
	defer cancel()
	var version, place string
	_ = k.Run(limited, node, []string{"-p", `"node " + process.versions.node + " " + process.execPath`}, k.Folder, k.environment(), func(line string) {
		if rest, ok := strings.CutPrefix(line, "node "); ok {
			version, place, _ = strings.Cut(rest, " ")
		}
	})
	if err := ctx.Err(); err != nil {
		return "", err
	}
	major, _, _ := strings.Cut(version, ".")
	switch n, err := strconv.Atoi(major); {
	case err != nil:
		return "", needs("the one on this computer did not tell its version")
	case n < oldestNode:
		return "", needs("this computer has version " + major)
	}
	if info, err := os.Stat(place); err == nil && filepath.IsAbs(place) && info.Mode().IsRegular() {
		node = place
		k.mu.Lock()
		k.node = place
		k.mu.Unlock()
	}
	return node, nil
}

// environment is what node and npm get for the work here: how to reach the
// network and npm's own settings, without the user's keys.
func (k *Keeper) environment() (out []string) {
	names := []string{
		"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "LANG",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy",
		"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS",
		"npm_config_registry", "NPM_CONFIG_REGISTRY", "npm_config_userconfig", "NPM_CONFIG_USERCONFIG", "npm_config_cache", "NPM_CONFIG_CACHE",
		"VOLTA_HOME", "NVM_DIR", "FNM_DIR", "ASDF_DATA_DIR", "MISE_DATA_DIR",
	}
	for _, entry := range k.Env {
		name, _, _ := strings.Cut(entry, "=")
		if slices.Contains(names, variable(name)) || systemVariable(name) || strings.HasPrefix(name, "XDG_") {
			out = append(out, entry)
		}
	}
	return append(out, "NO_COLOR=1")
}
