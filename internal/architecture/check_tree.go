package architecture

import (
	"io/fs"
	"path"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/guard"
	"github.com/Zen1th53/marshal/internal/architecture/links"
)

// TreeFile is one entry in a complete project snapshot, without following links.
// Data holds the bytes, or a link's destination. Mode includes executable bits.
// For Vue and Svelte, Generated lists additional local files resolved by the
// component build. Nil means the build's implicit uses are unknown.
type TreeFile struct {
	Data      string
	Mode      fs.FileMode
	Generated []string
}

// TreeFinding describes one break. Existing findings remain visible but do
// not block delivery. Unknown marks incomplete evidence. Father is the
// folder that can import the target, empty when there is none.
type TreeFinding struct {
	File              string
	Line              int
	Problem, Father   string
	Existing, Unknown bool
}

// CheckTree compares complete project-relative snapshots. Root is the tree's
// folder and reserved is the writer's folder, both slash paths ("." for project).
// Any finding without Existing stops the change.
func (h *Head) CheckTree(root, reserved string, before, after map[string]TreeFile) []TreeFinding {
	var out []TreeFinding
	for _, f := range guard.Check(root, reserved, scanTree(before), scanTree(after)) {
		out = append(out, TreeFinding(f))
	}
	return out
}

func scanTree(snapshot map[string]TreeFile) guard.Snapshot {
	s := guard.Snapshot{Files: map[string]guard.File{}}
	data := map[string]string{}
	for p, f := range snapshot {
		supported := links.Reads(p) || path.Ext(p) == ".pyi" || strings.HasSuffix(p, ".min.js")
		source := files.Source(p) || supported
		s.Files[p] = guard.File{Data: f.Data, Mode: f.Mode, Source: source}
		if !guard.Valid(p) || p == "." || !f.Mode.IsRegular() {
			continue
		}
		data[p] = f.Data
		if source && !supported && !links.UsesNothing(p) {
			s.Uses = append(s.Uses, guard.Use{File: p, Name: "source language"})
		}
	}
	links.Imports(data, func(file string, line int, name, folder, external string) {
		s.Uses = append(s.Uses, guard.Use{File: file, Line: line, Name: name, Folder: folder, External: external})
	})
	for p := range data {
		f := snapshot[p]
		if (path.Ext(p) == ".vue" || path.Ext(p) == ".svelte") && f.Generated == nil {
			s.Uses = append(s.Uses, guard.Use{File: p, Name: "component build"})
		}
		for _, target := range f.Generated {
			folder := ""
			if _, ok := data[target]; ok {
				folder = path.Dir(target)
			}
			s.Uses = append(s.Uses, guard.Use{File: p, Name: "generated " + target, Folder: folder})
		}
	}
	return s
}
