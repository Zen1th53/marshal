package engines

import (
	"context"
	"embed"
	"io/fs"
	"sync"

	"github.com/Zen1th53/marshal/internal/engines/models"
	"github.com/Zen1th53/marshal/internal/engines/played"
)

// nodes is this branch's folder, so a new node below appears without an edit here.
//
//go:embed *
var nodes embed.FS

// Head is the head of this branch.
type Head struct {
	needs Needs
	reach reach // how an adapter is found and started; a test puts its own here

	mu       sync.Mutex
	sessions map[Session]*open
	known    map[key]*facts
	modes    map[key]Modes // from fresh sessions that can lead
	looks    map[key]*look
	doing    map[string]work    // see doing.go
	coming   map[string]*coming // see beside.go
	book     *models.Book
	stage    *played.Stage // see played.go; nil until it is needed
	stopped  bool
	life     context.Context // of everything that is being opened; ended by Stop
	endLife  context.CancelFunc
	opening  sync.WaitGroup // sessions opening or closing outside the map
}

// Info is what this branch tells its father about itself.
type Info struct {
	Address string
	Nodes   fs.FS // node.json files, relative to this branch's folder
}

// New returns the head of this branch.
func New() *Head {
	h := &Head{}
	h.life, h.endLife = context.WithCancel(context.Background())
	return h
}

// Describe returns this branch's address and its node files.
func (h *Head) Describe() Info { return Info{Address: "engines", Nodes: nodes} }
