// Package detect reads what this machine is: its system, the package manager
// that installs programs on it, its sensors, and the tools Marshal can use
// with their versions. Every fact names where it was read, or says why it is
// unknown; nothing is guessed.
//
// The package changes nothing. It reads a few system files, looks programs up
// by name, and asks the caller's Runner for the read-only commands compiled
// into this file, and for no others. It starts no process itself.
package detect

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Fact is one reading. When Known is false, Value means nothing and Why says
// what stood in the way. Source is where the reading came from or was tried.
type Fact[T any] struct {
	Value  T
	Known  bool
	Source string
	Why    string
}

func known[T any](value T, source string) Fact[T] {
	return Fact[T]{Value: value, Known: true, Source: source}
}

func unknown[T any](source, why string) Fact[T] {
	return Fact[T]{Source: source, Why: why}
}

// State says whether a tool can be used here.
type State uint8

const (
	// Unknown means the check itself failed. It is never read as missing.
	Unknown State = iota
	Present
	Missing
	// NotUsed means Marshal has no use for the tool on this system.
	NotUsed
)

func (s State) String() string {
	switch s {
	case Present:
		return "present"
	case Missing:
		return "missing"
	case NotUsed:
		return "not used"
	default:
		return "unknown"
	}
}

// Tool is one program from Specs as found on this machine.
type Tool struct {
	ID    string
	State State
	// Why explains Missing and Unknown.
	Why string
	// Path is the absolute path of a present tool. It may lie in the user's
	// home, so it is for starting the tool and is left out of JSON.
	Path    string `json:"-"`
	Version Fact[string]
}

// Sensor is one hardware monitoring chip the kernel offers.
type Sensor struct {
	Chip string
	// Temperature reports that the chip has at least one temperature input.
	Temperature bool
}

// Measured carries sizes the caller has already measured. This package has no
// second reader for them; a field left empty is reported as unknown.
type Measured struct {
	CPUs        Fact[int]
	MemoryBytes Fact[uint64]
	GPUs        Fact[[]string]
}

// Rights is how the current user may run a system package manager.
type Rights string

const (
	RightsRoot Rights = "root" // the user is root
	RightsSudo Rights = "sudo" // sudo is on PATH
)

// Facts is one look at the machine. It is a plain value: detect again after an
// install or a sign-in instead of changing it.
type Facts struct {
	At time.Time

	OS      Fact[string] // "linux" or "darwin", as Go names them
	Arch    Fact[string]
	Version Fact[string] // of the distribution, or of macOS
	Distro  Fact[string] // os-release ID; Linux only

	// Managers lists the known package managers on PATH. Manager is the one
	// that installs programs on this system.
	Managers Fact[[]string]
	Manager  Fact[string]
	Rights   Fact[Rights]

	Sensors  Fact[[]Sensor]
	Measured Measured

	// Tools holds one entry per row of Specs, in that order.
	Tools []Tool
}

// Tool returns the entry for a tool ID.
func (f Facts) Tool(id string) (Tool, bool) {
	for _, tool := range f.Tools {
		if tool.ID == id {
			return tool, true
		}
	}
	return Tool{}, false
}

// Runner runs one read-only command and returns its standard output. It must
// stop the command when ctx ends, must not go through a shell, and returns an
// *exec.ExitError when the command ran and failed.
type Runner func(ctx context.Context, path string, args ...string) (string, error)

// Host is where the facts are read from. ThisHost fills it for the running
// machine; tests fill it from fixtures.
type Host struct {
	OS, Arch string
	UID      int
	// Root is the root of the file system.
	Root fs.FS
	// Look finds a program by name. An error that matches exec.ErrNotFound
	// means the program is missing; any other error leaves it unknown.
	Look func(name string) (string, error)
	// Run may be nil: then no command runs and versions stay unknown.
	Run      Runner
	Now      func() time.Time
	Measured Measured
}

// ThisHost describes the running machine. The caller supplies the Runner,
// because starting processes is not this layer's work.
func ThisHost(run Runner) Host {
	return Host{
		OS: runtime.GOOS, Arch: runtime.GOARCH, UID: os.Getuid(),
		Root: os.DirFS("/"), Look: exec.LookPath, Run: run, Now: time.Now,
	}
}

// probeTimeout bounds one command. A provider's command line can take seconds
// to answer on a busy machine.
const probeTimeout = 10 * time.Second

// Spec is how one tool is recognised.
type Spec struct {
	ID     string
	Binary string
	// Fixed is the only accepted location of a tool that is part of the
	// system. Such a tool is not searched for on PATH.
	Fixed string
	// Systems lists where Marshal uses the tool.
	Systems []string
	// VersionArgs is the one command ever asked of the tool. Empty means the
	// tool has no version of its own.
	VersionArgs []string

	version *regexp.Regexp
}

const number = `([0-9]+(?:\.[0-9]+)+)`

// specs is compiled and never extended at run time. The patterns match a whole
// line, so an unfamiliar answer gives an unknown version, not a wrong one.
var specs = []Spec{
	{ID: "git", Binary: "git", Systems: []string{"linux", "darwin"}, VersionArgs: []string{"--version"},
		version: regexp.MustCompile(`^git version ` + number + `(?:[ .-].*)?$`)},
	{ID: "claude", Binary: "claude", Systems: []string{"linux", "darwin"}, VersionArgs: []string{"--version"},
		version: regexp.MustCompile(`^` + number + ` \(Claude Code\)$`)},
	{ID: "codex", Binary: "codex", Systems: []string{"linux", "darwin"}, VersionArgs: []string{"--version"},
		version: regexp.MustCompile(`^codex-cli ` + number + `$`)},
	{ID: "agy", Binary: "agy", Systems: []string{"linux", "darwin"}, VersionArgs: []string{"--version"},
		version: regexp.MustCompile(`^` + number + `$`)},
	{ID: "opencode", Binary: "opencode", Systems: []string{"linux", "darwin"}, VersionArgs: []string{"--version"},
		version: regexp.MustCompile(`^(?:opencode v)?` + number + `$`)},
	{ID: "bubblewrap", Binary: "bwrap", Systems: []string{"linux"}, VersionArgs: []string{"--version"},
		version: regexp.MustCompile(`^bubblewrap ` + number + `$`)},
	{ID: "lm-sensors", Binary: "sensors", Systems: []string{"linux"}, VersionArgs: []string{"--version"},
		version: regexp.MustCompile(`^sensors version ` + number + `(?: with .*)?$`)},
	{ID: "notify-send", Binary: "notify-send", Systems: []string{"linux"}, VersionArgs: []string{"--version"},
		version: regexp.MustCompile(`^notify-send ` + number + `$`)},
	{ID: "osascript", Binary: "osascript", Fixed: "/usr/bin/osascript", Systems: []string{"darwin"}},
	{ID: "notifyutil", Binary: "notifyutil", Fixed: "/usr/bin/notifyutil", Systems: []string{"darwin"}},
}

// Specs returns a copy of the compiled tool table.
func Specs() []Spec {
	out := slices.Clone(specs)
	for i := range out {
		out[i].Systems = slices.Clone(out[i].Systems)
		out[i].VersionArgs = slices.Clone(out[i].VersionArgs)
	}
	return out
}

// Detect reads the facts once. It always returns: whatever cannot be read is
// marked unknown.
func Detect(ctx context.Context, h Host) Facts {
	d := detector{ctx: ctx, Host: h}
	facts := Facts{Measured: measured(h.Measured)}
	if h.Now != nil {
		facts.At = h.Now().UTC()
	}
	facts.OS = known(h.OS, "Marshal build")
	if h.OS != "linux" && h.OS != "darwin" {
		facts.OS = unknown[string]("Marshal build", "Marshal does not support this system")
	}
	facts.Arch = known(h.Arch, "Marshal build")

	var release osRelease
	facts.Distro, facts.Version, release = d.system()
	facts.Managers, facts.Manager = d.managers(release)
	facts.Rights = d.rights()
	facts.Sensors = d.sensors()
	for _, spec := range specs {
		facts.Tools = append(facts.Tools, d.tool(spec))
	}
	return facts
}

func measured(m Measured) Measured {
	const why = "not measured"
	if !m.CPUs.Known && m.CPUs.Why == "" {
		m.CPUs.Why = why
	}
	if !m.MemoryBytes.Known && m.MemoryBytes.Why == "" {
		m.MemoryBytes.Why = why
	}
	if !m.GPUs.Known && m.GPUs.Why == "" {
		m.GPUs.Why = why
	}
	m.GPUs.Value = slices.Clone(m.GPUs.Value)
	return m
}

type detector struct {
	Host
	ctx context.Context
}

var errNoRunner = errors.New("no command may run in this check")

func (d detector) run(path string, args ...string) (string, error) {
	if d.Run == nil {
		return "", errNoRunner
	}
	ctx, cancel := context.WithTimeout(d.ctx, probeTimeout)
	defer cancel()
	out, err := d.Run(ctx, path, args...)
	if ctx.Err() != nil {
		return "", ctx.Err() // a killed command also reports an exit error
	}
	return out, err
}

// failure words a failed command without quoting its output, which may name
// paths or accounts.
func failure(err error) string {
	var exit *exec.ExitError
	switch {
	case errors.Is(err, errNoRunner):
		return errNoRunner.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "the command did not answer in time"
	case errors.Is(err, context.Canceled):
		return "the check was stopped"
	case errors.As(err, &exit):
		return "the command failed"
	default:
		return "the command could not run"
	}
}

const maxFile = 64 << 10

func (d detector) read(name string) (string, error) {
	if d.Root == nil {
		return "", fs.ErrNotExist
	}
	file, err := d.Root.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFile))
	return string(data), err
}

func (d detector) exists(name string) (bool, error) {
	if d.Root == nil {
		return false, errors.New("no file system")
	}
	_, err := fs.Stat(d.Root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

type osRelease struct {
	id, version string
	like        []string
}

var releaseWord = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

func parseRelease(text string) osRelease {
	var r osRelease
	for _, line := range strings.Split(text, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		value = strings.ToLower(strings.Trim(strings.TrimSpace(value), `"'`))
		switch key {
		case "ID":
			r.id = ""
			if releaseWord.MatchString(value) {
				r.id = value
			}
		case "VERSION_ID":
			r.version = ""
			if releaseWord.MatchString(value) {
				r.version = value
			}
		case "ID_LIKE":
			r.like = strings.Fields(value)
		}
	}
	return r
}

func (d detector) system() (distro, version Fact[string], release osRelease) {
	switch d.OS {
	case "darwin":
		const source = "sw_vers -productVersion"
		distro = unknown[string]("Marshal build", "macOS has no distribution")
		out, err := d.run("/usr/bin/sw_vers", "-productVersion")
		if err != nil {
			return distro, unknown[string](source, failure(err)), release
		}
		out = strings.TrimSpace(out)
		if !macVersion.MatchString(out) {
			return distro, unknown[string](source, notUnderstood), release
		}
		return distro, known(out, source), release
	case "linux":
		// The second file is the vendor's copy, for systems without the first.
		for _, name := range []string{"etc/os-release", "usr/lib/os-release"} {
			text, err := d.read(name)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			source := "/" + name
			if err != nil {
				const why = "the file could not be read"
				return unknown[string](source, why), unknown[string](source, why), release
			}
			release = parseRelease(text)
			distro = known(release.id, source)
			if release.id == "" {
				distro = unknown[string](source, "the file names no distribution")
			}
			version = known(release.version, source)
			if release.version == "" {
				version = unknown[string](source, "the file names no version")
			}
			return distro, version, release
		}
		const why = "this system has no os-release file"
		return unknown[string]("/etc/os-release", why), unknown[string]("/etc/os-release", why), release
	}
	const why = "Marshal does not support this system"
	return unknown[string]("Marshal build", why), unknown[string]("Marshal build", why), release
}

var macVersion = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)*$`)

const notUnderstood = "the answer was not understood"

// look finds a program by name and says why it is not usable otherwise.
func (d detector) look(name string) (string, State, string) {
	if d.Look == nil {
		return "", Unknown, "programs could not be looked up"
	}
	path, err := d.Look(name)
	switch {
	case err == nil && filepath.IsAbs(path):
		return path, Present, ""
	case errors.Is(err, exec.ErrNotFound):
		return "", Missing, name + " was not found"
	case err == nil || errors.Is(err, exec.ErrDot):
		// A program found through the current folder could be the project's.
		return "", Unknown, name + " was found only relative to the current folder"
	default:
		return "", Unknown, name + " could not be looked up"
	}
}

// managerNames are the package managers a card may name. npm counts only when
// Node.js is there to run it.
var managerNames = []string{"apt", "dnf", "pacman", "zypper", "brew", "npm"}

// familyManager maps an os-release ID to the manager of that family.
var familyManager = map[string]string{
	"debian": "apt", "ubuntu": "apt",
	"fedora": "dnf", "rhel": "dnf", "centos": "dnf",
	"arch": "pacman",
	"suse": "zypper", "opensuse": "zypper",
}

// imageBased systems carry their family's package manager, but it does not
// install programs on the running system.
var imageBased = []string{"steamos", "opensuse-microos", "opensuse-aeon", "opensuse-kalpa", "opensuse-leap-micro", "sle-micro", "sl-micro"}

func (d detector) managers(release osRelease) (Fact[[]string], Fact[string]) {
	const source = "PATH"
	states := map[string]State{}
	var found, unclear []string
	for _, name := range managerNames {
		_, state, _ := d.look(name)
		if name == "npm" && state == Present {
			_, state, _ = d.look("node")
		}
		states[name] = state
		switch state {
		case Present:
			found = append(found, name)
		case Unknown:
			unclear = append(unclear, name)
		}
	}
	list := known(found, source)
	if len(unclear) > 0 {
		list = unknown[[]string](source, strings.Join(unclear, ", ")+" could not be looked up")
	}

	// Homebrew refuses to run as root.
	brew := func(why string) Fact[string] {
		switch {
		case states["brew"] == Unknown:
			why = "brew could not be looked up"
		case states["brew"] == Present && d.UID > 0:
			return known("brew", source)
		}
		return unknown[string](source, why)
	}
	switch d.OS {
	case "darwin":
		return list, brew("Homebrew was not found, or cannot be used by this user")
	case "linux":
		name, why := d.systemManager(release)
		if name == "" {
			return list, brew(why)
		}
		switch states[name] {
		case Present:
			return list, known(name, "/etc/os-release and PATH")
		case Missing:
			return list, brew(name + ", the package manager of this distribution, was not found")
		default:
			return list, unknown[string](source, name+" could not be looked up")
		}
	}
	return list, unknown[string](source, "Marshal does not support this system")
}

// systemManager names the manager the distribution itself says it belongs to.
// Finding some manager on PATH is not enough: it may belong to another system.
func (d detector) systemManager(release osRelease) (name, why string) {
	ostree, err := d.exists("run/ostree-booted")
	if err != nil {
		return "", "it is not known whether programs can be installed on this system"
	}
	if ostree || slices.Contains(imageBased, release.id) {
		return "", "this system is updated as a whole image, so its package manager does not add programs"
	}
	if name := familyManager[release.id]; name != "" {
		return name, ""
	}
	for _, like := range release.like {
		next := familyManager[like]
		if name != "" && next != "" && next != name {
			return "", "the distribution names two different families"
		}
		if next != "" {
			name = next
		}
	}
	if name == "" {
		return "", "the package manager of this distribution is not known"
	}
	return name, ""
}

func (d detector) rights() Fact[Rights] {
	switch {
	case d.UID == 0:
		return known(RightsRoot, "user ID")
	case d.UID < 0:
		return unknown[Rights]("user ID", "this system has no user IDs")
	}
	if _, state, why := d.look("sudo"); state != Present {
		return unknown[Rights]("PATH", why)
	}
	return known(RightsSudo, "PATH")
}

var temperatureInput = regexp.MustCompile(`^temp[0-9]+_input$`)

func (d detector) sensors() Fact[[]Sensor] {
	const dir = "sys/class/hwmon"
	const source = "/" + dir
	if d.OS != "linux" {
		return unknown[[]Sensor]("", "this system does not list its sensors in files")
	}
	if d.Root == nil {
		return unknown[[]Sensor](source, "the list could not be read")
	}
	entries, err := fs.ReadDir(d.Root, dir)
	if err != nil {
		return unknown[[]Sensor](source, "the list could not be read")
	}
	var found []Sensor
	for _, entry := range entries {
		chip, err := d.read(dir + "/" + entry.Name() + "/name")
		chip = strings.TrimSpace(chip)
		if err != nil || chip == "" {
			continue
		}
		sensor := Sensor{Chip: chip}
		// A chip that cannot be listed offers nothing that can be read.
		inputs, _ := fs.ReadDir(d.Root, dir+"/"+entry.Name())
		for _, input := range inputs {
			if temperatureInput.MatchString(input.Name()) {
				sensor.Temperature = true
				break
			}
		}
		found = append(found, sensor)
	}
	return known(found, source)
}

func (d detector) tool(spec Spec) Tool {
	tool := Tool{ID: spec.ID}
	if !slices.Contains(spec.Systems, d.OS) {
		tool.State, tool.Why = NotUsed, "not used on this system"
		tool.Version = unknown[string]("", tool.Why)
		return tool
	}
	if spec.Fixed != "" {
		there, err := d.exists(strings.TrimPrefix(spec.Fixed, "/"))
		switch {
		case err != nil:
			tool.State, tool.Why = Unknown, spec.Binary+" could not be looked up"
		case there:
			tool.State, tool.Path = Present, spec.Fixed
		default:
			tool.State, tool.Why = Missing, spec.Binary+" was not found"
		}
	} else {
		tool.Path, tool.State, tool.Why = d.look(spec.Binary)
	}
	if tool.State == Present && spec.ID == "git" && d.OS == "darwin" && tool.Path == appleGit {
		tool.State, tool.Why = d.appleGit()
	}
	if tool.State != Present {
		tool.Path = ""
		tool.Version = unknown[string]("", tool.Why)
		return tool
	}
	if len(spec.VersionArgs) == 0 {
		tool.Version = unknown[string]("", "the tool has no version of its own")
		return tool
	}
	source := spec.Binary + " " + strings.Join(spec.VersionArgs, " ")
	out, err := d.run(tool.Path, spec.VersionArgs...)
	if err != nil {
		tool.Version = unknown[string](source, failure(err))
		return tool
	}
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	match := spec.version.FindStringSubmatch(strings.TrimSpace(line))
	if match == nil {
		tool.Version = unknown[string](source, notUnderstood)
		return tool
	}
	tool.Version = known(match[1], source)
	return tool
}

const appleGit = "/usr/bin/git"

// appleGit checks the git that every Mac has. Without Apple's developer tools
// it is only a stand-in, and running it opens an install window. So the tools
// are checked first, and the stand-in is never run.
func (d detector) appleGit() (State, string) {
	_, err := d.run("/usr/bin/xcode-select", "-p")
	var exit *exec.ExitError
	switch {
	case err == nil:
		return Present, ""
	case errors.As(err, &exit):
		return Missing, "Apple's developer tools, which contain Git, are not installed"
	default:
		return Unknown, "it is not known whether Apple's developer tools are installed: " + failure(err)
	}
}
