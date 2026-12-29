package architecture

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/tree"
)

// RemoveBranch takes a branch away that GrowBranch made, while it holds nothing else and nothing
// uses it. removed and changed have to be committed. Both are empty when it was left as it is.
func (p *Project) RemoveBranch(ctx context.Context, address string) (removed, changed []string, err error) {
	p.growing.Lock()
	defer p.growing.Unlock()
	k, err := p.kept()
	if err != nil {
		return nil, nil, err
	}
	if !k.Held || !fs.ValidPath(address) || address == "." {
		return nil, nil, nil
	}
	m, err := p.FollowTree(ctx)
	if err != nil {
		return nil, nil, err
	}
	if slices.ContainsFunc(m.Lines, func(l Line) bool { return l.To == partID(address) }) {
		return nil, nil, nil
	}
	father := tree.Place{Folder: path.Join(k.Folder, path.Dir(address)), Address: path.Dir(address)}
	if father.Address == "." {
		father.Address = ""
	}
	data, err := files.Read(p.folder, path.Join(father.Folder, tree.CardName))
	if err == nil {
		father.Card, err = tree.ReadCard(data)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	removed, changed, err = tree.Cut(p.folder, father, path.Base(address))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil // it is gone already
	}
	if err != nil || len(removed) == 0 {
		return nil, nil, err
	}
	_, err = p.FollowTree(ctx)
	return removed, changed, err
}
