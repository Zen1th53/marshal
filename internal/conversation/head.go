package conversation

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/Zen1th53/marshal/internal/conversation/history"
	"github.com/Zen1th53/marshal/internal/conversation/session"
	"github.com/Zen1th53/marshal/internal/conversation/watch"
)

// nodes is this branch's folder, so a new node below appears without an edit here.
//
//go:embed *
var nodes embed.FS

// Head is the head of this branch.
type Head struct {
	needs    Needs
	sessions *session.Keeper
	book     *history.Book
	board    *watch.Board[Question] // what Watch tells

	mu      sync.Mutex
	running map[string]*running // by conversation
	closed  bool
}

// Info is what this branch tells its father about itself.
type Info struct {
	Address string
	Nodes   fs.FS // node.json files, relative to this branch's folder
}

// New returns the head of this branch.
func New() *Head { return &Head{} }

// Describe returns this branch's address and its node files.
func (h *Head) Describe() Info { return Info{Address: "conversation", Nodes: nodes} }
