package app

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// HostBoard is the browser controller owned by the application host.
type HostBoard interface {
	Link() (string, error)
	LinkReused() bool
	Done() <-chan struct{}
	Close()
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
	layout, err := Bootstrap(ctx, root)
	if err != nil {
		return err
	}
	runtime, err := OpenWithOptions(ctx, root, Options{RequireLifecycleOwner: true})
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, runtime.Close()) }()
	host, err := NewExecutionHost(runtime)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, host.Shutdown(context.Background())) }()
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
	if err := host.StartRecovery("default-session"); err != nil {
		return err
	}
	runtime.startPollingService(serveCtx, host.hub)
	board, err := adapters.StartBoard(serveCtx, runtime, host)
	if err != nil {
		return err
	}
	defer board.Close()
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
	err = <-results
	cancel()
	return errors.Join(err, <-results, <-results)
}
