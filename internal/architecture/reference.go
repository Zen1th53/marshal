package architecture

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/point"
)

var ErrPlaceChanged = errors.New("This place changed. Choose it again.")

func fingerprint(v any) string {
	data, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// ResolvePlace binds the full message to the drawing and the source base at send time.
func (p *Project) ResolvePlace(ctx context.Context, s Selection, sentence, base string) (Pointed, error) {
	m, err := p.Map()
	if err != nil {
		return Pointed{}, ErrPlaceChanged
	}
	ref, _, err := p.reference(ctx, m, s, p.folder, base)
	if err != nil {
		return Pointed{}, err
	}
	if sentence != "" {
		if err := p.index.Verify(ctx, ref.Hashes); err != nil {
			return Pointed{}, err
		}
	}
	out, err := p.describePlace(ctx, m, s, sentence, ref.Base)
	if err != nil {
		return Pointed{}, err
	}
	if out.Reference.Scope != ref.Scope || !maps.Equal(ref.Hashes, out.Reference.Hashes) {
		return Pointed{}, ErrPlaceChanged
	}
	if latest, err := p.Map(); err != nil || latest.Revision != ref.Revision || latest.Digest != ref.Digest {
		return Pointed{}, ErrPlaceChanged
	}
	return out, nil
}

func (p *Project) reference(ctx context.Context, m Map, s Selection, folder, base string) (Reference, []string, error) {
	in := pointMap(m)
	ids, err := point.Scope(in, point.Selection(s))
	if err != nil || len(ids) == 0 {
		return Reference{}, nil, ErrPlaceChanged
	}
	if s.Kind == "area" && s.ID != "" {
		i := slices.IndexFunc(m.Areas, func(a Area) bool { return a.ID == s.ID })
		if i < 0 || !slices.Equal(m.Areas[i].Parts, s.Parts) {
			return Reference{}, nil, ErrPlaceChanged
		}
	}
	s.Parts, s.Lines = slices.Clone(s.Parts), slices.Clone(s.Lines)
	ref := Reference{Selection: s, Project: p.identity, Base: base, Hashes: map[string]string{}}
	selected := map[string]bool{}
	for _, id := range ids {
		selected[id] = true
	}
	cards := in.Cards(func(file string) ([]byte, error) { return files.Read(folder, file) })
	var heads []string
	ancestors := map[string]point.Part{}
	var parts []Part
	var lines []Line
	for _, part := range m.Parts {
		if !selected[part.ID] {
			continue
		}
		parts = append(parts, part)
		c := cards[part.ID]
		head, _, _ := strings.Cut(c.Address, "/")
		if !slices.Contains(heads, head) {
			heads = append(heads, head)
		}
		for _, file := range part.Files {
			ref.Hashes[file] = ""
		}
		for id := c.Parent; id != ""; id = cards[id].Parent {
			ancestor := cards[id].Part
			ancestor.Files = nil
			ancestors[id] = ancestor
			for _, file := range cards[id].Files {
				if path.Base(file) == "node.json" {
					ref.Hashes[file] = ""
				}
			}
		}
	}
	for _, l := range m.Lines {
		if selected[l.From] || selected[l.To] {
			lines = append(lines, l)
		}
	}
	for file := range ref.Hashes {
		if err := ctx.Err(); err != nil {
			return Reference{}, nil, err
		}
		data, err := files.Read(folder, file)
		if err != nil {
			return Reference{}, nil, ErrPlaceChanged
		}
		ref.Hashes[file] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	if ref.Base == "" {
		ref.Base = fingerprint(ref.Hashes)
	}
	s.Revision, s.Digest = 0, ""
	ref.Scope = fingerprint([]any{s, parts, ancestors, lines, heads, ref.Base, ref.Hashes})
	return ref, heads, nil
}

// CheckPlace checks the actual destination of a dispatch or join.
func (p *Project) CheckPlace(ctx context.Context, ref Reference, folder, base string) error {
	if ref.Project != p.identity || ref.Base != base || base == "" {
		return ErrPlaceChanged
	}
	m, err := p.Map()
	if err != nil {
		return ErrPlaceChanged
	}
	now, _, err := p.reference(ctx, m, ref.Selection, folder, base)
	if err != nil {
		return err
	}
	if now.Scope != ref.Scope || !maps.Equal(now.Hashes, ref.Hashes) {
		return ErrPlaceChanged
	}
	return nil
}

// CarryPlace explicitly moves an unchanged selection to the latest drawing.
func (p *Project) CarryPlace(ctx context.Context, ref Reference) (Reference, error) {
	old, err := p.MapAt(ref.Revision)
	if err != nil || ref.Project != p.identity || old.Digest != ref.Digest {
		return Reference{}, ErrPlaceChanged
	}
	m, err := p.Map()
	if err != nil {
		return Reference{}, ErrPlaceChanged
	}
	s := ref.Selection
	s.Revision, s.Digest = m.Revision, m.Digest
	now, _, err := p.reference(ctx, m, s, p.folder, ref.Base)
	if err != nil {
		return Reference{}, err
	}
	if now.Scope != ref.Scope || !maps.Equal(now.Hashes, ref.Hashes) {
		return Reference{}, ErrPlaceChanged
	}
	return now, nil
}

// PlaceChanges identifies the worker's edits without replacing the base.
// Pass both sides of renames. An empty hash denotes a deletion.
func (p *Project) PlaceChanges(ctx context.Context, ref Reference, folder string, paths []string) (map[string]string, error) {
	if ref.Project != p.identity {
		return nil, ErrPlaceChanged
	}
	changes := map[string]string{}
	for _, file := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := files.Read(folder, file)
		if err != nil {
			if ref.Hashes[file] == "" || !absent(folder, file) {
				return nil, ErrPlaceChanged
			}
			changes[file] = ""
		} else {
			changes[file] = fmt.Sprintf("%x", sha256.Sum256(data))
		}
	}
	return changes, nil
}

func absent(folder, file string) bool {
	if !fs.ValidPath(file) || files.Hidden(file) {
		return false
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return false
	}
	defer root.Close()
	_, err = root.Lstat(file)
	return errors.Is(err, fs.ErrNotExist)
}

// CheckJoin checks the original inputs on the target and makes sure newly
// created paths are still free there.
func (p *Project) CheckJoin(ctx context.Context, ref Reference, target string, changes map[string]string) error {
	if err := p.CheckPlace(ctx, ref, target, ref.Base); err != nil {
		return err
	}
	for file := range changes {
		if ref.Hashes[file] == "" && !absent(target, file) {
			return ErrPlaceChanged
		}
	}
	return nil
}
