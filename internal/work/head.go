package work

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/Zen1th53/marshal/internal/work/auto"
	"github.com/Zen1th53/marshal/internal/work/git"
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
	closed  bool
	wait    sync.WaitGroup
	lock    string // the file held while this Marshal has runs, or empty
	release func()

	records sync.Mutex // held while a record is read and written back
	folders sync.Mutex // held while git makes or removes a folder, or merges
}

// Info is what this branch tells its father about itself.
type Info struct {
	Address string
	Nodes   fs.FS // node.json files, relative to this branch's folder
}

// New returns the head of this branch.
func New() *Head { return &Head{jobs: map[string]*job{}} }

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
	h.workers = workers.Workers{Git: git.Run, Root: n.WorkersFolder}
}

// Close stops every job, waits until their work is saved and their engines have
// ended, and takes no new ones.
func (h *Head) Close() {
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

// FromEarlier settles what an earlier Marshal left in this project: the mode it
// saved, and the branches of its Auto runs that did not end. The mode is always
// "manual". The notes are sentences for the user.
func (h *Head) FromEarlier(savedMode string, unfinishedAuto []string) (mode string, notes []string) {
	return auto.Settle(savedMode, unfinishedAuto)
}
