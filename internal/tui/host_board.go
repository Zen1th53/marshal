package tui

import (
	"context"
	"io"
	"os"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectid"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// HostBoard owns the browser Board's controller without opening a terminal.
// Its lifetime belongs to serve; obtaining or discarding a link is client work.
type HostBoard struct {
	workspace *Workspace
	server    *webboard.Server
	cancel    context.CancelFunc
	once      sync.Once
}

// hostSession is the session of the host's Board, and of every window that was
// not opened by the name of another one.
const hostSession = "default-session"

func StartHostBoard(ctx context.Context, runtime *app.Runtime, host *app.ExecutionHost) (*HostBoard, error) {
	if runtime == nil || host == nil || !runtime.IsLifecycleOwner() {
		return nil, model.ErrUnavailable
	}
	ctx, cancel := context.WithCancel(ctx)
	w := NewWorkspace(runtime.Store(), runtime.ProjectID(), hostSession)
	w.workDir = runtime.ProjectRoot()
	w.out = io.Discard
	w.uiEvents = make(chan func(), 64)
	w.AttachRuntime(runtime, projectid.ID(runtime.AdmittedProjectIdentity()))
	w.SetPollingService(runtime.StartPollingService(ctx))
	w.AttachExecutionHost(host)
	board := &HostBoard{workspace: w, cancel: cancel}
	if err := host.BindManualPlanning(w.hostManualPlanning); err != nil {
		board.Close()
		return nil, err
	}
	w.hostCommands.started = time.Now()
	if err := host.BindOwnerCommands(w.runOwnerCommand); err != nil {
		board.Close()
		return nil, err
	}
	_ = w.RefreshState(ctx)
	w.refreshHostBoardRun(ctx)
	w.startHostView(ctx)
	w.startBackground(ctx, w.followLimitLow)
	if desk := app.Adapters(); desk != nil {
		desk.OnChange(func() { w.adapterStatus.forget(); w.requestRepaint(); w.publishHostBoardSoon() })
	}
	w.resumeDeferredOwnerOrders()
	// Web actions still pass through one serialized controller loop. It owns
	// no terminal, input reader or browser opener.
	w.startBackground(ctx, func(ctx context.Context) {
		var changes boardChanges
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case fn := <-w.uiEvents:
				fn()
			case <-tick.C:
				w.followPlannerChoice()
				if !changes.changed(ctx, runtime.Store()) && !w.workRunning() {
					continue
				}
				_ = w.refreshState(ctx, false)
				w.refreshHostBoardRun(ctx)
			}
		}
	})
	w.startBackground(ctx, w.observePolling)
	w.startBackground(ctx, w.observeInboxApprovals)
	w.startHostWatch(ctx)
	// An attached window keeps no guard of its own and shows this one's card.
	w.startBackground(ctx, w.followGuard)
	if err := w.beginNewChatIfAsked(); err != nil {
		board.Close()
		return nil, err
	}
	w.continueHostedChat(ctx)
	server, err := w.webBoardServer()
	if err != nil {
		board.Close()
		return nil, err
	}
	board.server = server
	return board, nil
}

func (w *Workspace) refreshHostBoardRun(ctx context.Context) {
	w.readClosedGoal(ctx)
	m := w.marshalSession()
	if m.hostRunning.Load() {
		return
	}
	m.mu.Lock()
	service, id, provider := m.service, m.runID, m.provider
	m.mu.Unlock()
	if service == nil {
		service = w.runtime.Marshal()
		// An observation-only Board follows the current stored run. Remembering
		// its first run would hide subsequent runs for the lifetime of serve.
		id = ""
	}
	if service == nil {
		return
	}
	if id == "" {
		latest, _, err := service.Store.LatestMarshalRun(ctx, service.ProjectID)
		if err != nil {
			return
		}
		id = latest
	}
	// Prefer the host's durable review and execution observation. The stored
	// run alone does not include an amendment awaiting the owner's decision.
	if w.executionClient != nil {
		if snapshot, err := w.executionClient.Snapshot(ctx, control.MarshalExecution{ID: id}); err == nil {
			m.mu.Lock()
			if m.service == nil {
				m.runID = snapshot.MarshalExecution.RunID
			}
			m.mu.Unlock()
			w.showHostRun(ctx, m.markPaused(hostMarshalPanel(snapshot.MarshalExecution, provider)))
			return
		}
	}
	record, err := service.Store.GetMarshalRun(ctx, service.ProjectID, id)
	if err != nil {
		return
	}
	m.mu.Lock()
	if m.service == nil {
		// Observation must not install the bare read service as an execution
		// service. An explicit resume resolves and wires the persisted provider.
		m.runID = id
	}
	m.mu.Unlock()
	w.showHostRun(ctx, m.markPaused(newMarshalPanel(id, provider, record.Value, "stored Marshal run")))
}

// Link mints a one-use browser link. Only the authenticated operator transport
// should expose this method; links must never enter logs or worker envelopes.
func (b *HostBoard) Link() (string, error) {
	select {
	case <-b.server.Done():
		return "", os.ErrClosed
	default:
		return b.server.Link()
	}
}

func (b *HostBoard) LinkReused() bool { return b.server.LinkReused() }

func (b *HostBoard) CommandFailure(update *app.CommandFailureUpdate) app.CommandFailureState {
	return b.workspace.OperatorBoardFailure(update)
}

func (b *HostBoard) Done() <-chan struct{} { return b.server.Done() }

func (b *HostBoard) Close() {
	if b != nil {
		b.once.Do(func() {
			b.cancel()
			b.workspace.Close()
		})
	}
}
