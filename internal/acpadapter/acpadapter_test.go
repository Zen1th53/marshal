//go:build linux || darwin

package acpadapter

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// The variable makes the test program a second Marshal that launches Codex.
const secondMarshal = "MARSHAL_TEST_ADAPTER_ROOT"

// network answers as a registry that lists nothing: npm is only started when
// something answers there.
var network string

func TestMain(m *testing.M) {
	if root := os.Getenv(secondMarshal); root != "" {
		w := &world{root: root}
		l, err := w.open(os.Getenv(RegistryEnv)).Launch(context.Background(), Codex, Options{})
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		if err := l.Confirm(); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		fmt.Println(l.Version)
		os.Exit(0)
	}
	server := httptest.NewServer(http.NotFoundHandler())
	network = server.URL
	code := m.Run()
	server.Close()
	os.Exit(code)
}

// world is a machine with stand-ins for node, npm and the provider programs.
// Its PATH holds nothing else.
type world struct {
	t    *testing.T
	root string
	*Manager
}

// npm writes down how it was called. Files in the root change what it does:
// "npm-fails" is printed before it fails, "npm-hangs" stops it half-way,
// "npm-slow" delays it, and "dead-VERSION" makes a version that never answers.
// While "setup-broken" is there, every version refuses the first question with
// that text, as when the provider does not like the user's settings;
// "refuses-VERSION" does it for one version, "mute-VERSION" says nothing and
// "other-VERSION" speaks another protocol.
const standInNPM = `#!/bin/sh
PATH=/usr/bin:/bin
root=ROOT
echo "$PWD|$*" >> "$root/npm.log"
[ -f "$root/npm-fails" ] && { cat "$root/npm-fails" >&2; exit 1; }
prefix=$3
for spec; do :; done
version=${spec##*@}
name=${spec%@*}
home="$prefix/node_modules/$name"
mkdir -p "$home/dist"
[ -f "$root/npm-hangs" ] && { echo $$ > "$root/npm.pid"; sleep 60; }
[ -f "$root/npm-slow" ] && sleep 0.5
[ -f "$root/npm-lies" ] && version=9.9.9
echo "added 1 package"
echo "npm notice New major version of npm available! 10.9.9 -> 11.0.0" >&2
printf '{"name":"%s","version":"%s","bin":{"%s":"dist/index.js"}}' "$name" "$version" "${name##*/}" > "$home/package.json"
if [ -f "$root/dead-$version" ]; then
	echo 'exit 3' > "$home/dist/index.js"
else
	printf "root='%s'\nversion=%s\n" "$root" "$version" > "$home/dist/index.js"
	cat >> "$home/dist/index.js" <<'END'
read -r line
echo "$version" >> "$root/asked.log"
[ -f "$root/mute-$version" ] && { read -r line; exit 0; }
[ -f "$root/other-$version" ] && { echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":2}}'; read -r line; }
for refusal in "$root/setup-broken" "$root/refuses-$version"; do
	[ -f "$refusal" ] || continue
	IFS= read -r text < "$refusal" || :
	printf '{"jsonrpc":"2.0","id":1,"error":{"code":1001,"message":"%s"}}\n' "$text"
	read -r line
done
case "$line" in *'"method":"initialize"'*) ;; *) exit 4 ;; esac
[ -n "$CODEX_PATH$CLAUDE_CODE_EXECUTABLE" ] || exit 5
echo 'a line that is no message'
echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}'
read -r line
END
fi
`

func newWorld(t *testing.T) *world {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir()) // a program sees its real folder
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, root: root}
	w.program("node", `case "$1" in --version) echo v22.4.1 ;; -p) exit 1 ;; *) exec /bin/sh "$@" ;; esac`)
	w.program("codex", "echo codex-cli 0.166.0")
	w.program("claude", "echo '2.1.327 (Claude Code)'")
	w.write("bin/npm", strings.ReplaceAll(standInNPM, "ROOT", "'"+w.root+"'"))
	w.Manager = w.open(network)
	return w
}

func (w *world) open(registry string) *Manager {
	return newManager(filepath.Join(w.root, "adapters"), registry, "1.2.3",
		[]string{"PATH=" + filepath.Join(w.root, "bin"), "HOME=" + w.root, "GITHUB_TOKEN=secret"})
}

func (w *world) write(name, text string) {
	w.t.Helper()
	path := filepath.Join(w.root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) program(name, body string) { w.write("bin/"+name, "#!/bin/sh\n"+body+"\n") }

func (w *world) remove(name string) {
	w.t.Helper()
	if err := os.Remove(filepath.Join(w.root, name)); err != nil {
		w.t.Fatal(err)
	}
}

// registry saves a registry that names this version of the Codex adapter.
func (w *world) registry(version string) {
	w.write("adapters/registry.json", registryText(version))
}

func registryText(version string) string {
	return `{"version":"1.0.0","agents":[{"id":"other","distribution":{"npx":{"package":"other@1.0.0"}}},` +
		`{"id":"codex-acp","version":"` + version + `","distribution":{"npx":{"package":"@agentclientprotocol/codex-acp@` + version + `"}}}],"extensions":[]}`
}

// installs is how often npm was called.
func (w *world) installs() int {
	data, _ := os.ReadFile(filepath.Join(w.root, "npm.log"))
	return strings.Count(string(data), "\n")
}

func (w *world) launch(options Options) *Launch {
	w.t.Helper()
	l, err := w.Launch(context.Background(), Codex, options)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(l.Close)
	return l
}

// use launches, opens the session and finishes a turn.
func (w *world) use(want string) {
	w.t.Helper()
	l := w.launch(Options{})
	if l.Version != want {
		w.t.Fatalf("launched %s, want %s", l.Version, want)
	}
	if err := errors.Join(l.Confirm(), l.TurnDone()); err != nil {
		w.t.Fatal(err)
	}
	l.Close()
}

// versions are the folders of the installed versions.
func (w *world) versions() []string {
	var out []string
	folders, _ := os.ReadDir(filepath.Join(w.root, "adapters", "codex"))
	for _, f := range folders {
		if f.IsDir() {
			out = append(out, f.Name())
		}
	}
	return out
}

func (w *world) wantVersions(want ...string) {
	w.t.Helper()
	if got := w.versions(); !slices.Equal(got, want) {
		w.t.Fatalf("folders %v, want %v", got, want)
	}
}

func wantNotice(t *testing.T, l *Launch, kind NoticeKind, text string) {
	t.Helper()
	if want := []Notice{{kind, text}}; !slices.Equal(l.Notices, want) {
		t.Fatalf("notices %q, want %q", l.Notices, want)
	}
}

func wantProblem(t *testing.T, err error, reason Reason, line string) {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.Reason != reason || p.Line() != line {
		t.Fatalf("got %v, want %s: %s", err, reason, line)
	}
}

func TestFirstInstall(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	var steps []Progress
	l := w.launch(Options{Progress: func(p Progress) { steps = append(steps, p) }})
	entry := filepath.Join(w.root, "adapters/codex/2.17.0/node_modules/@agentclientprotocol/codex-acp/dist/index.js")
	if l.Version != "2.17.0" || l.Binary != filepath.Join(w.root, "bin/node") || !slices.Equal(l.Command, []string{entry}) ||
		!slices.Equal(l.Env, []string{"CODEX_PATH=" + filepath.Join(w.root, "bin/codex")}) || len(l.Notices) != 0 {
		t.Fatalf("launch %+v", l)
	}
	if want := []Progress{
		{"Setting up Codex…", "Installing @agentclientprotocol/codex-acp 2.17.0"},
	}; !slices.Equal(steps, want) {
		t.Errorf("progress %q", steps)
	}
	// npm works in a staging folder of Marshal's own, wherever Marshal runs.
	log, _ := os.ReadFile(filepath.Join(w.root, "npm.log"))
	staging := filepath.Join(w.root, "adapters/codex", fmt.Sprintf(".staging-%d", os.Getpid()))
	if want := staging + "|install --prefix " + staging + " --save-exact --omit=optional --ignore-scripts --no-audit --no-fund --no-update-notifier --loglevel=error --fetch-retries=2 --fetch-retry-mintimeout=1000 --fetch-retry-maxtimeout=2000 @agentclientprotocol/codex-acp@2.17.0\n"; string(log) != want {
		t.Errorf("npm was called as\n%swant\n%s", log, want)
	}
	if info, err := os.Stat(filepath.Join(w.root, "adapters")); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v %v", info.Mode(), err)
	}

	w.use("2.17.0")
	w.use("2.17.0")
	if n := w.installs(); n != 1 {
		t.Errorf("installed %d times", n)
	}
	w.wantVersions("2.17.0")
	status, err := w.Status(Codex, FollowRegistry)
	if err != nil || status.Installed != "2.17.0" || status.Runner != "node" || status.InstalledAt.IsZero() {
		t.Errorf("status %+v %v", status, err)
	}
}

func TestClaudeGetsItsOwnProgram(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write("elsewhere/claude", "#!/bin/sh\necho '2.2.0 (Claude Code)'\n")
	cli := filepath.Join(w.root, "elsewhere/claude")
	l, err := w.Launch(context.Background(), Claude, Options{CLI: cli})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if l.Version != "0.119.2" || !slices.Equal(l.Env, []string{"CLAUDE_CODE_EXECUTABLE=" + cli}) {
		t.Fatalf("launch %+v", l)
	}
}

func TestUpgradeSwitchesOnlyAfterTheSessionOpened(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.use("2.17.0")
	w.registry("2.18.0")
	var title string
	l := w.launch(Options{Progress: func(p Progress) { title = p.Title }})
	if l.Version != "2.18.0" || title != "Updating the Codex adapter 2.17.0 → 2.18.0" {
		t.Fatalf("launched %s, %q", l.Version, title)
	}
	if s, _ := w.Status(Codex, FollowRegistry); s.Installed != "2.17.0" {
		t.Errorf("switched to %s before the session opened", s.Installed)
	}
	if err := errors.Join(l.Confirm(), l.TurnDone()); err != nil {
		t.Fatal(err)
	}
	if s, _ := w.Status(Codex, FollowRegistry); s.Installed != "2.18.0" || s.Previous != "2.17.0" {
		t.Errorf("status %+v", s)
	}
	l.Close()
	w.wantVersions("2.17.0", "2.18.0")

	// The next one replaces the oldest, except while a conversation uses it.
	old, err := w.Launch(context.Background(), Codex, Options{Policy: StayOnTested})
	if err != nil || old.Version != "2.17.0" {
		t.Fatalf("%+v %v", old, err)
	}
	w.registry("2.19.0")
	w.use("2.19.0")
	w.wantVersions("2.17.0", "2.18.0", "2.19.0")
	old.Close()
	w.registry("2.20.0")
	w.use("2.20.0")
	w.wantVersions("2.19.0", "2.20.0")
}

func TestVersionsThatAreNotTaken(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"2.16.9", "3.0.0", "2.18.0-beta.1", "2.18", "2.18.0/../../x", "latest", ""} {
		w := newWorld(t)
		w.registry(version)
		if got := w.registryVersion(table[1]); got != "" {
			t.Errorf("%q was accepted as %q", version, got)
		}
	}
	w := newWorld(t)
	w.write("adapters/registry.json", strings.ReplaceAll(registryText("2.18.0"), "@agentclientprotocol/codex-acp@", "@someone/else@"))
	if got := w.registryVersion(table[1]); got != "" {
		t.Errorf("another package was accepted as %q", got)
	}
	// Without a registry a newer version stays.
	w.registry("2.18.0")
	w.use("2.18.0")
	w.remove("adapters/registry.json")
	w.use("2.18.0")
	if l := w.launch(Options{Policy: StayOnTested}); l.Version != "2.17.0" {
		t.Errorf("the tested version was asked for, got %s", l.Version)
	}
}

const (
	npmNoNetwork = `npm error code ENOTFOUND
npm error network request to https://registry.example/x failed, reason: getaddrinfo ENOTFOUND
npm error A complete log of this run can be found in: /somewhere/x.log
`
	npmNoVersion = `npm error code ETARGET
npm error notarget No matching version found for this package.
npm error notarget In most cases you ask for a version that does not exist.
npm error A complete log of this run can be found in: /somewhere/x.log
`
)

func TestFailedDownloadKeepsTheInstalledVersion(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write("npm-fails", npmNoVersion)
	_, err := w.Launch(context.Background(), Codex, Options{})
	wantProblem(t, err, InstallFailed, "Codex is running on Marshal's own connection: the adapter could not be downloaded (npm does not have this version).")
	w.remove("npm-fails")
	w.use("2.17.0") // nothing is remembered against the next try

	w.registry("2.18.0")
	w.write("npm-fails", npmNoVersion)
	for range 2 {
		l := w.launch(Options{})
		if l.Version != "2.17.0" {
			t.Fatalf("launched %s", l.Version)
		}
		wantNotice(t, l, NoticeUpdateFailed, "Could not update the Codex adapter: npm does not have this version. Using 2.17.0.")
	}
	if n := w.installs(); n != 3 {
		t.Errorf("npm ran %d times; a download that just failed is not repeated at every opening", n)
	}
	w.wantVersions("2.17.0")
	w.remove("npm-fails")
	if l := w.launch(Options{Retry: true}); l.Version != "2.18.0" {
		t.Errorf("the user's own retry launched %s", l.Version)
	}
}

func TestDownloadOfAnotherVersionIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write("npm-lies", "")
	_, err := w.Launch(context.Background(), Codex, Options{})
	var p *Problem
	if !errors.As(err, &p) || p.Reason != InstallFailed {
		t.Fatalf("got %v", err)
	}
	w.wantVersions()
}

// brokenNetwork gives the machine a registry that cannot be reached until
// repair. calls is how often it was asked.
func brokenNetwork(w *world) (calls func() int, repair func()) {
	var n atomic.Int32
	var up atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, _ *http.Request) {
		if n.Add(1); !up.Load() {
			panic(http.ErrAbortHandler) // the connection breaks without an answer
		}
		_, _ = out.Write([]byte(registryText("2.18.0")))
	}))
	w.t.Cleanup(server.Close)
	w.RegistryURL = server.URL
	// A broken connection is tried again by the client when it was used before.
	w.HTTP = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	return func() int { return int(n.Load()) }, func() { up.Store(true) }
}

func TestOffline(t *testing.T) {
	t.Parallel()
	const none = "Codex is running on Marshal's own connection: the adapter could not be downloaded (no network)."
	later := func(w *world, after time.Duration) {
		w.now = func() time.Time { return time.Now().Add(after) }
	}
	t.Run("nothing installed", func(t *testing.T) {
		w := newWorld(t)
		calls, repair := brokenNetwork(w)
		for range 3 {
			_, err := w.Launch(context.Background(), Codex, Options{})
			wantProblem(t, err, Offline, none)
			if err := w.Refresh(context.Background(), false); err == nil || err.Error() != "could not check for newer adapters: no network" {
				t.Fatalf("got %v", err)
			}
		}
		// Neither does a Marshal that was just started.
		w.Manager = w.open(w.RegistryURL)
		_, err := w.Launch(context.Background(), Codex, Options{})
		wantProblem(t, err, Offline, none)
		if calls() != 1 || w.installs() != 0 {
			t.Errorf("%d requests, npm ran %d times", calls(), w.installs())
		}
		// The network is back: a minute later nobody has to do anything.
		repair()
		later(w, firstWait+time.Second)
		if err := w.Refresh(context.Background(), false); err != nil {
			t.Fatal(err)
		}
		w.use("2.18.0")
	})
	t.Run("an older version installed", func(t *testing.T) {
		w := newWorld(t)
		w.use("2.17.0")
		w.registry("2.18.0")
		calls, _ := brokenNetwork(w)
		for range 3 {
			l := w.launch(Options{})
			wantNotice(t, l, NoticeUpdateFailed, "Could not update the Codex adapter: no network. Using 2.17.0.")
		}
		if calls() != 1 || w.installs() != 1 {
			t.Errorf("%d requests, npm ran %d times", calls(), w.installs())
		}
		// The user's own click goes to npm whatever Marshal remembers.
		if l := w.launch(Options{Retry: true}); l.Version != "2.18.0" {
			t.Errorf("launched %s", l.Version)
		}
	})
	t.Run("the wanted version installed", func(t *testing.T) {
		w := newWorld(t)
		w.use("2.17.0")
		calls, _ := brokenNetwork(w)
		if err := w.Refresh(context.Background(), false); err == nil {
			t.Fatal("no error")
		}
		wantNotice(t, w.launch(Options{}), NoticeOffline, "Could not check for a newer Codex adapter: no network. Using 2.17.0.")
		if l := w.launch(Options{Policy: StayOnTested}); len(l.Notices) != 0 || calls() != 1 {
			t.Errorf("nobody wanted a newer version: %q, %d requests", l.Notices, calls())
		}
	})
	t.Run("only npm has no network", func(t *testing.T) {
		w := newWorld(t)
		w.write("npm-fails", npmNoNetwork)
		for range 2 {
			w.Manager = w.open(network)
			_, err := w.Launch(context.Background(), Codex, Options{})
			wantProblem(t, err, Offline, none)
		}
		if n := w.installs(); n != 1 {
			t.Errorf("npm ran %d times", n)
		}
		w.remove("npm-fails")
		later(w, firstWait+time.Second)
		w.use("2.17.0")
	})
	t.Run("nothing answers", func(t *testing.T) {
		w := newWorld(t)
		asked, release := make(chan struct{}, 9), make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked <- struct{}{}; <-release }))
		t.Cleanup(func() { close(release); server.Close() })
		w.RegistryURL = server.URL
		// The user stops waiting: that says nothing about the network.
		ctx, cancel := context.WithCancel(context.Background())
		go func() { <-asked; cancel() }()
		if _, err := w.Launch(ctx, Codex, Options{}); !errors.Is(err, context.Canceled) || w.registryMiss().Count != 0 {
			t.Fatalf("%v, %+v", err, w.registryMiss())
		}
		started := time.Now()
		_, err := w.Launch(context.Background(), Codex, Options{})
		wantProblem(t, err, Offline, none)
		if took := time.Since(started); took > 4*reachTimeout {
			t.Errorf("took %s", took)
		}
	})
}

func TestBackOff(t *testing.T) {
	t.Parallel()
	now := time.Now()
	var f miss
	for _, want := range []time.Duration{1, 2, 4, 8, 15, 15, 15} {
		f = f.again(now, "no network", true)
		f = f.again(now.Add(time.Second), "no network", true) // the same network
		if want *= time.Minute; !f.holds(now.Add(want-time.Second)) || f.holds(now.Add(want+time.Second)) {
			t.Fatalf("after %d failures the wait is not %s", f.Count, want)
		}
		now = now.Add(want + time.Second)
	}
	if f = f.again(now.Add(time.Hour), "no network", true); f.Count != 1 {
		t.Errorf("a failure long ago still counts: %+v", f)
	}
	if f.holds(f.At.Add(-time.Hour)) {
		t.Error("a clock that was set back holds the registry")
	}
}

func TestWordsForAFailedDownload(t *testing.T) {
	t.Parallel()
	hash := strings.Repeat("kE404sEACCES", 8)
	for text, want := range map[string]string{
		npmNoNetwork: "no network",
		npmNoVersion: "npm does not have this version",
		"npm error code EINTEGRITY\nnpm error sha512-" + hash + " integrity checksum failed when using sha512: wanted sha512-" + hash + " but got sha512-" + hash + ".\nnpm notice\n": "the download was damaged",
		"npm error code Z_DATA_ERROR\nnpm error errno Z_DATA_ERROR\nnpm error zlib: incorrect data check\n":                                                                           "the download was damaged",
		"npm error code ENOSPC\nnpm error nospc There is not enough space\n":                                                                                                          "the disk is full",
		"npm error code EACCES\nnpm error path /somewhere\n":                                                                                                                          "npm may not write to its folders",
		"npm error code E401\nnpm error Unable to authenticate\n":                                                                                                                     "the npm registry refused the download",
		"npm ERR! code EOTHER\nnpm ERR! something long\n":                                                                                                                             "npm failed with EOTHER",
		"npm notice New version\nSegmentation fault\n":                                                                                                                                "npm failed",
	} {
		var said npmOutput
		out := &lines{line: said.add}
		_, _ = out.Write([]byte(text))
		if got := said.failure().Error(); got != want {
			t.Errorf("%q instead of %q", got, want)
		}
	}
}

func TestSignOfLifeWhileNPMWorks(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write("npm-slow", "")
	w.sayEvery = 50 * time.Millisecond
	var said []string
	w.launch(Options{Progress: func(p Progress) { said = append(said, p.Line) }})
	if len(said) < 3 || said[1] != "Downloading, 0 seconds so far" {
		t.Errorf("said %q", said)
	}
}

const (
	noCodexHome  = `Codex process has exited with code 1:\nWARNING: proceeding, even though we could not create PATH aliases: CODEX_HOME points to \"/home/me/work\", but that path does not exist\nError: CODEX_HOME points to \"/home/me/work\", but that path does not exist`
	noCodexHomeL = "Codex is running on Marshal's own connection: the folder /home/me/work, which CODEX_HOME names, does not exist. Once that is put right, the next conversation uses the adapter."
)

// A mistake in the user's own setup never costs them the adapter.
func TestUsersOwnFault(t *testing.T) {
	t.Parallel()
	t.Run("the first install", func(t *testing.T) {
		w := newWorld(t)
		w.registry("2.18.0")
		w.write("setup-broken", noCodexHome)
		for range 3 {
			_, err := w.Launch(context.Background(), Codex, Options{})
			wantProblem(t, err, UserSetup, noCodexHomeL)
		}
		if s := w.load(table[1]); len(s.Bad) != 0 || w.installs() != 1 {
			t.Errorf("state %+v, %d installs", s, w.installs())
		}
		w.remove("setup-broken")
		w.use("2.18.0")
		if n := w.installs(); n != 1 {
			t.Errorf("downloaded %d times", n)
		}
	})
	t.Run("an update", func(t *testing.T) {
		w := newWorld(t)
		w.use("2.17.0")
		w.registry("2.18.0")
		w.write("setup-broken", noCodexHome)
		for range 2 {
			_, err := w.Launch(context.Background(), Codex, Options{})
			wantProblem(t, err, UserSetup, noCodexHomeL)
		}
		w.remove("setup-broken")
		w.use("2.18.0")
	})
	t.Run("the fault is the version's, whatever it says", func(t *testing.T) {
		w := newWorld(t)
		w.use("2.17.0")
		w.registry("2.18.0")
		w.write("refuses-2.18.0", noCodexHome)
		l := w.launch(Options{})
		wantNotice(t, l, NoticeSteppedBack, "Codex adapter 2.18.0 did not start. Marshal went back to 2.17.0.")
		if l := w.launch(Options{}); l.Version != "2.17.0" || len(l.Notices) != 0 {
			t.Errorf("tried again: %s %q", l.Version, l.Notices)
		}
	})
}

// broken is the error of a session that Claude Code refused, as the
// conversation passes it on.
func broken(file string) error {
	return errors.New("refused: Claude Code: session/new: Internal error: Claude Code skipped the invalid settings file " + file + " (Invalid or malformed JSON), so its permission rules would not apply. (-32603)")
}

func TestRefusedSession(t *testing.T) {
	t.Parallel()
	again := func(w *world, rejected *Launch) *Launch { return w.launch(Options{After: rejected}) }
	const back = "Codex adapter 2.18.0 did not start. Marshal went back to 2.17.0."

	t.Run("the only version", func(t *testing.T) {
		w := newWorld(t)
		for range 3 {
			l, err := w.Launch(context.Background(), Claude, Options{})
			if err != nil {
				t.Fatal(err)
			}
			cause := broken("/home/me/my files/settings.json")
			if line, err := l.Reject(cause); err != nil || line != "" {
				t.Fatalf("%q %v", line, err)
			}
			if got := l.Explain(cause); got != "Claude Code is running on Marshal's own connection: Claude Code cannot read its settings file /home/me/my files/settings.json (Invalid or malformed JSON). Once that is put right, the next conversation uses the adapter." {
				t.Fatalf("explained as %q", got)
			}
			l.Close()
		}
		if s := w.load(table[0]); len(s.Bad) != 0 || w.installs() != 1 {
			t.Errorf("state %+v, %d installs", s, w.installs())
		}
	})
	t.Run("both versions are refused", func(t *testing.T) {
		w := newWorld(t)
		w.use("2.17.0")
		w.registry("2.18.0")
		for range 2 {
			l := w.launch(Options{})
			if line, err := l.Reject(broken("/x/settings.json")); l.Version != "2.18.0" || err != nil || line != back {
				t.Fatalf("%s %q %v", l.Version, line, err)
			}
			l = again(w, l)
			if line, err := l.Reject(broken("/x/settings.json")); l.Version != "2.17.0" || err != nil || line != "" {
				t.Fatalf("%s %q %v", l.Version, line, err)
			}
		}
		w.use("2.18.0") // the file is repaired
	})
	t.Run("another conversation does not condemn it", func(t *testing.T) {
		w := newWorld(t)
		w.use("2.17.0")
		w.registry("2.18.0")
		if _, err := w.launch(Options{}).Reject(broken("/x/settings.json")); err != nil {
			t.Fatal(err)
		}
		if err := w.launch(Options{Policy: StayOnTested}).Confirm(); err != nil {
			t.Fatal(err)
		}
		w.use("2.18.0")
	})
	t.Run("the first version ever does not open a session", func(t *testing.T) {
		w := newWorld(t)
		w.registry("2.18.0")
		l := w.launch(Options{})
		if line, _ := l.Reject(broken("/x/settings.json")); line != "" {
			t.Errorf("another download for a broken file: %q", line)
		}
		if line, _ := l.Reject(errors.New("no")); line != back {
			t.Fatalf("%q", line)
		}
		if l = again(w, l); l.Version != "2.17.0" || l.Confirm() != nil {
			t.Fatalf("launched %s", l.Version)
		}
		w.use("2.17.0")
	})
	t.Run("nobody waits for it twice", func(t *testing.T) {
		w := newWorld(t)
		l := w.launch(Options{})
		if line, err := l.Reject(fmt.Errorf("session/new: %w", context.DeadlineExceeded)); err != nil || line != "" {
			t.Fatalf("%q %v", line, err)
		}
		_, err := w.Launch(context.Background(), Codex, Options{})
		wantProblem(t, err, NoneStarts, "Codex is running on Marshal's own connection: the ACP adapter did not start.")
		w.launch(Options{Retry: true}).Close()
		w.use("2.17.0")
	})
}

func TestUserFaultWords(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for text, want := range map[string]string{
		"Error loading config: /home/me/.codex/config.toml:3:1: unknown key": "Codex reports a problem with the file /home/me/.codex/config.toml",
		"cannot read " + w.Dir + "/codex/2.18.0/package.json":                "",
		"Codex process has exited with code 101: panicked":                   "Codex itself did not start",
		"Internal error": "",
	} {
		if got, named := w.userFault(table[1], text); got != want || named { // a guess: another version is still worth a try
			t.Errorf("%q gives %q", text, got)
		}
	}
}

func TestVersionThatDoesNotAnswerStepsBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.use("2.17.0")
	w.registry("2.18.0")
	w.write("dead-2.18.0", "")
	l := w.launch(Options{})
	if l.Version != "2.17.0" {
		t.Fatalf("launched %s", l.Version)
	}
	wantNotice(t, l, NoticeSteppedBack, "Codex adapter 2.18.0 did not start. Marshal went back to 2.17.0.")
	w.wantVersions("2.17.0")
	if l := w.launch(Options{}); l.Version != "2.17.0" || len(l.Notices) != 0 || w.installs() != 2 {
		t.Errorf("the bad version was tried again: %s %q", l.Version, l.Notices)
	}
	w.registry("2.19.0")
	w.use("2.19.0")
}

func TestNoVersionAnswers(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write("dead-2.17.0", "")
	for range 2 {
		_, err := w.Launch(context.Background(), Codex, Options{})
		wantProblem(t, err, NoneStarts, "Codex is running on Marshal's own connection: the ACP adapter did not start.")
	}
	if n := w.installs(); n != 1 {
		t.Errorf("installed %d times", n)
	}
	// With nothing to compare it with it is not condemned.
	if s := w.load(table[1]); len(s.Bad) != 0 {
		t.Errorf("state %+v", s)
	}

	// Another protocol is the version's own fault. "Try again" tries even that.
	w = newWorld(t)
	w.write("other-2.17.0", "")
	if _, err := w.Launch(context.Background(), Codex, Options{}); err == nil || !slices.Equal(w.load(table[1]).Bad, []string{"2.17.0"}) {
		t.Fatalf("%v, state %+v", err, w.load(table[1]))
	}
	w.remove("other-2.17.0")
	w.launch(Options{Retry: true}).Close()
	w.use("2.17.0")

	// One that says nothing costs a minute, so it rests for an hour.
	w = newWorld(t)
	w.write("mute-2.17.0", "")
	w.probeTimeout = 200 * time.Millisecond
	for range 2 {
		if _, err := w.Launch(context.Background(), Codex, Options{}); err == nil {
			t.Fatal("it did not answer")
		}
	}
	if asked, _ := os.ReadFile(filepath.Join(w.root, "asked.log")); string(asked) != "2.17.0\n" {
		t.Errorf("asked %q", asked)
	}
	w.remove("mute-2.17.0")
	w.probeTimeout = probeTimeout
	w.now = func() time.Time { return time.Now().Add(pauseTime + time.Minute) }
	w.use("2.17.0")
}

func TestReportsOfTheHostStepBack(t *testing.T) {
	t.Parallel()
	const line = "Codex adapter 2.18.0 did not start. Marshal went back to 2.17.0."
	t.Run("no session", func(t *testing.T) {
		w := newWorld(t)
		w.use("2.17.0")
		w.registry("2.18.0")
		rejected := w.launch(Options{})
		if got, err := rejected.Reject(errors.New("no")); err != nil || got != line {
			t.Fatalf("%q %v", got, err)
		}
		if l := w.launch(Options{After: rejected}); l.Version != "2.17.0" || l.Confirm() != nil {
			t.Fatalf("launched %s", l.Version)
		}
		w.use("2.17.0")
		// A version that worked before is not to blame.
		if got, err := w.launch(Options{}).Reject(errors.New("no")); err != nil || got != "" {
			t.Errorf("%q %v", got, err)
		}
		w.use("2.17.0")
	})
	t.Run("two crashes in the first turn", func(t *testing.T) {
		w := newWorld(t)
		w.use("2.17.0")
		w.registry("2.18.0")
		for _, want := range []string{"", line} {
			l := w.launch(Options{})
			if err := l.Confirm(); err != nil || l.Version != "2.18.0" {
				t.Fatal(l.Version, err)
			}
			if got, err := l.TurnCrashed(); err != nil || got != want {
				t.Fatalf("%q %v, want %q", got, err, want)
			}
		}
		w.use("2.17.0")
	})
	t.Run("two crashes and nothing to go back to", func(t *testing.T) {
		w := newWorld(t)
		for _, want := range []string{"", "Codex adapter 2.17.0 ended twice in its first turn. Marshal uses its own connection for an hour."} {
			l := w.launch(Options{})
			if err := l.Confirm(); err != nil {
				t.Fatal(err)
			}
			if got, err := l.TurnCrashed(); err != nil || got != want {
				t.Fatalf("%q %v, want %q", got, err, want)
			}
		}
		if _, err := w.Launch(context.Background(), Codex, Options{}); err == nil {
			t.Fatal("it does not rest")
		}
		w.now = func() time.Time { return time.Now().Add(pauseTime + time.Minute) }
		w.use("2.17.0")
	})
	t.Run("crashes after a turn", func(t *testing.T) {
		w := newWorld(t)
		w.use("2.17.0")
		for range 3 {
			if got, err := w.launch(Options{}).TurnCrashed(); err != nil || got != "" {
				t.Fatalf("%q %v", got, err)
			}
		}
		w.use("2.17.0")
	})
}

func marshalProcess(w *world) *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), secondMarshal+"="+w.root, RegistryEnv+"="+network)
	return cmd
}

func TestTwoMarshalsInstallOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.write("npm-slow", "")
	var wait sync.WaitGroup
	for range 2 {
		wait.Go(func() {
			if out, err := marshalProcess(w).CombinedOutput(); err != nil || string(out) != "2.17.0\n" {
				t.Errorf("%q %v", out, err)
			}
		})
	}
	wait.Wait()
	if n := w.installs(); n != 1 {
		t.Errorf("installed %d times", n)
	}
}

// waitForNPM returns the process of an npm that hangs half-way.
func (w *world) waitForNPM() int {
	w.t.Helper()
	for range 200 {
		var pid int
		data, _ := os.ReadFile(filepath.Join(w.root, "npm.pid"))
		if n, _ := fmt.Sscan(string(data), &pid); n == 1 {
			return pid
		}
		time.Sleep(50 * time.Millisecond)
	}
	w.t.Fatal("npm did not start")
	return 0
}

func (w *world) wantGone(pid int) {
	w.t.Helper()
	for range 200 {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	w.t.Errorf("npm %d still runs", pid)
}

func TestInterruptedInstallLeavesTheOldVersion(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.use("2.17.0")
	w.registry("2.18.0")
	w.write("npm-hangs", "")

	// Marshal is killed.
	other := marshalProcess(w)
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	pid := w.waitForNPM()
	_ = other.Process.Kill()
	_ = other.Wait()
	w.wantGone(pid)

	// The user stops waiting.
	w.remove("npm.pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { w.waitForNPM(); cancel() }()
	if _, err := w.Launch(ctx, Codex, Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	w.wantVersions("2.17.0")

	// npm never ends.
	w.installTimeout = 300 * time.Millisecond
	l := w.launch(Options{})
	wantNotice(t, l, NoticeUpdateFailed, "Could not update the Codex adapter: npm did not finish in time. Using 2.17.0.")
	w.remove("npm-hangs")
	w.installTimeout = installTimeout
	if l := w.launch(Options{Retry: true}); l.Version != "2.18.0" {
		t.Errorf("launched %s", l.Version)
	}
}

func TestWhatTheMachineLacks(t *testing.T) {
	t.Parallel()
	const own = " is running on Marshal's own connection: "
	for name, c := range map[string]struct {
		change func(*world)
		reason Reason
		line   string
	}{
		"no node":  {func(w *world) { w.remove("bin/node") }, NoNode, "the ACP adapter needs Node.js 22 or newer, and this machine has none."},
		"old node": {func(w *world) { w.program("node", "echo v20.11.1") }, NodeTooOld, "the ACP adapter needs Node.js 22 or newer, and this machine has Node.js 20.11."},
		"odd node": {func(w *world) { w.program("node", "exit 1") }, NodeUnreadable, "the ACP adapter needs Node.js 22 or newer, and the one on this machine did not tell its version."},
		"no npm":   {func(w *world) { w.remove("bin/npm") }, NoNPM, "npm is needed to download the ACP adapter, and this machine has none."},
		"no cli":   {func(w *world) { w.remove("bin/codex") }, NoCLI, "the adapter needs Codex 0.166.0 or newer, and this machine has none."},
		"old cli":  {func(w *world) { w.program("codex", "echo codex-cli 0.99.0") }, CLITooOld, "the adapter needs Codex 0.166.0 or newer, and this machine has 0.99.0."},
		"early cli": {func(w *world) { w.program("codex", "echo codex-cli 0.166.0-alpha.2") }, CLITooOld,
			"the adapter needs Codex 0.166.0 or newer, and this machine has 0.166.0-alpha.2."},
		"odd cli": {func(w *world) { w.program("codex", "echo hello") }, CLIUnreadable, "the adapter needs Codex 0.166.0 or newer, and the one on this machine did not tell its version."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			c.change(w)
			_, err := w.Launch(context.Background(), Codex, Options{})
			wantProblem(t, err, c.reason, "Codex"+own+c.line)
		})
	}
}

func TestDownloadCanWaitForTheUser(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	_, err := w.Launch(context.Background(), Codex, Options{NoDownload: true})
	var p *Problem
	if !errors.As(err, &p) || p.Reason != NeedsDownload || p.Version != "2.17.0" || w.installs() != 0 {
		t.Fatalf("%v, installs %d", err, w.installs())
	}
	w.use("2.17.0")
	if l := w.launch(Options{NoDownload: true}); l.Version != "2.17.0" {
		t.Errorf("launched %s", l.Version)
	}
}

func TestBrokenCopyIsInstalledAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.use("2.17.0")
	w.remove("adapters/codex/2.17.0/node_modules/@agentclientprotocol/codex-acp/dist/index.js")
	w.use("2.17.0")
	if n := w.installs(); n != 2 {
		t.Errorf("installed %d times", n)
	}
	// Without the state the version on the disk is asked, not downloaded.
	w.write("adapters/codex/state.json", "{")
	w.use("2.17.0")
	if n := w.installs(); n != 2 {
		t.Errorf("installed %d times", n)
	}
}

func TestProgramOfThePackage(t *testing.T) {
	t.Parallel()
	for bin, want := range map[string]string{
		`"dist/index.js"`:                              "dist/index.js",
		`{"codex-acp":"dist/index.js"}`:                "dist/index.js",
		`{"another-name":"dist/index.js"}`:             "dist/index.js",
		`{"codex-acp":"dist/index.js","x":"other.js"}`: "dist/index.js",
		`{"y":"dist/index.js","x":"dist/index.js"}`:    "",
		`"../../../outside.js"`:                        "",
		`"missing.js"`:                                 "",
	} {
		w := &world{t: t, root: t.TempDir()}
		home := "node_modules/@agentclientprotocol/codex-acp/"
		w.write(home+"dist/index.js", "")
		w.write("outside.js", "")
		w.write(home+"package.json", `{"name":"@agentclientprotocol/codex-acp","version":"2.17.0","bin":`+bin+`}`)
		if want != "" {
			want = filepath.Join(w.root, home, want)
		}
		if got, err := entry(table[1], w.root, "2.17.0"); got != want || (err == nil) != (want != "") {
			t.Errorf("%s gives %q %v, want %q", bin, got, err, want)
		}
	}
}

func TestRemove(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if err := w.Remove(context.Background(), Codex); err != nil {
		t.Fatal(err)
	}
	w.use("2.17.0")
	if err := w.Remove(context.Background(), Codex); err != nil {
		t.Fatal(err)
	}
	w.wantVersions()
	if s, _ := w.Status(Codex, FollowRegistry); s.Installed != "" || s.Available != "2.17.0" {
		t.Errorf("status %+v", s)
	}
}

func TestRefresh(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	calls, status, body := 0, http.StatusOK, registryText("2.18.0")
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, _ *http.Request) {
		calls++
		out.WriteHeader(status)
		_, _ = out.Write([]byte(body))
	}))
	defer server.Close()
	w.RegistryURL = server.URL
	refresh := func(force bool, wantCalls int, wantErr string) {
		t.Helper()
		got := ""
		if err := w.Refresh(context.Background(), force); err != nil {
			got = err.Error()
		}
		if got != wantErr || calls != wantCalls {
			t.Fatalf("%q after %d fetches, want %q after %d", got, calls, wantErr, wantCalls)
		}
		if v := w.registryVersion(table[1]); v != "2.18.0" {
			t.Fatalf("the saved registry names %q", v)
		}
	}
	refresh(false, 1, "")
	refresh(false, 1, "") // younger than an hour
	refresh(true, 2, "")
	w.now = func() time.Time { return time.Now().Add(registryMaxAge + time.Minute) }
	refresh(false, 3, "")

	// Whatever arrives instead of a registry, the saved copy stays.
	pass := registryMaxAge
	later := func() { pass += longestWait + 2*time.Hour; w.now = func() time.Time { return time.Now().Add(pass) } }
	later()
	body = "<html>"
	refresh(false, 4, "could not check for newer adapters: the registry file cannot be read")
	refresh(false, 4, "could not check for newer adapters: the registry file cannot be read") // not asked again at once
	later()
	body = registryText("2.19.0") + strings.Repeat(" ", registryMaxSize)
	refresh(false, 5, "could not check for newer adapters: the registry file is too large")
	later()
	status = http.StatusBadGateway
	refresh(false, 6, "could not check for newer adapters: the registry answered 502")
}

func TestDirIsNeverInTheProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "relative")
	dir, err := Dir()
	if err != nil || !strings.HasPrefix(dir, home+string(filepath.Separator)) || filepath.Base(dir) != "adapters" {
		t.Errorf("%s %v", dir, err)
	}
}

func TestOtherProgramsDoNotSeeSecrets(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.program("codex", `[ -z "$GITHUB_TOKEN" ] && echo codex-cli 0.166.0`)
	w.use("2.17.0")
}
