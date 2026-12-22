package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

// NativeTransport owns provider processes independently of terminals. The
// Marshal's own is a conversation of HostSessions, which every surface shares.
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
	left          *leftConversation // for the next conversation
	sessions      *HostSessions     // of a host that has none of its own
}

// nativeConversation is the Marshal's conversation of this host.
type nativeConversation struct {
	provider string
	sessions *HostSessions
	session  *HostSession
	workMode string // HostChatLaunch.WorkMode of the launch it runs with
	cleanup  func()
}

// leftConversation is the conversation that a change of the work mode ended.
type leftConversation struct {
	session *HostSession
	level   startedWith // confirmed owner choice at the mode change
	turn    string      // the turn that was cut off, as the transcript has it, or empty
}

// HostChatLaunch is a prepared start of the Marshal's conversation. The table of
// providers decides what comes of it, so its ID and Role are not read.
type HostChatLaunch struct {
	HostLaunch
	// Conversation is the host's ID of the conversation that was open last, or
	// empty. It is continued only when ProviderSession continues the same session
	// of the provider, or when that conversation has no session yet. Otherwise the
	// one that opens goes on with it: it repeats its turns and the provider is
	// told about them.
	Conversation string
	// WorkMode is the project's work mode that everything in this launch was
	// prepared for, or empty when that is not certain; see ChatWorkMode.
	WorkMode string
	// Cleanup removes what the provider process was started with. It is called
	// once, after the conversation has ended.
	Cleanup func()
}

func NewNativeTransport() *NativeTransport {
	ctx, cancel := context.WithCancel(context.Background())
	return &NativeTransport{ctx: ctx, cancel: cancel, tasks: map[string]*nativeTask{}, windows: map[*driver.Handle]struct{}{}, paneProcesses: map[string]int{}, modelProbes: map[string]*nativeModelProbe{}, modelProber: NativeCurrentModel, closeDone: make(chan struct{})}
}

// NativeChat returns a new view of the Marshal's conversation. Any number of
// views can be open, and closing one does not close the conversation.
func (n *NativeTransport) NativeChat(provider string) (*HostChat, error) {
	n.mu.Lock()
	closed, chat := n.closed, n.chat
	n.mu.Unlock()
	if closed {
		return nil, os.ErrClosed
	}
	if chat == nil {
		return nil, model.ErrNotFound
	}
	if open, err := chat.sessions.Session(chat.session.ID()); err != nil || open != chat.session {
		// It was closed as a conversation of the host.
		n.forget(chat)
		return nil, model.ErrNotFound
	}
	if chat.provider != providerspec.Canonical(provider) {
		return nil, model.ErrConflict
	}
	return newHostChat(chat.session), nil
}

// ChatWorkMode is the work mode that the Marshal's open conversation was started
// for. It is empty when none is open or the mode is not known.
func (n *NativeTransport) ChatWorkMode() string {
	n.mu.Lock()
	chat := n.chat
	n.mu.Unlock()
	if chat == nil {
		return ""
	}
	if open, err := chat.sessions.Session(chat.session.ID()); err != nil || open != chat.session {
		return ""
	}
	return chat.workMode
}

// forget drops a conversation that has ended.
func (n *NativeTransport) forget(chat *nativeConversation) {
	n.mu.Lock()
	mine := n.chat == chat
	if mine {
		n.chat = nil
	}
	n.mu.Unlock()
	if mine && chat.cleanup != nil {
		chat.cleanup()
	}
}

// LaunchNativeChat opens the Marshal's conversation in this host and returns a
// view of it. While it is open, another launch returns a view of the same one and
// starts nothing. l.Cleanup is taken over only when fresh is true. The provider
// belongs to the host and goes on when ctx ends.
//
// ErrOtherRights: it runs with the rights of the other work mode. Nothing was
// changed; the caller ends it before it launches again.
func (h *ExecutionHost) LaunchNativeChat(ctx context.Context, l HostChatLaunch) (chat *HostChat, fresh bool, err error) {
	n := h.nativeTransport
	n.chatMu.Lock()
	defer n.chatMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	l.Provider, l.Role = providerspec.Canonical(l.Provider), HostRoleMarshal
	if open, err := n.NativeChat(l.Provider); !errors.Is(err, model.ErrNotFound) {
		if err == nil && !open.HasRightsOf(l.Free) {
			_ = open.Close()
			return nil, false, otherRights()
		}
		return open, false, err
	}
	sessions, err := n.conversations(ctx, h)
	if err != nil {
		return nil, false, err
	}
	n.mu.Lock()
	left := n.left
	n.mu.Unlock()
	if l.ID = sessions.continued(l); left != nil && l.ID == left.session.ID() && l.ProviderSession == "" {
		l.ID = "" // the provider never named it, so it cannot go on
	}
	l.Follows = sessions.followed(l)
	if l.Follows == "" && left != nil && l.ID != left.session.ID() {
		l.Follows = left.session.ID()
	}
	if left != nil && l.Provider == left.session.provider {
		// A replacement can itself be resumed on the next mode change.
		// Never transfer a choice to a different saved conversation.
		if l.ID == left.session.ID() || l.ID == "" && l.Follows == left.session.ID() {
			l.restartLevel = left.level
		}
	}
	session, fresh, err := sessions.start(ctx, l.HostLaunch)
	if err != nil {
		if session != nil && fresh {
			_ = sessions.CloseSession(session.ID())
		}
		return nil, false, err
	}
	n.mu.Lock()
	n.chat = &nativeConversation{provider: l.Provider, sessions: sessions, session: session}
	if fresh {
		n.chat.cleanup, n.chat.workMode = l.Cleanup, l.WorkMode
	}
	n.left = nil
	n.mu.Unlock()
	if fresh && l.Follows != "" {
		session.takeWaiting(ctx, l.Follows)
	}
	view := newHostChat(session)
	if fresh {
		view.since = 0 // a message that waited may have been answered already
	}
	return view, fresh, nil
}

// conversations are those of the host. A host that ends with its terminal has
// none, so its chat gets its own, which end with this transport.
func (n *NativeTransport) conversations(ctx context.Context, h *ExecutionHost) (*HostSessions, error) {
	if sessions := h.Sessions(); sessions != nil {
		return sessions, nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return nil, os.ErrClosed
	}
	if n.sessions == nil {
		sessions, err := newHostSessions(ctx, h)
		if err != nil {
			_ = sessions.close()
			return nil, err
		}
		n.sessions = sessions
	}
	return n.sessions, nil
}

// continued is the ID of the conversation that a launch goes on with, or empty
// for a new one.
func (s *HostSessions) continued(l HostChatLaunch) string {
	id := ""
	for _, c := range s.Conversations() {
		if c.Provider != l.Provider || c.ProviderSession != l.ProviderSession {
			continue
		}
		if c.ID == l.Conversation {
			return c.ID
		}
		// Without a session of the provider only the named one can be meant.
		if id == "" && c.ProviderSession != "" {
			id = c.ID
		}
	}
	return id
}

// followed is the Marshal's conversation that was open last, when the launch goes
// on with it in another one: the provider changed, or it cannot continue its own
// session. It is empty when the launch names none, as for a new conversation.
func (s *HostSessions) followed(l HostChatLaunch) string {
	before, ok := s.conversation(l.Conversation)
	if !ok || before.ID == l.ID || before.Role == HostRoleSession || s.isOpen(before.ID) {
		return ""
	}
	return before.ID
}

// StopNativeChat ends the Marshal's conversation: its provider process and what
// that was started with. The history and the waiting messages stay.
func (n *NativeTransport) StopNativeChat() error {
	_, err := n.stopChat("")
	return err
}

// StopNativeChatForMode is StopNativeChat because the work mode changed to mode.
// An answer to the owner that is being written is cut off, and the journal says
// so. The conversation that is opened next shows it too, and takes the messages
// that waited. cut reports that there was such an answer.
func (n *NativeTransport) StopNativeChatForMode(mode string) (cut bool, err error) {
	return n.stopChat(mode)
}

func (n *NativeTransport) stopChat(mode string) (cut bool, err error) {
	n.chatMu.Lock()
	defer n.chatMu.Unlock()
	n.mu.Lock()
	chat := n.chat
	if mode == "" {
		n.left = nil
	}
	n.mu.Unlock()
	if chat == nil {
		return false, nil
	}
	if open, gone := chat.sessions.Session(chat.session.ID()); gone == nil && open == chat.session {
		if mode != "" {
			left := &leftConversation{session: chat.session, turn: chat.session.cutOff(mode)}
			if d, ok := chat.session.driver.(*hostedDriver); ok {
				left.level = d.ownerLevel()
			}
			cut = left.turn != ""
			n.mu.Lock()
			n.left = left
			n.mu.Unlock()
		}
		err = chat.sessions.CloseSession(chat.session.ID())
	}
	n.forget(chat)
	return cut, err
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
	sessions := n.sessions
	n.mu.Unlock()
	var err error
	if sessions != nil {
		// This also ends a launch that is under way.
		err = sessions.stop()
	}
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
	err = errors.Join(err, n.StopNativeChat())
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
	if sessions != nil {
		err = errors.Join(err, sessions.close())
	}
	n.mu.Lock()
	n.closeErr = err
	close(n.closeDone)
	n.mu.Unlock()
	return err
}

// NativeChatProcessEnv preserves briefing variables. A provider must not reach
// the terminal program that Marshal was started in, so its variables are removed.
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
