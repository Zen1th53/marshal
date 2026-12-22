package tui

import (
	"context"
	"sync"
	"time"
)

// workerLifecycle serializes admission with shutdown so Add cannot race Wait.
// It also works for workspaces and navigation views constructed by tests.
type workerLifecycle struct {
	mu     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	closed bool
	wg     sync.WaitGroup
	bound  map[context.Context]context.CancelFunc
}

func (l *workerLifecycle) context() context.Context {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ctx == nil {
		l.ctx, l.cancel = context.WithCancel(context.Background())
		if l.closed {
			l.cancel()
		}
	}
	return l.ctx
}

// bind preserves caller cancellation while also ending detached work on shutdown.
func (l *workerLifecycle) bind(ctx context.Context) context.Context {
	return l.bindUntilClose(ctx, false)
}

// An execution host keeps answering new broker calls after the Board detaches.
func (l *workerLifecycle) bindUntilClose(ctx context.Context, survivesDetach bool) context.Context {
	l.mu.Lock()
	if l.closed && survivesDetach {
		l.mu.Unlock()
		return ctx
	}
	ctx, cancel := context.WithCancel(ctx)
	if l.closed {
		cancel()
	} else {
		if l.bound == nil {
			l.bound = make(map[context.Context]context.CancelFunc)
		}
		l.bound[ctx] = cancel
	}
	l.mu.Unlock()
	context.AfterFunc(ctx, func() {
		l.mu.Lock()
		delete(l.bound, ctx)
		l.mu.Unlock()
	})
	return ctx
}

func (l *workerLifecycle) start(ctx context.Context, group *sync.WaitGroup, fn func(context.Context)) bool {
	ctx, cancel := context.WithCancel(ctx)
	ctx = l.bind(ctx)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		cancel()
		return false
	}
	l.wg.Add(1)
	if group != nil {
		group.Add(1)
	}
	go func() {
		defer l.wg.Done()
		if group != nil {
			defer group.Done()
		}
		defer cancel()
		fn(ctx)
	}()
	return true
}

func (l *workerLifecycle) stop() {
	l.mu.Lock()
	l.closed = true
	if l.cancel != nil {
		l.cancel()
	}
	for _, cancel := range l.bound {
		cancel()
	}
	l.mu.Unlock()
}

// stopped reports whether the workspace is closing.
func (l *workerLifecycle) stopped() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

func (w *Workspace) startBackground(ctx context.Context, fn func(context.Context)) bool {
	return w.workers.start(ctx, nil, fn)
}

// Marshal may hand its context to a native turn that outlives this operation.
// Keep that context until its explicit cancellation or workspace shutdown.
func (w *Workspace) startMarshalBackground(ctx context.Context, fn func(context.Context)) bool {
	ctx = w.workers.bind(ctx)
	return w.startBackground(ctx, func(context.Context) { fn(ctx) })
}

// Close cancels and joins workspace work before the caller closes its runtime
// or store. It stops the local Marshal chat. Native worker sessions retain
// their existing lifecycle.
// Close is safe to call repeatedly. A closed workspace cannot start new work.
func (w *Workspace) Close() {
	w.closeQuitAsk()
	w.noteMarshalShutdown()
	w.workers.stop()
	w.cmd.closeOperatorMemoryReads()
	w.closeNativeChat(true)
	// After the chat's undock, which binds its keys again: no Enter, Escape or
	// option is left that waits for a Board that is gone.
	w.releaseChat()
	w.closeProposalMCP()
	w.closeWebBoard()
	w.closeWebTeamReview()
	w.marshalStopFor(marshalStopShutdown)
	w.clearCommandQueue()
	w.cancelCommand()
	w.cancelGovernedDispatches()
	w.workers.wg.Wait()
	if c := w.tmuxControl.Swap(nil); c != nil {
		c.Close()
	}
	if err := w.stopWorkspaceTmuxChat(); err != nil {
		w.logTUIError("stop Marshal chat", err)
	}
	// Every Board-updating worker has stopped and joined, so this is the final
	// snapshot; the caller closes the runtime and store only after Close.
	w.saveBoardSeen()
}

// stopWorkspaceTmuxChat is shared by confirmed quit and terminal shutdown.
func (w *Workspace) stopWorkspaceTmuxChat() error {
	w.tmuxMu.Lock()
	localPane := w.tmuxActiveWins["marshal-chat"] != nil
	w.tmuxMu.Unlock()
	if w.executionHost != nil || !localPane {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return w.stopTmuxChat(ctx)
}
