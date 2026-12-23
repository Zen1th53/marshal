//go:build linux

package tui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

const crashedHostRoot = "MARSHAL_TEST_CRASHED_HOST_ROOT"

// TestHostWithOpenChatsDies is not a test. TestChatsGoOnOnceAfterACrash runs it
// as a host that is killed with two conversations open.
func TestHostWithOpenChatsDies(t *testing.T) {
	root := os.Getenv(crashedHostRoot)
	if root == "" {
		t.Skip("only for the test that kills a host")
	}
	standInProvider(t, func(string) (chattransport.Transport, error) { return newFakeChatTransport(), nil })
	t.Fatal(serveCrashHost(t.Context(), root, func(ctx context.Context, _ *app.Runtime, host *app.ExecutionHost) (app.HostBoard, error) {
		for _, l := range []app.HostLaunch{
			{ID: "goes-on", ProviderSession: "provider-1"},
			// What the environment held is not written down, so nobody can start it again.
			{ID: "stays", ProviderSession: "provider-2", Env: []string{"PATH=" + os.Getenv("PATH")}},
		} {
			l.Role, l.Provider, l.Binary = app.HostRoleSession, "claude", "/bin/true"
			if _, err := host.Sessions().Launch(ctx, l); err != nil {
				return nil, err
			}
		}
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {}
	}))
}

// serveCrashHost runs a host with no sockets of its own.
func serveCrashHost(ctx context.Context, root string, board func(context.Context, *app.Runtime, *app.ExecutionHost) (app.HostBoard, error)) error {
	return app.ServeHost(ctx, root, app.HostAdapters{
		StartBoard:   board,
		ServeRuntime: func(ctx context.Context, _ *app.Runtime, _ string) error { <-ctx.Done(); return nil },
		ServeOperator: func(ctx context.Context, _ *app.Runtime, _ *app.ExecutionHost, _ *workerlaunch.Credential, _ app.HostBoard, _ string) error {
			<-ctx.Done()
			return nil
		},
	})
}

// quietBoard is the board of a host that shows nothing.
type quietBoard struct{ done chan struct{} }

func (quietBoard) Link() (string, error) { return "", nil }
func (quietBoard) LinkReused() bool      { return false }
func (quietBoard) CommandFailure(*app.CommandFailureUpdate) app.CommandFailureState {
	return app.CommandFailureState{}
}
func (b quietBoard) Done() <-chan struct{} { return b.done }
func (quietBoard) Close()                  {}

// After a crash the next Marshal goes on with an open conversation, once. One
// that it cannot start again is a single line in Activity.
func TestChatsGoOnOnceAfterACrash(t *testing.T) {
	_, first := realControlWorkspace(t, "SESSION-crash")
	root := first.ProjectRoot()
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHostWithOpenChatsDies$")
	cmd.Env = append(os.Environ(), crashedHostRoot+"="+root)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exit) || !exit.Sys().(syscall.WaitStatus).Signaled() {
		t.Fatalf("the host was not killed: %v\n%s", err, out)
	}

	started := make(chan *fakeChatTransport, 8)
	standInProvider(t, func(string) (chattransport.Transport, error) {
		chat := newFakeChatTransport()
		started <- chat
		return chat, nil
	})
	serving, stop := context.WithCancel(context.Background())
	opened, ended := make(chan *Workspace, 1), make(chan error, 1)
	go func() {
		ended <- serveCrashHost(serving, root, func(_ context.Context, rt *app.Runtime, host *app.ExecutionHost) (app.HostBoard, error) {
			w := NewWorkspace(rt.Store(), rt.ProjectID(), "SESSION-after")
			w.workDir = root
			w.AttachRuntime(rt, projectid.ID(rt.AdmittedProjectIdentity()))
			w.AttachExecutionHost(host)
			opened <- w
			return quietBoard{make(chan struct{})}, nil
		})
	}()
	var w *Workspace
	select {
	case w = <-opened:
	case err := <-ended:
		stop()
		t.Fatalf("the next host ended at once: %v", err)
	}
	t.Cleanup(func() { w.Close(); stop(); <-ended })

	const line = "not every conversation goes on by itself"
	chatWaitFor(t, "the line in Activity", func() bool { return strings.Contains(ruleActivity(w), line) })
	// The attempt is over: the line comes after the last conversation.
	if len(started) != 1 {
		t.Fatalf("%d conversations were started, want one", len(started))
	}
	if got := (<-started).SessionID(); got != "provider-1" {
		t.Errorf("the provider goes on with %q", got)
	}
	activity := ruleActivity(w)
	if strings.Count(activity, line) != 1 || !strings.Contains(activity, "conversation stays: ") || strings.Contains(activity, "conversation goes-on: ") {
		t.Errorf("Activity:\n%s", activity)
	}
	all := w.executionHost.Sessions().Conversations()
	at := slices.IndexFunc(all, func(c app.HostConversation) bool { return c.ID == "stays" })
	if len(all) != 2 || at < 0 || all[at].Recovery.State != app.HostRecoveryLost {
		t.Errorf("conversations after the start: %+v", all)
	}
}
