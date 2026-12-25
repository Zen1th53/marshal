package work

import (
	"context"
	"embed"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/work/auto"
	"github.com/Zen1th53/marshal/internal/work/awake"
	"github.com/Zen1th53/marshal/internal/work/check"
	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/repository"
	"github.com/Zen1th53/marshal/internal/work/workers"
)

// nodes is this branch's folder, so a new node below appears without an edit here.
//
//go:embed *
var nodes embed.FS

// Head is the head of this branch.
type Head struct {
	needs   Needs
	workers workers.Workers

	mu      sync.Mutex
	jobs    map[string]*job
	taken   map[string]string // the engine of each run that has a place
	moved   chan struct{}     // closed and replaced when something changed that a run may wait for
	closed  bool
	wait    sync.WaitGroup
	lock    string // the file held while this Marshal has runs, or empty
	release func()

	chat  sync.Mutex      // guards the doors
	doors map[string]door // where the tools of each conversation reach this Marshal

	// engineNames are the engines as Needs.Engines named them last. A title is made while an
	// engine may be locked, so nobody is asked for them then.
	engineNames atomic.Pointer[[]Named]

	runTests func(ctx context.Context, folder, command string, out io.Writer) int

	askPull func(ctx context.Context, folder string) (number int, told bool)
	pull    sync.Mutex // held while GitHub is asked
	pulls   map[string]pullRequest

	awake awake.Keeper

	listening sync.Mutex // guards bells; nothing else is locked under it
	bells     map[chan struct{}]bool

	noting  sync.Mutex // held while the list of events is read and written back
	records sync.Mutex // held while a record is read and written back
	folders sync.Mutex // held while git makes or removes a folder, or merges
}

// Info is what this branch tells its father about itself.
type Info struct {
	Address string
	Nodes   fs.FS // node.json files, relative to this branch's folder
}

// New returns the head of this branch.
func New() *Head {
	return &Head{jobs: map[string]*job{}, taken: map[string]string{}, moved: make(chan struct{}), runTests: check.Run,
		askPull: repository.PullRequest, pulls: map[string]pullRequest{}, bells: map[chan struct{}]bool{}, doors: map[string]door{}}
}

// Describe returns this branch's address and its node files.
func (h *Head) Describe() Info { return Info{Address: "work", Nodes: nodes} }

// Connect gives the branch what it needs. It is called once, before the rest.
func (h *Head) Connect(n Needs) {
	if n.WorkersFolder == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			home = os.TempDir()
		}
		n.WorkersFolder = filepath.Join(home, ".marshal-worktrees")
	}
	h.needs = n
	if n.Awake && runtime.GOOS == "darwin" {
		h.awake.Start = awake.Mac
	}
	h.workers = workers.Workers{Git: git.Run, Root: n.WorkersFolder}
}

// Closing says that Marshal is about to end, so that work which is stopped from now on
// is not taken for stopped by the user. It stops nothing and returns at once. Close
// calls it; call it yourself before the windows are closed, because their end stops
// what they have started.
func (h *Head) Closing() {
	for _, j := range h.running() {
		j.mu.Lock()
		if j.over == "" && j.ctx.Err() == nil { // else the user has stopped it, and it is only ending
			j.over, j.closed = "Marshal was closed while this was running.", true
		}
		j.mu.Unlock()
	}
}

// Close stops every job, waits until their work is saved and their engines have
// ended, and takes no new ones. For another project while Marshal runs, close this
// head and Connect a New one; what was here is there again when its folder is opened
// again. Jobs says before what would be stopped.
func (h *Head) Close() {
	h.Closing()
	h.closeChat()
	h.mu.Lock()
	h.closed = true
	for _, j := range h.jobs {
		j.cancel()
	}
	h.mu.Unlock()
	h.wait.Wait()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.release != nil {
		h.release()
		h.release = nil
	}
}

// Auto is the answer to everybody who asks for Auto: "locked: soon".
func (h *Head) Auto() string { return auto.Answer }
