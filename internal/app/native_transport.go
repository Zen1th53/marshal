package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

// NativeTransport owns provider processes independently of terminal clients.
// The composition root closes it after execution has stopped.
type NativeTransport struct {
	modelProbes   map[string]*nativeModelProbe
	modelProber   func(context.Context, string) (string, bool)
	paneProcesses map[string]int
	runtime       *Runtime
	mu            sync.Mutex
	chatMu        sync.Mutex
	closeDone     chan struct{}
	closeErr      error
	ctx           context.Context
	cancel        context.CancelFunc
	closed        bool
	launches      sync.WaitGroup
	windows       map[*driver.Handle]struct{}
	observers     sync.WaitGroup
	tasks         map[string]*nativeTask
	chat          *nativeConversation
}

type nativeConversation struct {
	provider  string
	transport *chattransport.Durable
	cleanup   func()
}

func NewNativeTransport() *NativeTransport {
	ctx, cancel := context.WithCancel(context.Background())
	return &NativeTransport{ctx: ctx, cancel: cancel, tasks: map[string]*nativeTask{}, windows: map[*driver.Handle]struct{}{}, paneProcesses: map[string]int{}, modelProbes: map[string]*nativeModelProbe{}, modelProber: NativeCurrentModel, closeDone: make(chan struct{})}
}

// NativeChat returns a borrowed transport. Closing a view does not close the
// conversation. There is one terminal event consumer at a time.
func (n *NativeTransport) NativeChat(provider string) (*chattransport.Durable, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return nil, os.ErrClosed
	}
	if n.chat == nil {
		return nil, model.ErrNotFound
	}
	if n.chat.provider != provider {
		return nil, model.ErrConflict
	}
	return n.chat.transport, nil
}

// LaunchNativeChat transfers ownership of a prepared transport only after it
// starts successfully. Reattachment returns the same outbox and process.
func (n *NativeTransport) LaunchNativeChat(ctx context.Context, provider string, tr chattransport.Transport, session chattransport.Session, cleanup func()) (*chattransport.Durable, bool, error) {
	n.chatMu.Lock()
	defer n.chatMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil, false, os.ErrClosed
	}
	if n.chat != nil {
		chat := n.chat
		n.mu.Unlock()
		if chat.provider != provider {
			return nil, false, model.ErrConflict
		}
		return chat.transport, false, nil
	}
	n.launches.Add(1)
	n.mu.Unlock()
	defer n.launches.Done()
	outbox := statepath.Path(session.Dir, "chat-outbox.json")
	if err := statepath.CheckPath(session.Dir, outbox); err != nil {
		return nil, false, err
	}
	// Admission belongs to the caller; process cancellation belongs to the host.
	if err := tr.Start(n.ctx, session); err != nil {
		return nil, false, err
	}
	durable, err := chattransport.Persisted(tr, outbox)
	if err != nil {
		_ = tr.Close()
		return nil, false, err
	}
	n.mu.Lock()
	n.chat = &nativeConversation{provider: provider, transport: durable, cleanup: cleanup}
	n.mu.Unlock()
	return durable, true, nil
}

func (n *NativeTransport) StopNativeChat() error {
	n.chatMu.Lock()
	defer n.chatMu.Unlock()
	n.mu.Lock()
	chat := n.chat
	n.chat = nil
	n.mu.Unlock()
	if chat == nil {
		return nil
	}
	err := chat.transport.Close()
	if chat.cleanup != nil {
		chat.cleanup()
	}
	return err
}
func (n *NativeTransport) Close() error {
	n.mu.Lock()
	if n.closed {
		done := n.closeDone
		n.mu.Unlock()
		<-done
		return n.closeErr
	}
	n.closed = true
	n.cancel()
	n.mu.Unlock()
	n.launches.Wait()
	n.mu.Lock()
	tasks := make([]*nativeTask, 0, len(n.tasks))
	for _, task := range n.tasks {
		tasks = append(tasks, task)
	}
	windows := make([]*driver.Handle, 0, len(n.windows))
	for handle := range n.windows {
		windows = append(windows, handle)
	}
	n.mu.Unlock()
	err := n.StopNativeChat()
	for _, handle := range windows {
		err = errors.Join(err, (driver.Native{}).Cancel(handle))
	}
	for _, task := range tasks {
		task.cancel()
		if task.view.Handle != nil {
			err = errors.Join(err, task.view.Driver.Cancel(task.view.Handle))
			<-task.monitorDone
		}
	}
	n.observers.Wait()
	n.mu.Lock()
	n.closeErr = err
	close(n.closeDone)
	n.mu.Unlock()
	return err
}

// ProbeNativeChat qualifies structured transport without starting a conversation.
func ProbeNativeChat(ctx context.Context, provider, binary string) error {
	return chattransport.Probe(ctx, provider, binary, nil)
}
func NewNativeChatTransport(provider string) (chattransport.Transport, error) {
	return chattransport.New(provider, nil)
}

// NativeChatProcessEnv preserves briefing variables and removes terminal access.
func NativeChatProcessEnv(extra []string) []string {
	var env []string
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "TMUX=") || strings.HasPrefix(e, "TMUX_PANE=") {
			continue
		}
		env = append(env, e)
	}
	return append(append(env, workerenv.NoBytecode), extra...)
}

func newHostNativeTransport(runtime *Runtime) *NativeTransport {
	transport := NewNativeTransport()
	transport.runtime = runtime
	return transport
}
