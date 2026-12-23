package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// hostTestProject is a project whose host is this test binary. Whatever host
// runs at the end of the test is stopped.
func hostTestProject(t *testing.T) (string, project.Layout) {
	t.Helper()
	root := initProject(t)
	home, err := os.MkdirTemp("", "op-") // short enough for a socket path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("MARSHAL_TEST_TUI_PROCESS", "1")
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	t.Setenv("MARSHAL_WEB_OPEN", "0")
	layout, err := project.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			log, _ := os.ReadFile(filepath.Join(layout.RuntimeDir, "serve.log"))
			t.Logf("serve.log:\n%s", log)
		}
		pid := runningHostPID(layout)
		if pid == 0 || pid == os.Getpid() {
			return
		}
		_ = syscall.Kill(pid, syscall.SIGTERM)
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if syscall.Kill(pid, 0) != nil {
				return
			}
		}
		t.Errorf("host %d did not exit after SIGTERM", pid)
	})
	return root, layout
}

func testHostRequest(version string) hostRequest {
	return hostRequest{Version: version, Schema: store.LatestSchemaVersion, Homes: workerenv.ReadProviderHomes(os.Getenv)}
}

func attachTestHost(t *testing.T, root, version string) hostAttachment {
	t.Helper()
	found, err := attachHost(t.Context(), root, testHostRequest(version))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func hostStarts(t *testing.T, layout project.Layout) int {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(layout.RuntimeDir, "serve.log"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Count(string(log), "Marshal host is running for this project")
}

func TestAttachHundredSimultaneousStartsGiveOneHost(t *testing.T) {
	root, layout := hostTestProject(t)
	const clients = 100
	type result struct {
		found hostAttachment
		err   error
	}
	results := make(chan result, clients)
	begin := make(chan struct{})
	var wg sync.WaitGroup
	for range clients {
		wg.Go(func() {
			<-begin
			found, err := attachHost(t.Context(), root, testHostRequest("1.1.0"))
			results <- result{found, err}
		})
	}
	close(begin)
	wg.Wait()
	close(results)
	started, pids := 0, map[int]bool{}
	for r := range results {
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.found.Started {
			started++
		}
		if r.found.Version != "1.1.0" {
			t.Errorf("attached to version %q", r.found.Version)
		}
		pids[r.found.PID] = true
	}
	if started != 1 || len(pids) != 1 || pids[0] || hostStarts(t, layout) != 1 {
		t.Fatalf("%d clients started a host, %d hosts seen, %d hosts ran", started, len(pids), hostStarts(t, layout))
	}
}

// A host started by hand does not take the start lock. The kernel's owner lock
// still leaves one host, and the terminal attaches to whichever won.
func TestAttachBesideHostStartedByHand(t *testing.T) {
	root, layout := hostTestProject(t)
	var byHand []*exec.Cmd
	for range 3 {
		cmd := exec.Command(os.Args[0], "serve")
		cmd.Dir = root
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		byHand = append(byHand, cmd)
	}
	found := attachTestHost(t, root, "1.1.0")
	for range 5 {
		if again := attachTestHost(t, root, "1.1.0"); again.PID != found.PID || again.Started {
			t.Fatalf("the host changed: %+v, then %+v", found, again)
		}
	}
	for _, cmd := range byHand {
		if cmd.Process.Pid != found.PID {
			_ = cmd.Wait() // it lost the project and ends by itself
		} else {
			go func() { _ = cmd.Wait() }()
		}
	}
	if pid := runningHostPID(layout); pid != found.PID {
		t.Fatalf("host %d was replaced by %d", found.PID, pid)
	}
}

func TestAttachReplacesStaleSocket(t *testing.T) {
	root, layout := hostTestProject(t)
	first := attachTestHost(t, root, "1.1.0")
	if err := syscall.Kill(first.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); app.ProjectHeldElsewhere(root); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("a killed host still holds the project")
		}
	}
	socket, err := workerlaunch.OperatorSocket(layout.RuntimeDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(socket); err != nil {
		t.Fatalf("the killed host left no socket to test with: %v", err)
	}
	second := attachTestHost(t, root, "1.2.0")
	if !second.Started || second.PID == first.PID || second.Version != "1.2.0" {
		t.Fatalf("after a crash: %+v, before: %+v", second, first)
	}
	if _, err := os.Stat(hostProgramPath(layout, first.PID)); !os.IsNotExist(err) {
		t.Fatalf("the ended host's record was kept: %v", err)
	}
}

func TestAttachVersionPairs(t *testing.T) {
	root, layout := hostTestProject(t)
	host := attachTestHost(t, root, "1.2.0")
	if !host.Started || host.Older {
		t.Fatalf("first start: %+v", host)
	}
	attach := func(version string, schema int) (hostAttachment, error) {
		request := testHostRequest(version)
		request.Schema = schema
		return attachHost(t.Context(), root, request)
	}
	schema := store.LatestSchemaVersion
	for _, tc := range []struct {
		name, version string
		schema        int
		refused       bool
		older         bool
	}{
		{"older program", "1.1.9", schema, true, false},
		{"same program", "1.2.0", schema, false, false},
		{"newer program", "1.10.0", schema, false, true},
		{"unreleased build", "dev+0123456", schema, false, false},
		{"unreleased build with an older state format", "dev+0123456", schema - 1, true, false},
		{"unreleased build with a newer state format", "dev+0123456", schema + 1, false, true},
	} {
		found, err := attach(tc.version, tc.schema)
		if tc.refused {
			if !errors.Is(err, errNewerHost) || !strings.Contains(err.Error(), "1.2.0") || !strings.Contains(err.Error(), "left running") {
				t.Errorf("%s: %+v, %v", tc.name, found, err)
			}
		} else if err != nil || found.Started || found.PID != host.PID || found.Older != tc.older {
			t.Errorf("%s: %+v, %v", tc.name, found, err)
		}
	}
	// A host without a record, for example one started by hand, says itself
	// which version it is.
	path := hostProgramPath(layout, host.PID)
	program, err := loadHostProgram(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func() error{
		"no record": func() error { return os.Remove(path) },
		"record of an earlier process with this number": func() error {
			reused := program
			reused.Process = processgroup.Reference{PID: host.PID, Start: "1"}
			data, err := json.Marshal(reused)
			return errors.Join(err, os.WriteFile(path, data, 0o600))
		},
		"damaged record": func() error { return os.WriteFile(path, []byte("{"), 0o600) },
	} {
		_ = os.WriteFile(path, nil, 0o600)
		if err := change(); err != nil {
			t.Fatal(err)
		}
		if found, err := attach("1.0.8", schema); err != nil || found.Version != buildversion.Version || !found.ByHand || found.Older || found.PID != host.PID {
			t.Errorf("%s: %+v, %v", name, found, err)
		}
	}
	if running, err := processgroup.RunningReference(program.Process); err != nil || !running || runningHostPID(layout) != host.PID || hostStarts(t, layout) != 1 {
		t.Fatalf("the host was stopped or replaced: %v %v", running, err)
	}
}

// fakeHost answers on the project's operator socket with a protocol of its own.
func fakeHost(t *testing.T, layout project.Layout, version string) {
	t.Helper()
	fakeHostReply(t, layout, func(func()) any { return map[string]string{"Version": version, "ProjectID": "PROJECT-fixture"} })
}

// fakeHostReply answers with what reply returns. reply can end the host.
func fakeHostReply(t *testing.T, layout project.Layout, reply func(end func()) any) {
	t.Helper()
	socket, err := workerlaunch.OperatorSocket(layout.RuntimeDir)
	if err != nil {
		t.Fatal(err)
	}
	// Every host makes the account's credential before it listens.
	credential, err := workerlaunch.CredentialPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credential, []byte(strings.Repeat("ab", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var server *http.Server
	end := func() { _ = server.Close() }
	server = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/operator/version" {
			http.NotFound(w, r) // plain text, as a host that lacks the route
			return
		}
		data, _ := json.Marshal(reply(end))
		_ = json.NewEncoder(w).Encode(api.Envelope{RequestID: "fixture", Data: data})
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
}

// A terminal that comes while a host ends gets the next one. A host that still
// works after a while is used, because the owner may have to answer there.
func TestAttachToAHostThatEnds(t *testing.T) {
	draining := api.OperatorVersionReply{Version: "v1", ProjectID: "PROJECT-fixture", Draining: true}
	t.Run("it ends", func(t *testing.T) {
		root, layout := hostTestProject(t)
		var asked atomic.Int32
		fakeHostReply(t, layout, func(end func()) any {
			if asked.Add(1) == 3 {
				end()
			}
			return draining
		})
		host, err := attachHost(t.Context(), root, testHostRequest("1.1.0"))
		if err != nil || !host.Started || host.Ending || asked.Load() != 3 || hostStarts(t, layout) != 1 {
			t.Fatalf("%+v, %v after %d questions", host, err, asked.Load())
		}
	})
	t.Run("it goes on", func(t *testing.T) {
		defer func(wait time.Duration) { hostEndingWait = wait }(hostEndingWait)
		hostEndingWait = 300 * time.Millisecond
		root, layout := hostTestProject(t)
		var asked atomic.Int32
		fakeHostReply(t, layout, func(func()) any { asked.Add(1); return draining })
		host, err := attachHost(t.Context(), root, testHostRequest("1.1.0"))
		if err != nil || !host.Ending || host.Started || asked.Load() < 2 {
			t.Fatalf("%+v, %v after %d questions", host, err, asked.Load())
		}
		if _, err := os.Stat(filepath.Join(layout.RuntimeDir, "serve.log")); !os.IsNotExist(err) {
			t.Fatalf("a second host was started: %v", err)
		}
	})
}

func TestAttachProtocolPairs(t *testing.T) {
	for _, tc := range []struct{ wire, want string }{
		{"v1", ""}, // a host from before the provider home handshake
		{"v2", errNewerHost.Error()},
		{"v0", "incompatible serve endpoint"},
		{"other", "incompatible serve endpoint"},
		{api.OperatorBoardOnlyVersion, "marshal board"},
	} {
		t.Run(tc.wire, func(t *testing.T) {
			root, layout := hostTestProject(t)
			fakeHost(t, layout, tc.wire)
			found, err := attachHost(t.Context(), root, testHostRequest("1.1.0"))
			if tc.want == "" && (err != nil || found != hostAttachment{Older: true, ByHand: true}) || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("%+v, %v", found, err)
			}
			if _, err := os.Stat(filepath.Join(layout.RuntimeDir, "serve.log")); !os.IsNotExist(err) {
				t.Fatalf("a second host was started: %v", err)
			}
		})
	}
}

func TestAttachWrongCredential(t *testing.T) {
	root, layout := hostTestProject(t)
	host := attachTestHost(t, root, "1.1.0")
	path, err := workerlaunch.CredentialPath()
	if err != nil {
		t.Fatal(err)
	}
	right, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("ab", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := attachHost(t.Context(), root, testHostRequest("1.1.0"))
	log, _ := os.ReadFile(filepath.Join(layout.RuntimeDir, "serve.log"))
	if strings.Contains(string(log), workerlaunch.ExclusionUnavailable) {
		// This machine cannot prove worker exclusion: the host accepts no
		// credential at all and stays open for watching.
		if err != nil || found.PID != host.PID {
			t.Fatalf("a host that can only be watched was refused: %+v, %v", found, err)
		}
	} else if !errors.Is(err, errHostRefused) {
		t.Fatalf("a wrong credential was not named: %+v, %v", found, err)
	}
	if err != nil && (strings.Contains(err.Error(), "abab") || strings.Contains(err.Error(), string(right))) {
		t.Fatal("the message shows a credential")
	}
	if err := os.WriteFile(path, right, 0o600); err != nil {
		t.Fatal(err)
	}
	if again := attachTestHost(t, root, "1.1.0"); again.PID != host.PID || again.Started {
		t.Fatalf("the host was replaced: %+v", again)
	}
}

// A project another process owns gets no second host, answering or not.
func TestAttachWaitsForSilentOwner(t *testing.T) {
	root, layout := hostTestProject(t)
	owner, err := app.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if !owner.IsLifecycleOwner() {
		t.Fatal("the test does not own the project")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, err := attachHost(ctx, root, testHostRequest("1.1.0")); !errors.Is(err, errHostSilent) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a silent owner was not named: %v", err)
	}
	if _, err := os.Stat(filepath.Join(layout.RuntimeDir, "serve.log")); !os.IsNotExist(err) {
		t.Fatalf("a second host was started: %v", err)
	}
	// The owner ends while a terminal waits: that terminal starts the host.
	done := make(chan hostAttachment, 1)
	go func() {
		found, err := attachHost(t.Context(), root, testHostRequest("1.1.0"))
		if err != nil {
			t.Error(err)
		}
		done <- found
	}()
	time.Sleep(500 * time.Millisecond)
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	if found := <-done; !found.Started {
		t.Fatalf("no host after the owner ended: %+v", found)
	}
}

func TestAttachCancelledStartsNothing(t *testing.T) {
	root, layout := hostTestProject(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := attachHost(ctx, root, testHostRequest("1.1.0")); !errors.Is(err, context.Canceled) || errors.Is(err, errHostSilent) {
		t.Fatalf("cancelled attach: %v", err)
	}
	if _, err := os.Stat(filepath.Join(layout.RuntimeDir, "serve.log")); !os.IsNotExist(err) {
		t.Fatalf("a host was started: %v", err)
	}
}

func TestAttachFromDeletedFolder(t *testing.T) {
	root, _ := hostTestProject(t)
	folder := filepath.Join(root, "opened-here")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(folder)
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	host := attachTestHost(t, root, "1.1.0")
	if !host.Started {
		t.Fatalf("not started: %+v", host)
	}
	if runtime.GOOS == "linux" {
		if dir, err := os.Readlink("/proc/" + strconv.Itoa(host.PID) + "/cwd"); err != nil || dir != root {
			t.Fatalf("the host runs in %q, %v", dir, err)
		}
	}
}

func TestAttachFromInsideTmuxAndClaudeCode(t *testing.T) {
	shim := tmuxshim.Install(t)
	root, _ := hostTestProject(t)
	for _, name := range hostLaunchOnlyEnv {
		if name != "PWD" {
			t.Setenv(name, "launching-terminal")
		}
	}
	ownerSocket := filepath.Join(t.TempDir(), "owner's own server")
	t.Setenv("TMUX", ownerSocket+",1,0")
	t.Setenv("CODEX_HOME", "/ambient")
	request := testHostRequest("1.1.0")
	request.Homes["CODEX_HOME"] = filepath.Join(os.Getenv("HOME"), "requested")
	host, err := attachHost(t.Context(), root, request)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" {
		data, err := os.ReadFile("/proc/" + strconv.Itoa(host.PID) + "/environ")
		if err != nil {
			t.Fatal(err)
		}
		env := strings.Split(string(data), "\x00")
		for _, entry := range env {
			if name, _, _ := strings.Cut(entry, "="); name != "PWD" && slices.Contains(hostLaunchOnlyEnv, name) {
				t.Errorf("the host inherited %s", name)
			}
		}
		if !slices.Contains(env, "CODEX_HOME="+request.Homes["CODEX_HOME"]) || slices.Contains(env, "CODEX_HOME=/ambient") {
			t.Error("the host does not use the requested provider folder")
		}
		if !slices.Contains(env, workerlaunch.DeniedTmuxSocketEnv+"="+ownerSocket) {
			t.Error("the host does not know which tmux socket it must deny to its workers")
		}
	}
	shim.AssertNoCalls()
}

func TestHostEnvironment(t *testing.T) {
	homes := workerenv.ReadProviderHomes(func(name string) string {
		return map[string]string{"HOME": "/home/owner", "CODEX_HOME": "/codex/two"}[name]
	})
	input := []string{"PATH=/bin", "HOME=/old", "CODEX_HOME=/codex/one", "CLAUDE_CONFIG_DIR=/claude",
		"CLAUDE_CODE_OAUTH_TOKEN=kept", "TMUX_TMPDIR=/kept", "MARSHAL_OPENCODE_MODEL=kept"}
	for _, name := range hostLaunchOnlyEnv {
		input = append(input, name+"=dropped")
	}
	got := hostEnvironment(input, "/project", homes)
	slices.Sort(got)
	want := []string{"CLAUDE_CODE_OAUTH_TOKEN=kept", "CODEX_HOME=/codex/two", "HOME=/home/owner", app.HostStartedByClientEnv + "=1",
		"MARSHAL_OPENCODE_MODEL=kept", "PATH=/bin", "PWD=/project", "TMUX_TMPDIR=/kept"}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// The host keeps the owner's tmux socket path to deny it to its workers.
func TestHostEnvironmentDeniedTmuxSocket(t *testing.T) {
	const name = workerlaunch.DeniedTmuxSocketEnv
	for _, tc := range []struct {
		label string
		input []string
		want  []string
	}{
		{"outside tmux", nil, nil},
		{"inside tmux", []string{"TMUX=/own/server,12,0"}, []string{name + "=/own/server"}},
		{"path with spaces", []string{"TMUX=/my own/tmux server,12,0"}, []string{name + "=/my own/tmux server"}},
		{"empty", []string{"TMUX="}, nil},
		{"no path", []string{"TMUX=,12,0"}, nil},
		{"relative", []string{"TMUX=own/server,12,0"}, nil},
		{"another server than before", []string{name + "=/old/server", "TMUX=/own/server,12,0"}, []string{name + "=/own/server"}},
		{"outside tmux, already known", []string{name + "=/old/server"}, []string{name + "=/old/server"}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			got := hostEnvironment(tc.input, "/project", nil)
			if want := append(slices.Clone(tc.want), "PWD=/project", app.HostStartedByClientEnv+"=1"); !slices.Equal(got, want) {
				t.Fatalf("got  %q\nwant %q", got, want)
			}
		})
	}
}

func TestHostRecordTellsWhatDidNotReachTheHost(t *testing.T) {
	root, layout := hostTestProject(t)
	t.Setenv("MARSHAL_OPENCODE_MODEL", "synthetic/one")
	host := attachTestHost(t, root, "1.1.0")
	if again := attachTestHost(t, root, "1.1.0"); again.NotReached != "" || again.Edition != "" {
		t.Fatalf("the same terminal differs from its host: %+v", again)
	}
	t.Setenv("MARSHAL_OPENCODE_MODEL", "synthetic/two")
	if again := attachTestHost(t, root, "1.1.0"); again.NotReached != "MARSHAL_OPENCODE_MODEL" {
		t.Fatalf("not reached = %q", again.NotReached)
	}
	if data, err := os.ReadFile(hostProgramPath(layout, host.PID)); err != nil || strings.Contains(string(data), "synthetic/") {
		t.Fatalf("the record holds the value itself: %v", err)
	}
}

// A host that replaced its own program says which version it is now.
func TestRestartedHostRenewsItsRecord(t *testing.T) {
	_, layout := hostTestProject(t)
	self, alive, err := processgroup.ReferenceOf(os.Getpid())
	if err != nil || !alive {
		t.Fatal(alive, err)
	}
	if err := recordHostProgram(layout, hostProgram{Version: "1.1.0", Schema: 1, Process: self}); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		program, recorded := runningHostProgram(layout, os.Getpid())
		if !recorded {
			t.Fatal("the record is gone")
		}
		return program.Version
	}
	if renewHostProgram(layout.Root); read() != "1.1.0" {
		t.Fatal("a host that did not restart changed its record")
	}
	t.Setenv(hostRestartedEnv, "1")
	if renewHostProgram(layout.Root); read() != Version || os.Getenv(hostRestartedEnv) != "" {
		t.Fatalf("version = %s", read())
	}
}
