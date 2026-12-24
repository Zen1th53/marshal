package engines

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/Zen1th53/marshal/internal/engines/models"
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
	last     int
	sessions map[Session]*open
	signIn   map[string]SignIn
	book     *models.Book
	stopped  bool
}

// Info is what this branch tells its father about itself.
type Info struct {
	Address string
	Nodes   fs.FS // node.json files, relative to this branch's folder
}

// New returns the head of this branch.
func New() *Head { return &Head{} }

// Describe returns this branch's address and its node files.
func (h *Head) Describe() Info { return Info{Address: "engines", Nodes: nodes} }
