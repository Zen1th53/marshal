package architecture

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/lookup"
)

// ToolsFor is ToolsIn for a worker who got a place with its task. All lookups then
// answer from the map that the place was chosen on. The first time in a folder the
// place is checked, in the project and in the copy. A session that is opened again in
// the same folder goes on with it: the files there have the worker's own changes.
func (p *Project) ToolsFor(ctx context.Context, program, folder, reference string) (Launch, error) {
	x, err := p.place(reference)
	if err != nil {
		return Launch{}, err
	}
	l, err := p.ToolsIn(program, folder)
	if err != nil {
		return Launch{}, err
	}
	begun := filepath.Join(l.Args[2], "begun")
	if was, err := os.ReadFile(begun); err != nil || string(was) != reference || len(l.Args) == 3 {
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Launch{}, err
		}
		if err := p.CheckPlace(ctx, reference); err != nil {
			return Launch{}, err
		}
		for file, want := range x.Hashes {
			if got, err := files.Hash(l.Args[1], file); err != nil || got != want {
				return Launch{}, ErrNotCommitted
			}
		}
		if len(l.Args) == 4 {
			if err := replace(begun, []byte(reference)); err != nil {
				return Launch{}, err
			}
		}
	}
	if len(l.Args) == 3 {
		l.Args = append(l.Args, p.keep)
	}
	l.Args = append(l.Args, reference)
	return l, nil
}

// bind makes the tools answer from the map of a place.
func (p *Project) bind(reference string) error {
	x, err := p.place(reference)
	if err != nil {
		return err
	}
	p.bound = &x
	return p.sameMap(x)
}

func (p *Project) sameMap(x place) error {
	if m, err := p.MapAt(x.Revision); err != nil || m.Digest != x.Digest {
		return ErrPlaceChanged
	}
	return nil
}

// guarded lets a bound tool answer only while its map is there.
func (p *Project) guarded(t lookup.Tool) lookup.Tool {
	run := t.Run
	t.Run = func(ctx context.Context, c lookup.Call) (string, error) {
		if p.bound != nil {
			if err := p.sameMap(*p.bound); err != nil {
				return "", err
			}
		}
		return run(ctx, c)
	}
	return t
}
