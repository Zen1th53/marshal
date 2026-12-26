package memory

import (
	"embed"
	"errors"
	"io/fs"
	"sync"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/memory/remember"
)

// nodes is this branch's folder, so a new node below appears without an edit here.
//
//go:embed *
var nodes embed.FS

// Head is the head of this branch.
type Head struct {
	book  *remember.Book // nil until Connect
	needs Needs

	changes atomic.Int64 // how often something was saved or removed; see news
}

// Info is what this branch tells its father about itself.
type Info struct {
	Address string
	Nodes   fs.FS // node.json files, relative to this branch's folder
}

// New returns the head of this branch.
func New() *Head { return &Head{} }

// Describe returns this branch's address and its node files.
func (h *Head) Describe() Info { return Info{Address: "memory", Nodes: nodes} }

// Separate heads may share a store. Hold the lock from the first read until
// the last write, including the check of what the user saw.
var localWrites sync.Mutex

func (h *Head) beginChange() (func(), error) {
	if h.book == nil {
		return nil, errNotConnected
	}
	if lock := h.needs.Lock; lock != nil {
		release, err := lock()
		if err != nil || release == nil {
			return nil, errors.New("the project memory could not be locked for changes")
		}
		return release, nil
	}
	localWrites.Lock()
	return localWrites.Unlock, nil
}
