package memory

import (
	"embed"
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
	mu    sync.Mutex // held while a record of this folder itself is read and saved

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
