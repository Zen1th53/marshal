package web

import (
	"context"
	"embed"
	"io/fs"

	"github.com/Zen1th53/marshal/internal/web/shell"
)

// nodes is this branch's folder, so a new node below appears without an edit here.
//
//go:embed *
var nodes embed.FS

// Head is the head of this branch.
type Head struct{}

// Info is what this branch tells its father about itself.
type Info struct {
	Address string
	Nodes   fs.FS // node.json files, relative to this branch's folder
}

// New returns the head of this branch.
func New() *Head { return &Head{} }

// Describe returns this branch's address and its node files.
func (h *Head) Describe() Info { return Info{Address: "web", Nodes: nodes} }

// LinkOfRunning asks the Marshal that runs already in the same project for a fresh link
// to its page. Ask before a Window is opened here: that one keeps its own port.
func (h *Head) LinkOfRunning(ctx context.Context, b Browsers) (string, error) {
	return shell.LinkOfRunning(ctx, shell.Door(b))
}
