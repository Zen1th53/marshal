package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// HostBoard is the browser controller owned by the application host.
type HostBoard interface {
	Link() (string, error)
	LinkReused() bool
	CommandFailure(*CommandFailureUpdate) CommandFailureState
	Done() <-chan struct{}
	Close()
}

// CommandFailureState is the host's current Board status. A cleared status
// retains its sequence so clients can recognize delayed reports.
type CommandFailureState struct {
	Sequence uint64
	Text     string
	Receipt  CommandFailureReceipt
}

// CommandFailureReceipt identifies the acknowledged terminal update and, for
// a report, the sequence originally assigned to it by the host.
type CommandFailureReceipt struct {
	UpdateNumber   uint64
	ReportSequence uint64
}

// CommandFailureUpdate reports a reason or dismisses one observed sequence.
type CommandFailureUpdate struct {
	Text            string
	DismissSequence uint64
	TerminalID      string
	UpdateNumber    uint64
}

// HostAdapters supply presentation and socket adapters without giving them
// ownership of the runtime, execution, transport, brokers or recovery.
type HostAdapters struct {
	StartBoard    func(context.Context, *Runtime, *ExecutionHost) (HostBoard, error)
	ServeRuntime  func(context.Context, *Runtime, string) error
	ServeOperator func(context.Context, *Runtime, *ExecutionHost, *workerlaunch.Credential, HostBoard, string) error
}

// ServeHost is the application's lifecycle composition. Every listener and
// background service shares its cancellation; terminal clients own none of it.
func ServeHost(ctx context.Context, root string, adapters HostAdapters) (result error) {
	if adapters.StartBoard == nil || adapters.ServeRuntime == nil || adapters.ServeOperator == nil {
		return errors.New("host adapters are incomplete")
	}
	byClient, restore := takeStartedByClient()
	defer restore()
	layout, err := Bootstrap(ctx, root)
	if err != nil {
		return err
	}
	runtime, err := OpenWithOptions(ctx, root, Options{RequireLifecycleOwner: true})
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, runtime.Close()) }()
	// What a crashed host left running ends before anything new starts.
	var notices []string
	children, err := OpenHostChildren(ctx, runtime)
	if err != nil {
		notices = append(notices, "Marshal could not check for processes that an earlier run left behind: "+err.Error())
	} else {
		defer children.Close()
		notices = append(notices, leftoverNotices(children)...)
	}
	host, err := NewExecutionHost(runtime)
	if err != nil {
		return err
	}
	// The journal closes after everything that writes to it has ended.
	sessions, err := newHostSessions(ctx, host)
	defer func() { result = errors.Join(result, sessions.close()) }()
	defer func() { result = errors.Join(result, host.Shutdown(context.Background())) }()
	defer func() { result = errors.Join(result, sessions.stop()) }()
	if err != nil {
		notices = append(notices, "Marshal could not read the project's saved conversations: "+err.Error())
	}
	lifetime := newHostLifetime(host, sessions, byClient)
	hostParts.Store(host, lifetime)
	defer hostParts.Delete(host)
	credential, err := workerlaunch.EnsureOperator(ctx)
	if err != nil {
		return err
	}
	operatorSocket, err := workerlaunch.OperatorSocket(layout.RuntimeDir)
	if err != nil {
		return err
	}
	serveCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The machine guard starts first: stored work may go on from here.
	runtime.startPollingService(serveCtx, host.hub)
	if err := host.StartRecovery("default-session"); err != nil {
		return err
	}
	if !testing.Testing() { // a test never downloads an adapter
		defer openAdapterDesk(serveCtx, runtime.tellOwner)()
	}
	started, err := adapters.StartBoard(serveCtx, runtime, host)
	if err != nil {
		return err
	}
	defer started.Close()
	board := &lifetimeBoard{HostBoard: started}
	lifetime.board = board
	if len(notices) > 0 {
		board.CommandFailure(&CommandFailureUpdate{Text: startNotices(notices), TerminalID: "host", UpdateNumber: 1})
	}
	// PID metadata is diagnostic. The kernel owner lock precedes publication.
	if err := os.WriteFile(layout.PID, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0600); err != nil {
		return err
	}
	defer os.Remove(layout.PID)
	results := make(chan error, 3)
	go func() { results <- adapters.ServeRuntime(serveCtx, runtime, layout.Socket) }()
	go func() {
		results <- adapters.ServeOperator(serveCtx, runtime, host, credential, board, operatorSocket)
	}()
	go func() {
		select {
		case <-board.Done():
			if serveCtx.Err() == nil {
				results <- errors.New("Board server stopped")
				return
			}
		case <-serveCtx.Done():
		}
		results <- nil
	}()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		lifetime.run(serveCtx, cancel)
	}()
	err = <-results
	cancel()
	<-ended
	return errors.Join(err, <-results, <-results)
}

// hostNoticeBytes bounds each notice about the start of the host, and
// hostNoticeCount how many of them the Board shows.
const (
	hostNoticeBytes = 600
	hostNoticeCount = 5
)

// startNotices is what the Board says about the start of the host. A long
// notice is cut by itself, and those left out are counted.
func startNotices(notices []string) string {
	shown := make([]string, 0, hostNoticeCount+1)
	for _, notice := range notices[:min(len(notices), hostNoticeCount)] {
		shown = append(shown, boundedRedacted(redactWorkerDiagnostic(notice), hostNoticeBytes))
	}
	if more := len(notices) - hostNoticeCount; more > 0 {
		shown = append(shown, fmt.Sprintf("And %d more like these.", more))
	}
	return strings.Join(shown, " ")
}

// leftoverNotices tells the owner which processes of a crashed host still run.
func leftoverNotices(children *HostChildren) []string {
	notices := make([]string, 0, len(children.Left))
	for _, left := range children.Left {
		text := "An earlier run may have left processes behind"
		if left.Program != "" {
			text = "An earlier run left " + left.Program + " behind"
			if len(left.Running) > 0 {
				text += fmt.Sprintf(" (process %d)", left.Running[0].PID)
			}
		}
		notices = append(notices, text+", and Marshal did not stop it: "+left.Reason+".")
	}
	return notices
}
