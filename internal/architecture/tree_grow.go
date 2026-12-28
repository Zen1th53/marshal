package architecture

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/architecture/create"
	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/revisions"
	"github.com/Zen1th53/marshal/internal/architecture/tree"
)

// TreeBranch is one folder of the tree and its one-line job.
type TreeBranch struct {
	Address string // for example "orders/otp"
	Does    string
	Imports []string // packages of others that it needs
}

// TreePlan is the first tree of a new project, before anything is made.
type TreePlan struct {
	Name, Does, Language string
	Branches             []TreeBranch
	Text                 string // what is proposed, a line for each branch
	Start, Change        string // the two buttons
}

// TreeStart is the tree that was made.
type TreeStart struct {
	Map  Map      // revision 1, accepted
	Made []string // every new file, to be committed before a worker starts
}

// Check names below the top level only on request. A folder of notes can
// accompany a new project. Recheck before writing in case code arrived meanwhile.
func (p *Project) checkFirstTree(ctx context.Context) error {
	s, err := p.Tree()
	if err != nil {
		return err
	}
	if s.Held {
		return errors.New("This project already has a tree. You can grow a branch instead.")
	}
	return fs.WalkDir(os.DirFS(p.folder), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name != "." && (strings.HasPrefix(d.Name(), ".") || files.Hidden(name+"/")) {
				return fs.SkipDir
			}
		} else if files.Source(name) || d.Name() == tree.CardName {
			return errors.New("This project already has code or a tree. You can study it instead.")
		}
		return ctx.Err()
	})
}

// PlanTreeWith runs on an explicit request from the lead or the user.
// It sends the same events as CreateWith. TreePlan returns the proposal.
// After "Change the plan", pass the user's changes as the request.
func (p *Project) PlanTreeWith(ctx context.Context, request string, who Worker) <-chan Event {
	return p.streamOr(ctx, Event{Kind: KindFinished, Finished: Finished{ContinueChat: true}}, func(tell func(Event)) (Finished, string, error) {
		if err := p.checkFirstTree(ctx); err != nil {
			return Finished{}, "", err
		}
		who, ask := p.worker(who)
		if ask == nil {
			return Finished{}, "", errors.New("no engine is connected, so the tree cannot be planned")
		}
		say, pass := lines(tell)
		say(named(who) + " plans the first branches.")
		var before *tree.Plan
		var old tree.Plan
		if err := load(p.treeFile("plan.json"), &old); err == nil {
			before = &old
		}
		var facts Finished
		plan, err := tree.Draft(ctx, request, before, checkStarter, func(ctx context.Context, text string) (string, error) {
			return p.reply(ctx, ask, text, &facts, pass)
		})
		if err != nil {
			return Finished{}, "", err
		}
		if plan.Name == "" {
			facts.ContinueChat = true
			return facts, "", nil
		}
		return facts, "The first tree is planned.", store(p.treeFile("plan.json"), plan)
	})
}

func checkStarter(files map[string]string) string {
	all := map[string]treeFile{}
	for file, data := range files {
		all[file] = treeFile{data: data}
	}
	result := checkTree(TreeState{Folder: tree.Root}, ".", nil, all, all)
	return result.First
}

// ErrNoPlan says that no first tree was planned.
var ErrNoPlan = errors.New("no first tree was planned yet")

// TreePlan returns the plan that waits for the user's click.
func (p *Project) TreePlan() (TreePlan, error) {
	var x tree.Plan
	if err := load(p.treeFile("plan.json"), &x); errors.Is(err, fs.ErrNotExist) {
		return TreePlan{}, ErrNoPlan
	} else if err != nil {
		return TreePlan{}, err
	}
	out := TreePlan{Name: x.Name, Does: x.Does, Language: x.Language, Start: "Start this tree", Change: "Change the plan"}
	out.Text = fmt.Sprintf("%s (%s): %s", x.Name, x.Language, x.Does)
	for _, b := range x.Branches {
		out.Branches = append(out.Branches, TreeBranch{Address: b.Name, Does: b.Does, Imports: b.Imports})
		out.Text += "\n" + b.Name + ": " + b.Does
	}
	return out, nil
}

// StartTree is the click on "Start this tree". It writes the planned tree and draws
// the first map from its cards.
func (p *Project) StartTree(ctx context.Context) (TreeStart, error) {
	p.growing.Lock()
	defer p.growing.Unlock()
	var plan tree.Plan
	if err := load(p.treeFile("plan.json"), &plan); errors.Is(err, fs.ErrNotExist) {
		return TreeStart{}, ErrNoPlan
	} else if err != nil {
		return TreeStart{}, err
	}
	if err := p.checkFirstTree(ctx); err != nil {
		return TreeStart{}, err
	}
	// Reserve the state before creating any project files. Until publication,
	// a reopened project can still discover a tree from its root card.
	state := treeKept{Folder: tree.Root, Choice: "Start this tree", Language: plan.Language, Starting: true}
	if err := store(p.treeFile("tree.json"), state); err != nil {
		return TreeStart{}, err
	}
	made, err := tree.Start(ctx, p.folder, plan, checkStarter)
	if err != nil {
		return TreeStart{}, err
	}
	out := TreeStart{Made: made}
	state.Starting, state.Held = false, true
	if err := store(p.treeFile("tree.json"), state); err != nil {
		return out, err
	}
	if err := os.Remove(p.treeFile("plan.json")); err != nil {
		return out, err
	}
	out.Map, err = p.follow(ctx, plan.Name)
	return out, err
}

// TreeGrowth is a new branch: its head, and the files that have to be committed
// before a worker starts. Changed are only cards.
type TreeGrowth struct {
	TreeHead
	Made, Changed []string
}

// GrowBranch makes the folder and the card of a new branch, names it in the card of
// its father and puts it on the map. Of the old files only cards change. Does may be
// the user's whole order: the card gets its first sentence.
func (p *Project) GrowBranch(ctx context.Context, b TreeBranch) (TreeGrowth, error) {
	p.growing.Lock()
	defer p.growing.Unlock()
	k, err := p.kept()
	if err != nil {
		return TreeGrowth{}, err
	}
	if !k.Held {
		return TreeGrowth{}, errors.New("this project is not kept as a tree")
	}
	if !fs.ValidPath(b.Address) || b.Address == "." {
		return TreeGrowth{}, errors.New("a new branch needs an address")
	}
	root, err := os.OpenRoot(p.folder)
	if err != nil {
		return TreeGrowth{}, err
	}
	defer root.Close()
	var fathers []tree.Place
	for at := path.Dir(b.Address); ; at = path.Dir(at) {
		place := tree.Place{Folder: path.Join(k.Folder, at), Address: at}
		if at == "." {
			place.Address = ""
		}
		if info, err := root.Lstat(place.Folder); err != nil || !info.IsDir() {
			return TreeGrowth{}, fmt.Errorf("there is no branch %s to grow from", at)
		}
		card := path.Join(place.Folder, tree.CardName)
		if _, err := root.Lstat(card); err == nil {
			data, err := files.Read(p.folder, card)
			if err == nil {
				place.Card, err = tree.ReadCard(data)
			}
			if err != nil {
				return TreeGrowth{}, fmt.Errorf("the card %s cannot be read", card)
			}
		}
		if fathers = append(fathers, place); at == "." {
			break
		}
	}
	language := k.Language
	if language == "" {
		if language, err = p.language(ctx, fathers[0].Folder); err != nil {
			return TreeGrowth{}, err
		}
	}
	made, changed, err := tree.Grow(ctx, p.folder, fathers, tree.Branch{Name: path.Base(b.Address), Does: tree.Sentence(b.Does), Imports: b.Imports}, language)
	out := TreeGrowth{Made: made, Changed: changed}
	if err != nil {
		return out, err
	}
	if _, err := p.FollowTree(ctx); err != nil {
		return out, err
	}
	out.TreeHead, err = p.TreeHead(ctx, b.Address, "")
	return out, err
}

var sourceLanguages = map[string]string{".go": "go", ".py": "python", ".js": "javascript", ".jsx": "javascript", ".mjs": "javascript", ".ts": "typescript", ".tsx": "typescript", ".vue": "typescript", ".svelte": "javascript"}

// language is that of most code in the father's folder, or else in the project.
func (p *Project) language(ctx context.Context, father string) (string, error) {
	list, err := files.Folder(ctx, p.folder)
	if err != nil {
		return "", err
	}
	for _, in := range []string{father, "."} {
		count := map[string]int{}
		best := ""
		for _, f := range list.Files {
			if (in == "." || strings.HasPrefix(f.Path, in+"/")) && !foreign(f.Path) && f.Source {
				ending := path.Ext(f.Path)
				if count[ending]++; best == "" || count[ending] > count[best] {
					best = ending
				}
			}
		}
		if best != "" {
			return sourceLanguages[best], nil // "" for a language without a starter
		}
	}
	return "", nil
}

// FollowTree brings the map up to date with the cards, without an engine. Call it when
// work was joined. A folder with a card becomes a part, with the files that lie in it;
// what no card stands for stays as it was drawn. Without a change there is no new
// revision, and the new one is accepted when the one before was.
func (p *Project) FollowTree(ctx context.Context) (Map, error) {
	return p.follow(ctx, "")
}

func (p *Project) follow(ctx context.Context, title string) (Map, error) {
	p.following.Lock()
	defer p.following.Unlock()
	k, err := p.kept()
	if err != nil {
		return Map{}, err
	}
	was, err := p.book.Newest(false)
	first := errors.Is(err, ErrNoMap)
	if err != nil && !first || !k.Held {
		return outward(was), err
	}
	list, err := files.Folder(ctx, p.folder)
	if err != nil {
		return Map{}, err
	}
	cards := map[string]*tree.Card{} // by folder
	for _, f := range list.Files {
		dir := path.Dir(f.Path)
		if path.Base(f.Path) != tree.CardName || foreign(f.Path) {
			continue
		}
		if data, err := files.Read(p.folder, f.Path); err == nil {
			if c, err := tree.ReadCard(data); err == nil && path.Join(k.Folder, c.Address) == dir {
				cards[dir] = c
			}
		}
	}
	// nearest is the folder of the card that a folder belongs to; what lies above the
	// root belongs to the root.
	nearest := func(dir string) string {
		for d := dir; ; d = path.Dir(d) {
			if cards[d] != nil {
				return d
			}
			if d == "." {
				break
			}
		}
		if cards[k.Folder] != nil && (dir == "." || strings.HasPrefix(k.Folder, dir+"/")) {
			return k.Folder
		}
		return ""
	}
	owner, ids := map[string]string{}, map[string]string{} // a file to its part; the folder of a card to its part
	folderOwner := map[string]string{}
	m := was.Map
	m.Parts, m.Lines, m.Areas = nil, slices.Clone(m.Lines), slices.Clone(m.Areas)
	at := map[string]int{}
	for _, x := range was.Map.Parts {
		for _, f := range x.Files {
			owner[f] = x.ID
			dir := path.Dir(f)
			if prev, ok := folderOwner[dir]; ok && prev != x.ID {
				folderOwner[dir] = ""
			} else {
				folderOwner[dir] = x.ID
			}
		}
		at[x.ID] = len(m.Parts)
		x.Files = nil
		m.Parts = append(m.Parts, x)
	}
	if first {
		if m.Title = title; title == "" {
			m.Title = filepath.Base(p.folder)
		}
	}
	folders := slices.Sorted(maps.Keys(cards)) // a father comes before its children
	for _, dir := range folders {
		if dir == k.Folder { // also when it is "."
			folders = slices.Insert(slices.DeleteFunc(folders, func(d string) bool { return d == dir }), 0, dir)
			break
		}
	}
	for _, dir := range folders {
		c := cards[dir]
		x := revisions.Part{ID: partID(c.Address), Name: path.Base(dir), Does: c.Does}
		if c.Address == "" {
			x.Name = m.Title
		} else {
			x.Parent = ids[nearest(path.Dir(dir))]
		}
		if i, ok := at[x.ID]; ok {
			m.Parts[i] = x
		} else {
			at[x.ID] = len(m.Parts)
			m.Parts = append(m.Parts, x)
		}
		ids[dir] = x.ID
	}
	for _, f := range list.Files {
		dir, id := nearest(path.Dir(f.Path)), owner[f.Path]
		if dir != "" && (dir != k.Folder || id == "" || strings.HasPrefix(id, "node-") || path.Base(f.Path) == tree.CardName) {
			id = ids[dir]
		} else if id == "" && f.Source {
			// Without a card, inherit the closest folder's unambiguous owner.
			for d := path.Dir(f.Path); ; d = path.Dir(d) {
				if inherited, ok := folderOwner[d]; ok {
					id = inherited
					break
				}
				if d == "." {
					break
				}
			}
		}
		if id != "" {
			m.Parts[at[id]].Files = append(m.Parts[at[id]].Files, f.Path)
		}
	}
	prune(&m)
	if err := p.followLinks(ctx, list, &m); err != nil {
		return Map{}, err
	}
	if !first && revisions.Digest(m) == was.Digest {
		return p.withAccepted(outward(was))
	}
	why := "Drawn from the cards of the tree"
	if m.Limit != "" {
		why += ". " + m.Limit
	}
	saved, err := p.book.Save(m, was.Number, why, revisions.By{})
	if err != nil {
		return Map{}, err
	}
	if first || was.Accepted {
		if err := p.Accept(saved.Number, saved.Digest); err != nil {
			return Map{}, err
		}
		saved.Accepted = true
	}
	return p.withAccepted(outward(saved))
}

// prune takes away parts that have no file left, and what pointed at them.
func prune(m *revisions.Map) {
	full, parent := map[string]bool{}, map[string]string{}
	for _, x := range m.Parts {
		parent[x.ID] = x.Parent
	}
	for _, x := range m.Parts {
		for id := x.ID; id != "" && len(x.Files) > 0 && !full[id]; id = parent[id] {
			full[id] = true
		}
	}
	m.Parts = slices.DeleteFunc(m.Parts, func(x revisions.Part) bool { return !full[x.ID] })
	m.Lines = slices.DeleteFunc(m.Lines, func(l revisions.Line) bool { return !full[l.From] || !full[l.To] })
	for i := range m.Areas {
		m.Areas[i].Parts = slices.DeleteFunc(slices.Clone(m.Areas[i].Parts), func(id string) bool { return !full[id] })
	}
	m.Areas = slices.DeleteFunc(m.Areas, func(a revisions.Area) bool { return len(a.Parts) == 0 })
}

// partID is the id on the map for an address, which may have a slash.
func partID(address string) string {
	if address == "" {
		return "tree-root"
	}
	return "node-" + hex.EncodeToString([]byte(address))
}

// followLinks replaces code links and keeps stated connections that still
// have both ends. Each import is resolved again after a move or deletion.
func (p *Project) followLinks(ctx context.Context, list *files.Tree, m *revisions.Map) error {
	paths := make([]string, len(list.Files))
	for i, f := range list.Files {
		paths[i] = f.Path
	}
	uses, problems, err := p.scans.Read(ctx, paths, list.Each)
	if err != nil {
		return err
	}
	var parts []create.Part
	for _, part := range m.Parts {
		parts = append(parts, create.Part(part))
	}
	var edges []create.Use
	for _, u := range uses {
		edges = append(edges, create.Use{From: u.From, To: u.To, Name: u.Name})
	}
	m.Limit = mapLimit(list.Files, problems)
	m.Imports = nil
	m.Exact = true
	old := m.Lines
	m.Lines = nil
	seen := map[[2]string]bool{}
	for _, l := range create.Lines(parts, edges) {
		seen[[2]string{l.From, l.To}] = true
		m.Lines = append(m.Lines, revisions.Line(l))
	}
	for _, l := range old {
		if l.Stated && !seen[[2]string{l.From, l.To}] {
			m.Lines = append(m.Lines, l)
		}
	}
	return drawSplit(ctx, list, m)
}
