package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/projectknowledge"
	"github.com/Zen1th53/marshal/internal/store"
)

// ErrKnowledgeIndexing is returned when a caller's context expires or asks not
// to block while the initial project knowledge index is still being built.
var ErrKnowledgeIndexing = errors.New("project knowledge is still indexing")

// KnowledgeIndexStatus describes the current state of background project
// knowledge indexing for a Runtime.
type KnowledgeIndexStatus struct {
	Pending  bool
	Indexing bool
	Done     bool
	Phase    string // "scan" or "index"
	Count    int
	Total    int
	Err      error
}

// ProgressLine returns a concise operator-facing progress string while
// indexing is active, or "" when indexing is not running.
func (s KnowledgeIndexStatus) ProgressLine() string {
	if !s.Indexing && !s.Pending {
		return ""
	}
	if s.Total > 0 {
		if s.Phase == "scan" {
			return fmt.Sprintf("Indexing this project: scanning %s of %s files", formatCommaInt(s.Count), formatCommaInt(s.Total))
		}
		return fmt.Sprintf("Indexing this project: %s of %s files", formatCommaInt(s.Count), formatCommaInt(s.Total))
	}
	return "Indexing this project…"
}

func formatCommaInt(n int) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(s) % 3
	if rem == 0 {
		rem = 3
	}
	b.WriteString(s[:rem])
	for i := rem; i < len(s); i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

type knowledgeIndexState struct {
	mu           sync.Mutex
	pending      bool
	started      bool
	done         bool
	doneCh       chan struct{}
	cancel       context.CancelFunc
	previousRoot string
	phase        string
	count        int
	total        int
	err          error
	listeners    []func(KnowledgeIndexStatus)
	ensureFn     func(context.Context, project.Layout, ...string) error
}

// newKnowledgeIndexState records a deferred index: nothing is read, hashed
// or indexed until a function that needs the index asks for it
// (StartKnowledgeIndex, WaitKnowledgeIndex or knowledgeIndexReady).
func newKnowledgeIndexState(previousRoot string) *knowledgeIndexState {
	return &knowledgeIndexState{
		pending:      true,
		previousRoot: previousRoot,
		doneCh:       make(chan struct{}),
		ensureFn: func(ctx context.Context, layout project.Layout, previousRoots ...string) error {
			return buildProjectKnowledge(ctx, layout, previousRoots...)
		},
	}
}

// buildProjectKnowledge is the one place a runtime builds the project
// knowledge index (scan, hash and index of the project folder), whether at a
// non-deferred open or bootstrap or on demand. It is a variable so a test can
// count or fake the build and assert none happens while the runtime opens or
// the Board starts.
var buildProjectKnowledge = func(ctx context.Context, layout project.Layout, previousRoots ...string) error {
	knowledgeIndexBuilds.Add(1)
	return ensureProjectKnowledge(ctx, layout, previousRoots...)
}

// knowledgeIndexBuilds counts calls to buildProjectKnowledge in this process.
var knowledgeIndexBuilds atomic.Int64

// KnowledgeIndexBuilds reports how many project knowledge index builds this
// process has started. A test reads it before and after opening a runtime or
// starting the Board to prove neither built the index.
func KnowledgeIndexBuilds() int64 { return knowledgeIndexBuilds.Load() }

// knowledgeRelocationMarker names the file holding the folder a moved
// project's index is still bound to. Opening a relocated project records the
// new folder in the database at once but defers the index; the marker keeps
// the old folder known until the first on-demand build has reattached the
// index, so exiting before that build does not lose it.
func knowledgeRelocationMarker(layout project.Layout) string {
	return filepath.Join(layout.RuntimeDir, "knowledge", "relocated-from")
}

func recordKnowledgeRelocation(layout project.Layout, previousRoot string) error {
	marker := knowledgeRelocationMarker(layout)
	if err := os.MkdirAll(filepath.Dir(marker), 0o700); err != nil {
		return fmt.Errorf("record previous project folder for the knowledge index: %w", err)
	}
	tmp := marker + ".tmp"
	if err := os.WriteFile(tmp, []byte(previousRoot), 0o600); err != nil {
		return fmt.Errorf("record previous project folder for the knowledge index: %w", err)
	}
	if err := os.Rename(tmp, marker); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("record previous project folder for the knowledge index: %w", err)
	}
	return nil
}

// pendingKnowledgeRelocation returns the old folder recorded by an earlier
// relocated open whose index was never reattached, or "".
func pendingKnowledgeRelocation(layout project.Layout) string {
	data, err := os.ReadFile(knowledgeRelocationMarker(layout))
	if err != nil {
		return ""
	}
	previous := strings.TrimSpace(string(data))
	if previous == layout.Root || !filepath.IsAbs(previous) {
		return ""
	}
	return previous
}

func (k *knowledgeIndexState) statusLocked() KnowledgeIndexStatus {
	return KnowledgeIndexStatus{
		Pending:  k.pending,
		Indexing: k.started && !k.done,
		Done:     k.done,
		Phase:    k.phase,
		Count:    k.count,
		Total:    k.total,
		Err:      k.err,
	}
}

// KnowledgeIndexStatus returns the current background indexing state. For a
// runtime whose index was ensured synchronously at open time, Done is true.
func (r *Runtime) KnowledgeIndexStatus() KnowledgeIndexStatus {
	if r == nil || r.knowledge == nil {
		return KnowledgeIndexStatus{Done: true}
	}
	r.knowledge.mu.Lock()
	defer r.knowledge.mu.Unlock()
	return r.knowledge.statusLocked()
}

// WatchKnowledgeIndex attaches onUpdate to the deferred index without
// starting it. When a function later starts the index on demand, onUpdate
// receives its progress and the final status; if the index is already
// running or done, onUpdate receives the current status at once.
func (r *Runtime) WatchKnowledgeIndex(onUpdate func(KnowledgeIndexStatus)) {
	if onUpdate == nil {
		return
	}
	if r == nil || r.knowledge == nil {
		onUpdate(KnowledgeIndexStatus{Done: true})
		return
	}
	k := r.knowledge
	k.mu.Lock()
	st := k.statusLocked()
	if k.done {
		k.mu.Unlock()
		onUpdate(st)
		return
	}
	k.listeners = append(k.listeners, onUpdate)
	started := k.started
	k.mu.Unlock()
	if started {
		onUpdate(st)
	}
}

// StartKnowledgeIndex starts background project knowledge indexing for a
// runtime opened with Options{DeferKnowledgeIndex: true}. Calling it multiple
// times attaches additional listeners without starting duplicate work.
func (r *Runtime) StartKnowledgeIndex(ctx context.Context, onUpdate func(KnowledgeIndexStatus)) {
	if r == nil || r.knowledge == nil {
		if onUpdate != nil {
			onUpdate(KnowledgeIndexStatus{Done: true})
		}
		return
	}
	k := r.knowledge
	k.mu.Lock()
	if k.done {
		st := k.statusLocked()
		k.mu.Unlock()
		if onUpdate != nil {
			onUpdate(st)
		}
		return
	}
	if onUpdate != nil {
		k.listeners = append(k.listeners, onUpdate)
	}
	if k.started {
		st := k.statusLocked()
		k.mu.Unlock()
		if onUpdate != nil {
			onUpdate(st)
		}
		return
	}
	k.started = true
	k.pending = false
	if ctx == nil {
		ctx = context.Background()
	}
	bgCtx, cancel := context.WithCancel(ctx)
	k.cancel = cancel
	initial := k.statusLocked()
	initialListeners := slices.Clone(k.listeners)
	ensureFn := k.ensureFn
	previousRoot := k.previousRoot
	k.mu.Unlock()

	// Roll back any leftover hot journal on the disposable knowledge cache
	// quickly before returning so concurrent read-only probes (such as the
	// startup launch doctor) do not observe an old SIGQUIT hot journal while
	// the background scan is running.
	if idx, err := projectknowledge.Open(r.layout.Root, r.layout.RuntimeDir); err == nil {
		knowledgeDB := filepath.Join(r.layout.RuntimeDir, "knowledge", "index-v1.db")
		if _, statErr := os.Lstat(knowledgeDB); statErr == nil {
			if store.IsReadOnlyRecovery(store.ProbeHotJournal(bgCtx, knowledgeDB)) {
				_ = idx.RecoverHotJournal(bgCtx)
			}
		}
	}

	for _, fn := range initialListeners {
		fn(initial)
	}

	go func() {
		defer close(k.doneCh)
		defer cancel()
		progressCtx := projectknowledge.WithProgress(bgCtx, func(p projectknowledge.Progress) {
			k.mu.Lock()
			k.phase = p.Phase
			k.count = p.Done
			k.total = p.Total
			st := k.statusLocked()
			ls := slices.Clone(k.listeners)
			k.mu.Unlock()
			for _, fn := range ls {
				fn(st)
			}
		})
		err := ensureFn(progressCtx, r.layout, previousRoot)
		if err == nil && previousRoot != "" {
			// The index is reattached to this folder; the old one is no
			// longer needed to rebuild it.
			_ = os.Remove(knowledgeRelocationMarker(r.layout))
		}
		k.mu.Lock()
		k.done = true
		k.err = err
		st := k.statusLocked()
		ls := slices.Clone(k.listeners)
		k.listeners = nil
		k.mu.Unlock()
		for _, fn := range ls {
			fn(st)
		}
	}()
}

// WaitKnowledgeIndex waits for deferred background project knowledge indexing
// to complete. If indexing has not been started yet, it starts it. If ctx
// expires while indexing is still running, WaitKnowledgeIndex returns an error
// wrapping ErrKnowledgeIndexing that includes the current progress line.
func (r *Runtime) WaitKnowledgeIndex(ctx context.Context) error {
	if r == nil || r.knowledge == nil {
		return nil
	}
	k := r.knowledge
	k.mu.Lock()
	if k.done {
		err := k.err
		k.mu.Unlock()
		return err
	}
	started := k.started
	k.mu.Unlock()

	if !started {
		r.StartKnowledgeIndex(context.Background(), nil)
	}
	select {
	case <-k.doneCh:
		k.mu.Lock()
		err := k.err
		k.mu.Unlock()
		return err
	case <-ctx.Done():
		st := r.KnowledgeIndexStatus()
		if line := st.ProgressLine(); line != "" {
			return fmt.Errorf("%w (%s): %w", ErrKnowledgeIndexing, line, ctx.Err())
		}
		return fmt.Errorf("%w: %w", ErrKnowledgeIndexing, ctx.Err())
	}
}

// knowledgeIndexReady is WaitKnowledgeIndex without the wait: while the
// first index of a large repository is still being built (minutes), a
// project-context read answers at once that it is indexing, with progress,
// instead of holding a planner turn or an MCP call until the build ends.
func (r *Runtime) knowledgeIndexReady() error {
	if r == nil || r.knowledge == nil {
		return nil
	}
	k := r.knowledge
	k.mu.Lock()
	if k.done {
		err := k.err
		k.mu.Unlock()
		return err
	}
	started := k.started
	k.mu.Unlock()
	if !started {
		r.StartKnowledgeIndex(context.Background(), nil)
	}
	select {
	case <-k.doneCh:
		k.mu.Lock()
		defer k.mu.Unlock()
		return k.err
	default:
	}
	if line := r.KnowledgeIndexStatus().ProgressLine(); line != "" {
		return fmt.Errorf("%w (%s)", ErrKnowledgeIndexing, line)
	}
	return ErrKnowledgeIndexing
}

func (r *Runtime) stopKnowledgeIndex() {
	if r == nil || r.knowledge == nil {
		return
	}
	k := r.knowledge
	k.mu.Lock()
	if k.done {
		k.mu.Unlock()
		return
	}
	if !k.started {
		k.pending = false
		k.done = true
		k.err = context.Canceled
		k.listeners = nil
		close(k.doneCh)
		k.mu.Unlock()
		return
	}
	cancel := k.cancel
	k.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	<-k.doneCh
}
