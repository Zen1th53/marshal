package install

import (
	"context"
	"embed"
	"io/fs"

	"github.com/Zen1th53/marshal/internal/install/changed"
	"github.com/Zen1th53/marshal/internal/install/count"
	"github.com/Zen1th53/marshal/internal/install/report"
	"github.com/Zen1th53/marshal/internal/install/update"
)

// nodes is this branch's folder, so a new node below appears without an edit here.
//
//go:embed *
var nodes embed.FS

// Head is the head of this branch.
type Head struct {
	counter  count.Counter
	engines  func(context.Context) []Engine
	engine   func(ctx context.Context, id string) (Engine, error)
	identity func(context.Context) (name, email string)
	updater  *update.Updater
	reporter *report.Reporter
	bell     changed.Bell
}

// Info is what this branch tells its father about itself.
type Info struct {
	Address string
	Nodes   fs.FS // node.json files, relative to this branch's folder
}

// New returns the head of this branch.
func New() *Head { return &Head{} }

// Describe returns this branch's address and its node files.
func (h *Head) Describe() Info { return Info{Address: "install", Nodes: nodes} }
