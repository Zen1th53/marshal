package legacycentre

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
)

const boardRole = "MARSHAL_LEGACY_TEST_BOARD"

// TestMain also plays the Board of an older Marshal: it holds the project's
// lock until it is told to end.
func TestMain(m *testing.M) {
	path := os.Getenv(boardRole)
	if path == "" {
		settleWait = 100 * time.Millisecond
		os.Exit(m.Run())
	}
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	if path != "-" {
		lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil || syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			os.Exit(3)
		}
		defer lock.Close()
	}
	fmt.Println("ready")
	if os.Getenv(boardRole+"_DEAF") != "" {
		<-term
	}
	<-term
	os.Exit(0)
}

const instanceID = "6f0b6a52-3c0c-4a5e-9d53-0c7c4f1f8a11"

func newProject(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".marshal", "runtime"), 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// start runs a process of this test and collects it when it ends.
func start(t *testing.T, cmd *exec.Cmd) (pid int, gone <-chan struct{}) {
	t.Helper()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	return cmd.Process.Pid, done
}

// startBoard plays a running older Marshal. With locked false it is a Board
// that does not hold the project.
func startBoard(t *testing.T, root string, locked bool, env ...string) (int, <-chan struct{}) {
	t.Helper()
	lock := "-"
	if locked {
		lock = filepath.Join(root, ".marshal", "runtime-owner.lock")
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(append(os.Environ(), boardRole+"="+lock), env...)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	cmd.Stdout = writer
	pid, gone := start(t, cmd)
	_ = writer.Close()
	if _, err := io.ReadFull(reader, make([]byte, len("ready"))); err != nil {
		t.Fatalf("the played Board did not start: %v", err)
	}
	return pid, gone
}

// startPane runs a program that leads its own session, as a pane's does.
func startPane(t *testing.T) (int, <-chan struct{}) {
	t.Helper()
	cmd := exec.Command("/bin/sleep", "120")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return start(t, cmd)
}

// endedPID is the number of a process that has ended.
func endedPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// recordedStart is the start of pid the way 0.9.2 and 1.0.x stored it.
func recordedStart(t *testing.T, pid int) string {
	t.Helper()
	ref, alive, err := processgroup.ReferenceOf(pid)
	if err != nil || !alive {
		t.Fatalf("process %d: alive=%v, %v", pid, alive, err)
	}
	if runtime.GOOS != "linux" {
		return ref.Start
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(boot)) + ":" + ref.Start
}

// writeLaunch stores a launch record byte for byte in the old form.
func writeLaunch(t *testing.T, root, name, recordRoot string, pid int, start string) {
	t.Helper()
	write(t, filepath.Join(root, ".marshal", "runtime", "control-centre-instance"), instanceID+"\n")
	quoted, _ := json.Marshal(recordRoot)
	write(t, filepath.Join(root, ".marshal", "runtime", "control-centre-launches", instanceID, name),
		fmt.Sprintf(`{"PID":%d,"Start":%q,"Dir":%s,"Root":%s,"ID":%q}`+"\n", pid, start, quoted, quoted, instanceID))
}

func writePane(t *testing.T, root, project, role string, pid int, supervisor string) {
	t.Helper()
	write(t, filepath.Join(root, ".marshal", "tmux-panes", "pane-"+strconv.Itoa(pid)+".json"),
		fmt.Sprintf(`{"state_namespace":".marshal","launch_origin":"operator","execution_run_id":"","canonical_task_id":"","run_id":"","project":%q,"session":"marshal-synthetic-%s","id":"synthetic","role":%q,"task_id":"T1","provider":"claude","label":"","window":"","pane":"%%%d","pane_pid":%d,"supervisor":%s,"outcome":"working"}`,
			project, project, role, pid, pid, supervisor))
}

const noSupervisor = `{"pid":0,"start":""}`

func detect(t *testing.T, root string) Centre {
	t.Helper()
	centre, err := Detect(root)
	if err != nil {
		t.Fatal(err)
	}
	return centre
}

// The versions differ in files beside the records, not in the records.
func TestStoredLayoutsOfOlderVersions(t *testing.T) {
	layouts := map[string][]string{
		"0.9.2": {"runtime/control-centre-start.lock", "runtime/control-centre-binary", "state.db"},
		"1.0.0": {"runtime/control-centre-start.lock", "runtime/control-centre-binary", "state.db", "tmux-chat.json"},
		"1.0.8": {"runtime/control-centre-start.lock", "runtime/control-centre-binary", "state.db", "tmux-chat.json", "logs/tui-child.status", "tmux-outcomes/synthetic.json"},
	}
	for version, files := range layouts {
		t.Run(version, func(t *testing.T) {
			root := newProject(t)
			for _, name := range files {
				write(t, filepath.Join(root, ".marshal", name), "{}\n")
			}
			if centre := detect(t, root); centre.State != Gone {
				t.Fatalf("a closed project: %+v", centre)
			}
			pid, gone := startBoard(t, root, true)
			chat, _ := startPane(t)
			writeLaunch(t, root, "owner", root, pid, recordedStart(t, pid))
			writeLaunch(t, root, strconv.Itoa(chat), root, chat, recordedStart(t, chat))
			writePane(t, root, projectid.PathHash(root), "marshal-chat", chat, noSupervisor)
			centre := detect(t, root)
			want := Process{PID: chat, Kind: Chat, Provider: "claude", Proven: true}
			if centre.State != Running || centre.Board.PID != pid || len(centre.Processes) != 1 || centre.Processes[0] != want {
				t.Fatalf("a running older Marshal: %+v", centre)
			}
			if err := centre.Stop(t.Context()); err != nil {
				t.Fatal(err)
			}
			<-gone
			// Its chat is still there: it is reported and was not touched.
			if centre = detect(t, root); centre.State != Leftover || len(centre.Processes) != 1 || !centre.ConversationMayRun() {
				t.Fatalf("after the stop: %+v", centre)
			}
		})
	}
}

func TestNothingOfAnOlderMarshal(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if centre := detect(t, root); centre.State != Gone {
		t.Fatalf("a new folder: %+v", centre)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatalf("looking created %v", entries)
	}
	if _, err := Detect(filepath.Join(root, "missing")); err == nil {
		t.Error("a missing folder was accepted")
	}
}

func TestFreeLockWithLiveOldChat(t *testing.T) {
	root := newProject(t)
	write(t, filepath.Join(root, ".marshal", "runtime-owner.lock"), "")
	chat, gone := startPane(t)
	writePane(t, root, projectid.PathHash(root), "marshal-chat", chat, noSupervisor)
	centre := detect(t, root)
	// Without a start time this is a suspicion, and the answer says so.
	if want := (Process{PID: chat, Kind: Chat, Provider: "claude"}); centre.State != Leftover ||
		len(centre.Processes) != 1 || centre.Processes[0] != want || !centre.ConversationMayRun() {
		t.Fatalf("live chat: %+v", centre)
	}
	if err := centre.Stop(t.Context()); err == nil {
		t.Error("a suspicion was enough to stop something")
	}
	if err := syscall.Kill(chat, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	<-gone
	if centre = detect(t, root); centre.State != Gone {
		t.Fatalf("the chat has ended: %+v", centre)
	}
}

// The chat's first program can end before the ones it started.
func TestOldChatWithoutItsLeader(t *testing.T) {
	root := newProject(t)
	cmd := exec.Command("/bin/sh", "-c", "sleep 120 & exit 0")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	group := cmd.Process.Pid
	t.Cleanup(func() { _ = syscall.Kill(-group, syscall.SIGKILL) })
	writePane(t, root, projectid.PathHash(root), "marshal-chat", group, noSupervisor)
	if centre := detect(t, root); centre.State != Leftover {
		t.Fatalf("the rest of the chat was missed: %+v", centre)
	}
}

func TestReusedProcessNumber(t *testing.T) {
	other := exec.Command("/bin/sleep", "120") // not a session leader
	pid, _ := start(t, other)
	stale := recordedStart(t, pid) + "1"

	t.Run("board", func(t *testing.T) {
		root := newProject(t)
		writeLaunch(t, root, "owner", root, pid, stale)
		if centre := detect(t, root); centre.State != Gone {
			t.Fatalf("%+v", centre)
		}
	})
	t.Run("board, project held", func(t *testing.T) {
		root := newProject(t)
		startBoard(t, root, true)
		writeLaunch(t, root, "owner", root, pid, stale)
		centre := detect(t, root)
		if centre.State != Held {
			t.Fatalf("%+v", centre)
		}
		if err := centre.Stop(t.Context()); err == nil {
			t.Error("an unidentified holder was accepted for stopping")
		}
	})
	t.Run("chat, no start time", func(t *testing.T) {
		root := newProject(t)
		writePane(t, root, projectid.PathHash(root), "marshal-chat", pid, noSupervisor)
		if centre := detect(t, root); centre.State != Gone {
			t.Fatalf("%+v", centre)
		}
	})
	t.Run("chat, launch record disagrees", func(t *testing.T) {
		root := newProject(t)
		leader, _ := startPane(t)
		writeLaunch(t, root, strconv.Itoa(leader), root, leader, stale)
		writePane(t, root, projectid.PathHash(root), "marshal-chat", leader, noSupervisor)
		if centre := detect(t, root); centre.State != Gone {
			t.Fatalf("%+v", centre)
		}
	})
	t.Run("between looking and stopping", func(t *testing.T) {
		root := newProject(t)
		centre := Centre{State: Running, Root: root, Board: processgroup.Reference{PID: pid, Start: "1"}}
		if err := centre.Stop(t.Context()); err != nil {
			t.Fatalf("the recorded Board is gone, which is what was asked: %v", err)
		}
	})
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("the unrelated process was signalled: %v", err)
	}
}

func TestMissingOrForeignRecord(t *testing.T) {
	for name, prepare := range map[string]func(*testing.T, string, int){
		"no record": func(*testing.T, string, int) {},
		"instance without owner": func(t *testing.T, root string, _ int) {
			write(t, filepath.Join(root, ".marshal", "runtime", "control-centre-instance"), instanceID+"\n")
		},
		"instance leads out of the folder": func(t *testing.T, root string, _ int) {
			write(t, filepath.Join(root, ".marshal", "runtime", "control-centre-instance"), "../../../../elsewhere/runtime/owner00\n")
		},
		"broken owner": func(t *testing.T, root string, pid int) {
			writeLaunch(t, root, "owner", root, pid, recordedStart(t, pid))
			write(t, filepath.Join(root, ".marshal", "runtime", "control-centre-launches", instanceID, "owner"), "{")
		},
		"copied from another folder": func(t *testing.T, root string, pid int) {
			writeLaunch(t, root, "owner", "/somewhere/else", pid, recordedStart(t, pid))
			writePane(t, root, "00000000", "marshal-chat", pid, noSupervisor)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t)
			pid, _ := startBoard(t, root, true)
			prepare(t, root, pid)
			if centre := detect(t, root); centre.State != Held || len(centre.Processes) != 0 {
				t.Fatalf("%+v", centre)
			}
		})
	}
}

func TestAliasedStateFolderIsRefused(t *testing.T) {
	root := newProject(t)
	other := newProject(t)
	if err := os.RemoveAll(filepath.Join(root, ".marshal")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, ".marshal"), filepath.Join(root, ".marshal")); err != nil {
		t.Fatal(err)
	}
	if _, err := Detect(root); err == nil {
		t.Error("the state of another project was read")
	}
}

// A Board can run without holding the project, while it opens or closes or
// beside a background Marshal.
func TestRunningBoardWithFreeLock(t *testing.T) {
	root := newProject(t)
	pid, _ := startBoard(t, root, false)
	writeLaunch(t, root, "owner", root, pid, recordedStart(t, pid))
	if centre := detect(t, root); centre.State != Running {
		t.Fatalf("%+v", centre)
	}
}

func TestWorkersAndPrograms(t *testing.T) {
	root := newProject(t)
	worker, _ := startPane(t)
	supervised, _ := startPane(t)
	ref, alive, err := processgroup.ReferenceOf(supervised)
	if err != nil || !alive {
		t.Fatal(alive, err)
	}
	supervisor, _ := json.Marshal(ref)
	writeLaunch(t, root, "owner", root, endedPID(t), "1:1")
	writePane(t, root, projectid.PathHash(root), "worker", worker, noSupervisor)
	writePane(t, root, projectid.PathHash(root), "worker", endedPID(t), string(supervisor))
	centre := detect(t, root)
	proven := map[int]bool{}
	for _, process := range centre.Processes {
		if process.Kind != Worker || process.Task != "T1" {
			t.Errorf("%+v", process)
		}
		proven[process.PID] = process.Proven
	}
	if centre.State != Leftover || len(proven) != 2 || proven[worker] || !proven[supervised] || centre.ConversationMayRun() {
		t.Fatalf("workers: %+v", centre)
	}
	// A program without a stated purpose can be a conversation.
	writeLaunch(t, root, strconv.Itoa(supervised), root, supervised, recordedStart(t, supervised))
	program, _ := startPane(t)
	writeLaunch(t, root, strconv.Itoa(program), root, program, recordedStart(t, program))
	centre = detect(t, root)
	if len(centre.Processes) != 3 || !centre.ConversationMayRun() {
		t.Fatalf("with a program: %+v", centre)
	}
}

func TestStopWaitsAndNeverForces(t *testing.T) {
	old := stopWait
	stopWait = 5500 * time.Millisecond
	t.Cleanup(func() { stopWait = old })
	root := newProject(t)
	pid, _ := startBoard(t, root, true, boardRole+"_DEAF=1")
	writeLaunch(t, root, "owner", root, pid, recordedStart(t, pid))
	centre := detect(t, root)
	if err := centre.Stop(t.Context()); err == nil || !strings.Contains(err.Error(), strconv.Itoa(pid)) {
		t.Fatalf("a Board that does not end: %v", err)
	}
	if again := detect(t, root); again.State != Running || again.Board != centre.Board {
		t.Fatalf("it was ended by force: %+v", again)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := centre.Stop(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if again := detect(t, root); again.State != Running {
		t.Fatalf("a cancelled stop reached the Board: %+v", again)
	}
	if err := centre.Stop(t.Context()); err != nil {
		t.Fatalf("asked again: %v", err)
	}
}

// Expected values follow the naming of 0.9.2 to 1.0.8. Sessions that run now
// carry them.
func TestSessionNameIsUnchanged(t *testing.T) {
	for root, want := range map[string]string{
		"/synthetic/project":       "marshal-project-",
		"/synthetic/my app (v2).x": "marshal-my-app--v2--x-",
		"/synthetic/...":           "marshal-proj-",
		"/synthetic/loyiha_ўз-1":   "marshal-loyiha_---1-",
	} {
		if got := sessionName(root); got != want+projectid.PathHash(root) {
			t.Errorf("%s: %s, want %s…", root, got, want)
		}
	}
	if got := sessionName("/synthetic/project"); got != "marshal-project-9dcc5e60" {
		t.Errorf("fixed name: %s", got)
	}
}

func TestAttachCommand(t *testing.T) {
	// A socket path is short by law, so not below t.TempDir().
	base, err := os.MkdirTemp("/tmp", "it's ")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	t.Setenv("TMUX_TMPDIR", "")
	t.Setenv("TMPDIR", base)
	centre := Centre{Root: "/synthetic/project"}
	dir := filepath.Join(base, fmt.Sprintf("marshal-tmux-%d", os.Getuid()), fmt.Sprintf("tmux-%d", os.Getuid()))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	mine := func() []string {
		var commands []string
		for _, command := range centre.AttachCommands() {
			// A real older Marshal of this user may have a server of its own.
			if strings.Contains(command, filepath.Base(base)[5:]) {
				commands = append(commands, command)
			}
		}
		return commands
	}
	socket := filepath.Join(dir, "default")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	quoted := "'" + strings.ReplaceAll(socket, "'", `'\''`) + "'"
	want := "tmux -S " + quoted + " attach -t '=" + sessionName(centre.Root) + "'"
	if got := mine(); len(got) != 1 || got[0] != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	// What a shell makes of it is one path and one name.
	out, err := exec.Command("/bin/sh", "-c", strings.Replace(want, "tmux", "printf '%s\\n'", 1)).Output()
	if err != nil || string(out) != "-S\n"+socket+"\nattach\n-t\n="+sessionName(centre.Root)+"\n" {
		t.Fatalf("the shell reads %q, %v", out, err)
	}
	_ = listener.Close()
	if got := mine(); len(got) != 0 {
		t.Fatalf("a socket nobody listens on was offered: %q", got)
	}
}

func TestNothingCallsTmux(t *testing.T) {
	shim := tmuxshim.Install(t)
	root := newProject(t)
	pid, _ := startBoard(t, root, true)
	chat, _ := startPane(t)
	writeLaunch(t, root, "owner", root, pid, recordedStart(t, pid))
	writePane(t, root, projectid.PathHash(root), "marshal-chat", chat, noSupervisor)
	centre := detect(t, root)
	_ = centre.AttachCommands()
	if err := centre.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(chat, 0); err != nil {
		t.Errorf("the chat was touched: %v", err)
	}
	shim.AssertNoCalls()
}
