package terminal

import (
	"context"
	"embed"
	"io/fs"
	"os"

	"github.com/Zen1th53/marshal/internal/terminal/device"
)

// nodes is this branch's folder, so a new node below appears without an edit here.
//
//go:embed *
var nodes embed.FS

// Head is the head of this branch.
type Head struct{ needs Needs }

// Info is what this branch tells its father about itself.
type Info struct {
	Address string
	Nodes   fs.FS // node.json files, relative to this branch's folder
}

// New returns the head of this branch.
func New() *Head { return &Head{} }

// Describe returns this branch's address and its node files.
func (h *Head) Describe() Info { return Info{Address: "terminal", Nodes: nodes} }

// Connect gives the window what it needs. It comes before Run.
func (h *Head) Connect(n Needs) { h.needs = n }

// Run takes over the terminal, shows the window and returns when the user has
// left it or ctx has ended. A turn that still runs is stopped first. The error
// is a plain sentence: there is no interactive terminal, or a need is missing.
func (h *Head) Run(ctx context.Context) error {
	if err := h.needs.check(); err != nil {
		return err
	}
	d, err := device.Open(os.Stdin, os.Stdout)
	if err != nil {
		return err
	}
	newWindow(h.needs, d, os.Getenv("NO_COLOR") == "").run(ctx)
	return nil
}
