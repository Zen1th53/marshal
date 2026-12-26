package architecture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/point"
	"github.com/Zen1th53/marshal/internal/architecture/tree"
)

// ErrPlaceChanged refuses a place that is no longer what the user saw. It is an
// ErrMapChanged too.
var ErrPlaceChanged error = placeChanged{}

type placeChanged struct{}

func (placeChanged) Error() string { return "This place changed. Choose it again." }
func (placeChanged) Unwrap() error { return ErrMapChanged }

// ErrNotCommitted says that a worker's copy does not have the chosen files as the
// user sees them. Choosing again would not help; a commit does.
var ErrNotCommitted = errors.New("The chosen files have changes that are in no commit yet, so a worker would not see them. Commit them first.")

// kindBranch is a place that nobody pointed at: a branch of the tree by its address.
const kindBranch = "branch"

// place is what a reference stands for. It is kept once, under a key made from it, and
// never changes. Hashes has the files that the user pointed at; a branch has none,
// because the work in it changes them.
type place struct {
	Selection
	Project string
	Hashes  map[string]string
	Scope   string // what the place is: its parts, their addresses and jobs
	Folders []string
}

func fingerprint(v any) string {
	data, _ := json.Marshal(v) // plain values only
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

func (p *Project) keepPlace(x place) (string, error) {
	key := fingerprint(x)
	return key, store(filepath.Join(p.home, "places", key), x)
}

func (p *Project) place(key string) (place, error) {
	var x place
	if _, err := hex.DecodeString(key); err != nil || len(key) != 32 {
		return x, ErrPlaceChanged
	}
	if load(filepath.Join(p.home, "places", key), &x) != nil || fingerprint(x) != key || x.Project != fingerprint(p.home) {
		return place{}, ErrPlaceChanged
	}
	return x, nil
}

// cardsIn reads the cards of a map in the project or in a copy of it.
func (p *Project) cardsIn(m Map, folder string) (map[string]*point.Card, error) {
	root, err := p.treeRoot()
	if err != nil {
		return nil, err
	}
	return pointMap(m).Cards(root, func(file string) ([]byte, error) { return files.Read(folder, file) }), nil
}

// see makes the place that a selection is now.
func (p *Project) see(ctx context.Context, m Map, s Selection) (place, error) {
	x := place{Selection: s, Project: fingerprint(p.home)}
	if s.Kind == kindBranch {
		return p.seeBranch(x)
	}
	ids, err := point.Scope(pointMap(m), point.Selection(s))
	if err != nil || len(ids) == 0 {
		return place{}, ErrPlaceChanged
	}
	if s.Kind == "area" && s.ID != "" {
		i := slices.IndexFunc(m.Areas, func(a Area) bool { return a.ID == s.ID })
		if i < 0 || !slices.Equal(m.Areas[i].Parts, s.Parts) {
			return place{}, ErrPlaceChanged
		}
	}
	cards, err := p.cardsIn(m, p.folder)
	if err != nil {
		return place{}, err
	}
	type part struct {
		ID, Address, Does string
		Files             []string
	}
	var parts []part
	above := map[string]part{}
	x.Hashes = map[string]string{}
	for _, id := range ids {
		c := cards[id]
		parts = append(parts, part{id, c.Address, c.Does, c.Files})
		x.Folders = append(x.Folders, c.Folder)
		for up := c.Parent; up != ""; up = cards[up].Parent {
			above[up] = part{ID: up, Address: cards[up].Address, Does: cards[up].Does}
		}
		for _, file := range c.Files {
			if err := ctx.Err(); err != nil {
				return place{}, err
			}
			if x.Hashes[file], err = files.Hash(p.folder, file); err != nil {
				return place{}, ErrPlaceChanged
			}
		}
	}
	var drawn []Line
	for _, l := range m.Lines {
		if slices.Contains(s.Lines, l.ID) || s.Kind == "line" && s.ID == l.ID {
			drawn = append(drawn, Line{ID: l.ID, From: l.From, To: l.To})
		}
	}
	x.Folders = topmost(x.Folders)
	x.Scope = fingerprint([]any{s.Kind, s.ID, s.Parts, s.Lines, parts, above, drawn})
	return x, nil
}

func (p *Project) seeBranch(x place) (place, error) {
	root, err := p.treeRoot()
	if err != nil {
		return place{}, err
	}
	folder := path.Join(root, x.ID)
	if info, err := os.Lstat(filepath.Join(p.folder, filepath.FromSlash(folder))); err != nil || !info.IsDir() {
		return place{}, ErrPlaceChanged
	}
	does := ""
	if data, err := files.Read(p.folder, path.Join(folder, tree.CardName)); err == nil {
		if c, err := tree.ReadCard(data); err == nil {
			does = c.Does
		}
	}
	x.Folders = []string{folder}
	x.Scope = fingerprint([]string{kindBranch, x.ID, does})
	return x, nil
}

// topmost leaves out the folders that lie in another one of the list.
func topmost(folders []string) []string {
	folders = slices.Compact(slices.Sorted(slices.Values(folders)))
	return slices.DeleteFunc(slices.Clone(folders), func(f string) bool {
		return slices.ContainsFunc(folders, func(o string) bool { return o != f && (o == "." || strings.HasPrefix(f, o+"/")) })
	})
}

// ResolvePlace is for the moment when the message or the task is sent. It is Point
// with the whole sentence, and gives the reference that goes with the words. Nobody
// gets half a place: when a file of it is gone, it is ErrPlaceChanged.
func (p *Project) ResolvePlace(ctx context.Context, s Selection, sentence string) (Pointed, error) {
	m, err := p.Map()
	if err != nil {
		return Pointed{}, ErrPlaceChanged
	}
	x, err := p.see(ctx, m, s)
	if err != nil {
		return Pointed{}, err
	}
	if sentence != "" && p.index.Ready() { // the lines have to be those of now
		if err := p.index.Verify(ctx, x.Hashes); err != nil {
			return Pointed{}, err
		}
	}
	out, err := p.describe(ctx, m, s, sentence)
	if err != nil {
		return Pointed{}, err
	}
	now, err := p.see(ctx, m, s)
	if err != nil || len(out.Gone) > 0 || now.Scope != x.Scope || !maps.Equal(now.Hashes, x.Hashes) {
		return Pointed{}, ErrPlaceChanged // somebody wrote meanwhile
	}
	if out.Branches, err = p.addresses(x.Folders); err != nil {
		return Pointed{}, err
	}
	out.Reference, err = p.keepPlace(x)
	return out, err
}

func (p *Project) addresses(folders []string) ([]string, error) {
	root, err := p.treeRoot()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range folders {
		out = append(out, addressOf(root, f))
	}
	return out, nil
}

// addressOf is "." for the root and for what lies above it.
func addressOf(root, folder string) string {
	if root == "." || folder == "." {
		return folder
	}
	if folder == root || strings.HasPrefix(root, folder+"/") {
		return "."
	}
	return strings.TrimPrefix(folder, root+"/")
}

// CheckPlace asks whether a reference still stands for the same place, before work
// starts and before it is joined. Changes elsewhere on the map do not matter.
func (p *Project) CheckPlace(ctx context.Context, reference string) error {
	x, err := p.place(reference)
	if err != nil {
		return err
	}
	m, err := p.Map()
	if err != nil {
		return ErrPlaceChanged
	}
	s := x.Selection
	s.Revision, s.Digest = m.Revision, m.Digest
	now, err := p.see(ctx, m, s)
	if err != nil {
		return err
	}
	if now.Scope != x.Scope || !maps.Equal(now.Hashes, x.Hashes) {
		return ErrPlaceChanged
	}
	return nil
}

// TreeHead is the one folder that a worker gets. Address is "." for the root. The
// reference goes with the task; revision and digest are those of its map.
type TreeHead struct {
	Address, Folder string // Folder is relative to the project
	Revision        int
	Digest          string
	Reference       string
}

// ErrNoBranch says that nothing has this address yet; GrowBranch makes it.
var ErrNoBranch = errors.New("there is no branch with this address yet")

// TreeHead finds the head for a task: by its address, by the place that the user chose,
// or by both; then the branch keeps the whole choice. A place that lies in several
// branches needs an address for each task. Nothing is reserved.
func (p *Project) TreeHead(ctx context.Context, address, reference string) (TreeHead, error) {
	root, err := p.treeRoot()
	if err != nil {
		return TreeHead{}, err
	}
	var x place
	if reference != "" {
		if x, err = p.place(reference); err != nil {
			return TreeHead{}, err
		}
		if err := p.CheckPlace(ctx, reference); err != nil {
			return TreeHead{}, err
		}
	}
	h := TreeHead{Address: address, Folder: path.Join(root, address), Reference: reference}
	switch {
	case address == "" && reference == "":
		return TreeHead{}, errors.New("a task needs a branch or a chosen place")
	case address == "":
		if len(x.Folders) != 1 {
			all, _ := p.addresses(x.Folders)
			return TreeHead{}, fmt.Errorf("the chosen place lies in several branches (%s); each needs a task of its own", strings.Join(all, ", "))
		}
		h.Folder = x.Folders[0]
		if h.Address = addressOf(root, h.Folder); h.Address == "." {
			h.Folder = root
		}
	default:
		if clean := path.Clean(address); clean != address || !filepath.IsLocal(filepath.FromSlash(address)) || files.Hidden(address) {
			return TreeHead{}, ErrNoBranch
		}
		if info, err := os.Lstat(filepath.Join(p.folder, filepath.FromSlash(h.Folder))); err != nil || !info.IsDir() {
			return TreeHead{}, ErrNoBranch
		}
	}
	if reference == "" {
		m, err := p.Map()
		if err != nil {
			return TreeHead{}, err
		}
		if x, h.Reference, err = p.branchPlace(m, h.Address); err != nil {
			return TreeHead{}, err
		}
	}
	h.Revision, h.Digest = x.Revision, x.Digest
	return h, nil
}

func (p *Project) branchPlace(m Map, address string) (place, string, error) {
	x, err := p.seeBranch(place{Selection: Selection{Kind: kindBranch, ID: address, Revision: m.Revision, Digest: m.Digest}, Project: fingerprint(p.home)})
	if err != nil {
		return x, "", err
	}
	key, err := p.keepPlace(x)
	return x, key, err
}
