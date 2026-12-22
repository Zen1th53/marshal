package detect

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// The os-release texts are written by hand after the distributions' own files
// and keep only the lines that matter.
var syntheticRelease = map[string]string{
	"ubuntu":     "PRETTY_NAME=\"Ubuntu 24.04.3 LTS\"\nNAME=\"Ubuntu\"\nVERSION_ID=\"24.04\"\nID=ubuntu\nID_LIKE=debian\n",
	"debian":     "ID=debian\nVERSION_ID=\"13\"\n",
	"mint":       "ID=linuxmint\nID_LIKE=\"ubuntu debian\"\nVERSION_ID=\"22\"\n",
	"fedora":     "ID=fedora\nVERSION_ID=43\n",
	"rocky":      "ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\nVERSION_ID=\"10.0\"\n",
	"arch":       "ID=arch\nBUILD_ID=rolling\n",
	"manjaro":    "ID=manjaro\nID_LIKE=arch\n",
	"tumbleweed": "ID=\"opensuse-tumbleweed\"\nID_LIKE=\"opensuse suse\"\nVERSION_ID=\"20261220\"\n",
	"microos":    "ID=\"opensuse-microos\"\nID_LIKE=\"suse opensuse opensuse-tumbleweed\"\n",
	"steamos":    "ID=steamos\nID_LIKE=arch\nVERSION_ID=3.7\n",
	"nixos":      "ID=nixos\nVERSION_ID=\"25.11\"\n",
	"mixed":      "ID=mixed\nID_LIKE=\"debian fedora\"\n",
	"nameless":   "PRETTY_NAME=\"Something\"\n",
	"hostile":    "ID=\"debian; rm -rf /\"\nVERSION_ID=\"$(id)\"\n",
}

func syntheticRoot(release string) fstest.MapFS {
	return fstest.MapFS{"etc/os-release": {Data: []byte(syntheticRelease[release])}}
}

// syntheticOutput answers every fixed command the way the real programs word
// their answer.
var syntheticOutput = map[string]string{
	"/usr/bin/sw_vers -productVersion": "27.0.1\n",
	"/usr/bin/xcode-select -p":         "/Library/Developer/CommandLineTools\n",
	"/usr/bin/git --version":           "git version 2.54.0 (Apple Git-157)\n",
	"/bin/git --version":               "git version 2.47.3\n",
	"/bin/claude --version":            "2.1.354 (Claude Code)\n",
	"/bin/codex --version":             "codex-cli 0.177.4\n",
	"/bin/agy --version":               "1.5.10\n",
	"/bin/opencode --version":          "1.4.2\n",
	"/bin/bwrap --version":             "bubblewrap 0.12.0\n",
	"/bin/sensors --version":           "sensors version 3.6.2 with libsensors version 3.6.2\n",
	"/bin/notify-send --version":       "notify-send 0.8.6\n",
}

type recorder struct {
	calls  []string
	answer map[string]string
	fail   map[string]error
}

func (r *recorder) run(ctx context.Context, path string, args ...string) (string, error) {
	call := strings.Join(append([]string{path}, args...), " ")
	r.calls = append(r.calls, call)
	if err := r.fail[call]; err != nil {
		return r.answer[call], err
	}
	out, ok := r.answer[call]
	if !ok {
		return "", errors.New("unexpected command: " + call)
	}
	return out, nil
}

// onPath finds the named programs in /bin and nothing else.
func onPath(names string) func(string) (string, error) {
	return func(name string) (string, error) {
		if slices.Contains(strings.Fields(names), name) {
			return "/bin/" + name, nil
		}
		return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
	}
}

func syntheticHost(goos string, root fs.FS, programs string, run Runner) Host {
	return Host{OS: goos, Arch: "arm64", UID: 1000, Root: root, Look: onPath(programs), Run: run,
		Now: func() time.Time { return time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC) }}
}

func TestDistributionAndPackageManager(t *testing.T) {
	const image = "this system is updated as a whole image, so its package manager does not add programs"
	const all = "apt dnf pacman zypper brew npm node sudo"
	for _, tt := range []struct {
		release, programs        string
		uid                      int
		distro, version, manager string
		why                      string // why the manager is unknown
	}{
		{"ubuntu", all, 1000, "ubuntu", "24.04", "apt", ""},
		{"debian", all, 1000, "debian", "13", "apt", ""},
		{"mint", all, 1000, "linuxmint", "22", "apt", ""},
		{"fedora", all, 1000, "fedora", "43", "dnf", ""},
		{"rocky", all, 1000, "rocky", "10.0", "dnf", ""},
		{"arch", all, 1000, "arch", "", "pacman", ""},
		{"manjaro", all, 1000, "manjaro", "", "pacman", ""},
		{"tumbleweed", all, 1000, "opensuse-tumbleweed", "20261220", "zypper", ""},

		// Another system's manager on PATH is never taken instead.
		{"ubuntu", "pacman dnf zypper", 1000, "ubuntu", "24.04", "", "apt, the package manager of this distribution, was not found"},
		{"nixos", "apt dnf pacman zypper", 1000, "nixos", "25.11", "", "the package manager of this distribution is not known"},
		{"nameless", "apt", 1000, "", "", "", "the package manager of this distribution is not known"},
		{"hostile", "apt", 1000, "", "", "", "the package manager of this distribution is not known"},
		{"mixed", "apt dnf", 1000, "mixed", "", "", "the distribution names two different families"},
		{"steamos", "pacman", 1000, "steamos", "3.7", "", image},
		{"microos", "zypper", 1000, "opensuse-microos", "", "", image},

		// Homebrew works beside any distribution, but not for root.
		{"nixos", "apt brew", 1000, "nixos", "25.11", "brew", ""},
		{"steamos", "pacman brew", 1000, "steamos", "3.7", "brew", ""},
		{"nixos", "brew", 0, "nixos", "25.11", "", "the package manager of this distribution is not known"},
	} {
		h := syntheticHost("linux", syntheticRoot(tt.release), tt.programs, nil)
		h.UID = tt.uid
		f := Detect(context.Background(), h)
		if f.Distro.Value != tt.distro || f.Distro.Known != (tt.distro != "") ||
			f.Version.Value != tt.version || f.Version.Known != (tt.version != "") {
			t.Errorf("%s: distro %+v, version %+v", tt.release, f.Distro, f.Version)
		}
		if f.Manager.Value != tt.manager || f.Manager.Known != (tt.manager != "") || f.Manager.Why != tt.why {
			t.Errorf("%s with %q: manager %+v", tt.release, tt.programs, f.Manager)
		}
	}
}

func TestImageBasedSystemByMarker(t *testing.T) {
	root := syntheticRoot("fedora")
	root["run/ostree-booted"] = &fstest.MapFile{}
	f := Detect(context.Background(), syntheticHost("linux", root, "dnf sudo", nil))
	if f.Manager.Known || !strings.Contains(f.Manager.Why, "whole image") {
		t.Fatalf("manager %+v", f.Manager)
	}
}

type brokenFile struct {
	fstest.MapFS
	name string
}

func (b brokenFile) Open(name string) (fs.File, error) {
	if name == b.name {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return b.MapFS.Open(name)
}

func TestReleaseFileFallback(t *testing.T) {
	vendor := fstest.MapFS{"usr/lib/os-release": {Data: []byte(syntheticRelease["debian"])}}
	f := Detect(context.Background(), syntheticHost("linux", vendor, "", nil))
	if f.Distro.Value != "debian" || f.Distro.Source != "/usr/lib/os-release" {
		t.Errorf("vendor copy: %+v", f.Distro)
	}
	f = Detect(context.Background(), syntheticHost("linux", fstest.MapFS{}, "apt", nil))
	if f.Distro.Known || f.Manager.Known || f.Distro.Why != "this system has no os-release file" {
		t.Errorf("no file: %+v, manager %+v", f.Distro, f.Manager)
	}
	broken := brokenFile{vendor, "etc/os-release"}
	f = Detect(context.Background(), syntheticHost("linux", broken, "apt", nil))
	if f.Distro.Known || f.Distro.Why != "the file could not be read" {
		t.Errorf("unreadable file: %+v", f.Distro)
	}
}

func TestMac(t *testing.T) {
	r := &recorder{answer: syntheticOutput}
	f := Detect(context.Background(), syntheticHost("darwin", fstest.MapFS{}, "brew npm node", r.run))
	if f.OS.Value != "darwin" || f.Version != known("27.0.1", "sw_vers -productVersion") || f.Distro.Known {
		t.Errorf("system %+v %+v %+v", f.OS, f.Version, f.Distro)
	}
	if f.Manager != known("brew", "PATH") || !slices.Equal(f.Managers.Value, []string{"brew", "npm"}) {
		t.Errorf("managers %+v %+v", f.Managers, f.Manager)
	}
	f = Detect(context.Background(), syntheticHost("darwin", fstest.MapFS{}, "apt", r.run))
	if f.Manager.Known {
		t.Errorf("without Homebrew: %+v", f.Manager)
	}
	r = &recorder{answer: map[string]string{"/usr/bin/sw_vers -productVersion": "ProductVersion unavailable"}}
	f = Detect(context.Background(), syntheticHost("darwin", fstest.MapFS{}, "", r.run))
	if f.Version.Known || f.Version.Why != notUnderstood {
		t.Errorf("odd version: %+v", f.Version)
	}
}

func TestUnsupportedSystem(t *testing.T) {
	r := &recorder{}
	f := Detect(context.Background(), syntheticHost("windows", fstest.MapFS{}, "git apt brew claude", r.run))
	if f.OS.Known || f.Manager.Known || len(r.calls) != 0 {
		t.Errorf("facts %+v, calls %q", f, r.calls)
	}
	for _, tool := range f.Tools {
		if tool.State != NotUsed {
			t.Errorf("%s is %s", tool.ID, tool.State)
		}
	}
}

// The whole set of commands is written out here, so any new or changed one
// has to be added to this list by hand.
func TestOnlyFixedReadOnlyCommandsAreAsked(t *testing.T) {
	providers := []string{"/bin/claude --version", "/bin/codex --version", "/bin/agy --version", "/bin/opencode --version"}
	everything := "git claude codex agy opencode bwrap sensors notify-send osascript notifyutil " +
		"apt dnf pacman zypper brew npm node sudo"
	macFiles := fstest.MapFS{"usr/bin/osascript": {}, "usr/bin/notifyutil": {}}
	macLook := func(name string) (string, error) {
		if name == "git" {
			return "/usr/bin/git", nil
		}
		return onPath(everything)(name)
	}
	noTools := &exec.ExitError{}

	for _, tt := range []struct {
		name string
		host Host
		fail map[string]error
		want []string
	}{
		{name: "linux with everything", host: syntheticHost("linux", syntheticRoot("ubuntu"), everything, nil),
			want: slices.Concat([]string{"/bin/git --version"}, providers,
				[]string{"/bin/bwrap --version", "/bin/sensors --version", "/bin/notify-send --version"})},
		{name: "linux with nothing", host: syntheticHost("linux", syntheticRoot("ubuntu"), "", nil)},
		{name: "mac with everything", host: func() Host {
			h := syntheticHost("darwin", macFiles, "", nil)
			h.Look = macLook
			return h
		}(), want: slices.Concat([]string{"/usr/bin/sw_vers -productVersion", "/usr/bin/xcode-select -p", "/usr/bin/git --version"}, providers)},
		{name: "mac with another git", host: syntheticHost("darwin", macFiles, "git", nil),
			want: []string{"/usr/bin/sw_vers -productVersion", "/bin/git --version"}},
		// Running Apple's stand-in would open an install window.
		{name: "mac without developer tools", host: func() Host {
			h := syntheticHost("darwin", macFiles, "", nil)
			h.Look = func(name string) (string, error) {
				if name == "git" {
					return "/usr/bin/git", nil
				}
				return "", exec.ErrNotFound
			}
			return h
		}(), fail: map[string]error{"/usr/bin/xcode-select -p": noTools},
			want: []string{"/usr/bin/sw_vers -productVersion", "/usr/bin/xcode-select -p"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := &recorder{answer: syntheticOutput, fail: tt.fail}
			tt.host.Run = r.run
			Detect(context.Background(), tt.host)
			if !slices.Equal(r.calls, tt.want) {
				t.Fatalf("commands\n got %q\nwant %q", r.calls, tt.want)
			}
		})
	}
}

func TestAppleGit(t *testing.T) {
	const check = "/usr/bin/xcode-select -p"
	for _, tt := range []struct {
		fail  error
		state State
	}{
		{nil, Present},
		{&exec.ExitError{}, Missing},
		{errors.New("cannot start"), Unknown},
		{context.DeadlineExceeded, Unknown},
	} {
		r := &recorder{answer: syntheticOutput, fail: map[string]error{check: tt.fail}}
		h := syntheticHost("darwin", fstest.MapFS{}, "", r.run)
		h.Look = func(string) (string, error) { return "/usr/bin/git", nil }
		git, _ := Detect(context.Background(), h).Tool("git")
		if git.State != tt.state || git.Version.Known != (tt.state == Present) || (git.Path != "") != (tt.state == Present) {
			t.Errorf("%v: %+v", tt.fail, git)
		}
	}
}

func TestToolVersions(t *testing.T) {
	want := map[string]string{"git": "2.47.3", "claude": "2.1.354", "codex": "0.177.4", "agy": "1.5.10",
		"opencode": "1.4.2", "bubblewrap": "0.12.0", "lm-sensors": "3.6.2", "notify-send": "0.8.6"}
	r := &recorder{answer: syntheticOutput}
	h := syntheticHost("linux", syntheticRoot("debian"), "git claude codex agy opencode bwrap sensors notify-send", r.run)
	f := Detect(context.Background(), h)
	for id, version := range want {
		if tool, ok := f.Tool(id); !ok || tool.State != Present || tool.Version.Value != version {
			t.Errorf("%s: %+v", id, tool)
		}
	}
	for _, id := range []string{"osascript", "notifyutil"} {
		if tool, _ := f.Tool(id); tool.State != NotUsed {
			t.Errorf("%s: %+v", id, tool)
		}
	}

	// Older OpenCode releases print the number alone, newer ones their name too.
	r = &recorder{answer: map[string]string{"/bin/opencode --version": "opencode v2.4.1\n"}}
	f = Detect(context.Background(), syntheticHost("linux", syntheticRoot("debian"), "opencode", r.run))
	if tool, _ := f.Tool("opencode"); tool.Version.Value != "2.4.1" {
		t.Errorf("opencode: %+v", tool)
	}

	// A present tool stays present when its version cannot be read, and what
	// it printed is not repeated.
	const secret = "someone@example.test"
	for name, tt := range map[string]struct {
		out  string
		fail error
		why  string
	}{
		"empty":          {"", nil, notUnderstood},
		"other wording":  {"Codex, version 0.177.4", nil, notUnderstood},
		"text after":     {"codex-cli 0.177.4 " + secret, nil, notUnderstood},
		"not a number":   {"codex-cli next", nil, notUnderstood},
		"notice first":   {"update available\ncodex-cli 0.177.4", nil, notUnderstood},
		"failed":         {secret, &exec.ExitError{Stderr: []byte(secret)}, "the command failed"},
		"cannot start":   {"", errors.New(secret), "the command could not run"},
		"did not answer": {"", context.DeadlineExceeded, "the command did not answer in time"},
	} {
		const call = "/bin/codex --version"
		r := &recorder{answer: map[string]string{call: tt.out}, fail: map[string]error{call: tt.fail}}
		f := Detect(context.Background(), syntheticHost("linux", syntheticRoot("debian"), "codex", r.run))
		tool, _ := f.Tool("codex")
		if tool.State != Present || tool.Version != unknown[string]("codex --version", tt.why) {
			t.Errorf("%s: %+v", name, tool)
		}
	}
}

func TestCommandsAreBounded(t *testing.T) {
	h := syntheticHost("linux", syntheticRoot("debian"), "git", func(ctx context.Context, _ string, _ ...string) (string, error) {
		if at, ok := ctx.Deadline(); !ok || time.Until(at) > probeTimeout {
			t.Errorf("deadline %v, %v", at, ok)
		}
		return "git version 2.47.3", nil
	})
	Detect(context.Background(), h)

	ctx, cancel := context.WithCancel(context.Background())
	h.Run = func(context.Context, string, ...string) (string, error) {
		cancel()
		return "", &exec.ExitError{} // what a killed command reports
	}
	git, _ := Detect(ctx, h).Tool("git")
	if git.State != Present || git.Version.Why != "the check was stopped" {
		t.Errorf("stopped check: %+v", git)
	}

	h.Run = nil
	git, _ = Detect(context.Background(), h).Tool("git")
	if git.State != Present || git.Version.Why != errNoRunner.Error() {
		t.Errorf("no runner: %+v", git)
	}
}

// Only a clear "not found" counts as missing.
func TestFailedLookupIsUnknown(t *testing.T) {
	for name, tt := range map[string]struct {
		path  string
		err   error
		state State
	}{
		"found":           {"/opt/tool", nil, Present},
		"not found":       {"", &exec.Error{Name: "x", Err: exec.ErrNotFound}, Missing},
		"relative path":   {"bin/tool", nil, Unknown},
		"current folder":  {"./tool", &exec.Error{Name: "x", Err: exec.ErrDot}, Unknown},
		"other error":     {"", fs.ErrPermission, Unknown},
		"path with error": {"/opt/tool", fs.ErrPermission, Unknown},
	} {
		h := syntheticHost("linux", syntheticRoot("debian"), "", nil)
		h.Look = func(string) (string, error) { return tt.path, tt.err }
		f := Detect(context.Background(), h)
		tool, _ := f.Tool("claude")
		if tool.State != tt.state || (tool.Path != "") != (tt.state == Present) || (tool.Why == "") != (tt.state == Present) {
			t.Errorf("%s: %+v", name, tool)
		}
		if f.Managers.Known != (tt.state != Unknown) || f.Manager.Known != (tt.state == Present) || f.Rights.Known != (tt.state == Present) {
			t.Errorf("%s: managers %+v %+v, rights %+v", name, f.Managers, f.Manager, f.Rights)
		}
	}
}

func TestRights(t *testing.T) {
	for _, tt := range []struct {
		uid      int
		programs string
		want     Rights
		why      string
	}{
		{0, "", RightsRoot, ""},
		{1000, "sudo", RightsSudo, ""},
		{1000, "", "", "sudo was not found"},
		{-1, "sudo", "", "this system has no user IDs"},
	} {
		h := syntheticHost("linux", syntheticRoot("debian"), tt.programs, nil)
		h.UID = tt.uid
		if got := Detect(context.Background(), h).Rights; got.Value != tt.want || got.Known != (tt.want != "") || got.Why != tt.why {
			t.Errorf("%d %q: %+v", tt.uid, tt.programs, got)
		}
	}
}

func TestSensors(t *testing.T) {
	root := syntheticRoot("debian")
	for name, text := range map[string]string{
		"hwmon0/name": "coretemp\n", "hwmon0/temp1_input": "51000\n",
		"hwmon1/name": "nct6798\n", "hwmon1/fan1_input": "900\n", "hwmon1/temp_input": "1\n",
		"hwmon2/temp1_input": "40000\n", // no name: not counted
	} {
		root["sys/class/hwmon/"+name] = &fstest.MapFile{Data: []byte(text)}
	}
	got := Detect(context.Background(), syntheticHost("linux", root, "", nil)).Sensors
	if want := []Sensor{{"coretemp", true}, {"nct6798", false}}; !got.Known || !slices.Equal(got.Value, want) {
		t.Errorf("sensors %+v", got)
	}
	empty := syntheticRoot("debian")
	empty["sys/class/hwmon"] = &fstest.MapFile{Mode: fs.ModeDir | 0o755}
	if got := Detect(context.Background(), syntheticHost("linux", empty, "", nil)).Sensors; !got.Known || len(got.Value) != 0 {
		t.Errorf("no chips: %+v", got)
	}
	if got := Detect(context.Background(), syntheticHost("linux", syntheticRoot("debian"), "", nil)).Sensors; got.Known || got.Why == "" {
		t.Errorf("no list: %+v", got)
	}
}

func TestMeasuredValuesComeFromTheCaller(t *testing.T) {
	h := syntheticHost("linux", syntheticRoot("debian"), "", nil)
	gpus := []string{"synthetic GPU"}
	h.Measured = Measured{CPUs: known(8, "caller"), GPUs: known(gpus, "caller")}
	f := Detect(context.Background(), h)
	gpus[0] = "changed"
	if f.Measured.CPUs != known(8, "caller") || f.Measured.GPUs.Value[0] != "synthetic GPU" {
		t.Errorf("measured %+v", f.Measured)
	}
	if f.Measured.MemoryBytes.Known || f.Measured.MemoryBytes.Why != "not measured" {
		t.Errorf("memory %+v", f.Measured.MemoryBytes)
	}
	if !f.At.Equal(h.Now()) {
		t.Errorf("time %v", f.At)
	}
}

func TestSpecsAreCopies(t *testing.T) {
	changed := Specs()
	changed[0].Binary, changed[0].VersionArgs[0], changed[0].Systems[0] = "other", "--install", "other"
	if spec := Specs()[0]; spec.Binary != "git" || spec.VersionArgs[0] != "--version" || spec.Systems[0] != "linux" {
		t.Fatalf("the compiled table was changed: %+v", spec)
	}
}

func TestHostWithoutReadersIsAllUnknown(t *testing.T) {
	f := Detect(context.Background(), Host{OS: "linux", UID: 1000})
	if f.Distro.Known || f.Managers.Known || f.Manager.Known || f.Sensors.Known || f.Rights.Known {
		t.Errorf("facts %+v", f)
	}
}

// Real files and a real PATH, but no command: the runner only records.
func TestThisMachine(t *testing.T) {
	r := &recorder{}
	f := Detect(context.Background(), ThisHost(r.run))
	if f.OS.Value != runtime.GOOS || f.Arch.Value != runtime.GOARCH || f.At.IsZero() || !f.Managers.Known {
		t.Errorf("facts %+v", f)
	}
	if runtime.GOOS == "linux" && !f.Distro.Known {
		t.Errorf("distribution %+v", f.Distro)
	}
	for _, call := range r.calls {
		if !strings.HasSuffix(call, " --version") && call != "/usr/bin/sw_vers -productVersion" && call != "/usr/bin/xcode-select -p" {
			t.Errorf("asked for %q", call)
		}
	}
}

// The AI layer starts no process and writes no file: its shipped code may use
// only these names from the packages that could.
func TestLayerCannotStartOrWriteAnything(t *testing.T) {
	allowed := map[string][]string{
		"os":      {"DirFS", "Getuid"},
		"os/exec": {"ErrDot", "ErrNotFound", "ExitError", "LookPath"},
	}
	safe := []string{"context", "errors", "io", "io/fs", "path/filepath", "regexp", "runtime", "slices", "strings", "time",
		"github.com/Zen1th53/marshal/internal/autolayer/detect"}
	used := map[string][]string{}
	for _, dir := range []string{".", "../cards"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			names := map[string]string{}
			for _, spec := range file.Imports {
				path, _ := strconv.Unquote(spec.Path.Value)
				if spec.Name != nil {
					t.Errorf("%s renames the import %s", name, path)
				}
				if allowed[path] == nil && !slices.Contains(safe, path) {
					t.Errorf("%s imports %s", name, path)
				}
				names[path[strings.LastIndex(path, "/")+1:]] = path
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if selector, ok := n.(*ast.SelectorExpr); ok {
					if pkg, ok := selector.X.(*ast.Ident); ok && allowed[names[pkg.Name]] != nil {
						path := names[pkg.Name]
						used[path] = append(used[path], selector.Sel.Name)
					}
				}
				return true
			})
		}
	}
	for path := range allowed {
		slices.Sort(used[path])
		used[path] = slices.Compact(used[path])
	}
	if !reflect.DeepEqual(used, allowed) {
		t.Errorf("used %v, allowed %v", used, allowed)
	}
}
