package guard

import (
	"io/fs"
	"path"
	"slices"
	"strings"
)

// File is one entry of a snapshot. ID changes with its bytes. Foreign files,
// such as installed packages and the folders of tools, are no part of the
// tree; only the scope of the order counts for them.
type File struct {
	ID, Data        string
	Mode            fs.FileMode
	Source, Foreign bool
}

// Use is one import as it is written. An empty Folder and External together
// mean that its target was not found.
type Use struct {
	File                   string
	Line                   int
	Name, Folder, External string
}

type Snapshot struct {
	Files map[string]File
	Uses  []Use
}

// The kinds of finding. Only a direction has From and To.
const (
	Sideways  = "sideways"
	Upward    = "upward"
	Skipped   = "skipped"
	Boundary  = "boundary" // to or from a place outside the tree
	Card      = "card"
	Placement = "placement"
	External  = "external"
	Outside   = "outside" // changed outside the reserved folder
	Unknown   = "unknown"
)

// Finding is one break, or with Unknown one import that could not be followed.
// From, To and Father are folders. Father is the only one that may use To.
type Finding struct {
	Kind, File       string
	Line             int
	From, To, Father string
	Text             string
	Existing         bool
}

// Direction tells whether the finding is about who uses whom.
func (f Finding) Direction() bool {
	return f.Kind == Sideways || f.Kind == Upward || f.Kind == Skipped || f.Kind == Boundary
}

func Valid(p string) bool {
	return fs.ValidPath(p) && !strings.ContainsAny(p, "\\\x00\r\n") && !strings.Contains(p, ":")
}

func within(p, dir string) bool { return dir == "." || p == dir || strings.HasPrefix(p, dir+"/") }

// Name is how a folder is called in a sentence: by its address in the tree.
func Name(root, dir string) string {
	switch {
	case dir == root:
		return "the root"
	case within(dir, root):
		return address(root, dir)
	}
	return dir
}

// Matching counts occurrences instead of lines. Moving a line keeps an old break,
// while a second import of the same target is a new one.
type identity struct{ kind, file, detail string }

// Check holds after against the rules and tells which breaks were there before.
// worker is what the writer of reserved made of before; it differs from after only
// when somebody else added agreed changes elsewhere.
func Check(root, reserved string, before, worker, after Snapshot, growing bool, named ...string) []Finding {
	var out []Finding
	old := map[identity]int{}
	// Only folders already present without a card may remain outside
	// the new branches when an old project gains its first root card.
	var legacy map[string]bool
	if growing {
		legacy = map[string]bool{}
		for file, f := range before.Files {
			if f.Foreign || !within(file, root) {
				continue
			}
			for d := path.Dir(file); d != root && d != "." && !legacy[d]; d = path.Dir(d) {
				if _, ok := before.Files[path.Join(d, cardName)]; ok {
					break
				}
				legacy[d] = true
			}
		}
	}
	before.inspect(root, legacy, func(f Finding, detail string) { old[identity{f.Kind, f.File, detail}]++ })
	after.inspect(root, legacy, func(f Finding, detail string) {
		key := identity{f.Kind, f.File, detail}
		if old[key] > 0 {
			old[key]--
			f.Existing = true
		}
		out = append(out, f)
	})
	// A folder keeps its card, also where no other card asks for one.
	for p, f := range before.Files {
		dir := path.Dir(p)
		if _, ok := after.Files[p]; ok || f.Foreign || path.Base(p) != cardName || !within(dir, root) || after.carded(root, dir) {
			continue
		}
		for left := range after.Files {
			if within(left, dir) {
				out = append(out, Finding{Kind: Card, File: p, Text: "The card of " + Name(root, dir) + " is gone."})
				break
			}
		}
	}
	// Both names of a rename are seen: one is gone, the other is new.
	outside := func(p, did string) {
		if (!within(p, reserved) || p == reserved) && !slices.Contains(named, p) {
			out = append(out, Finding{Kind: Outside, File: p, Text: "This file was " + did + ", but it lies outside " + Name(root, reserved) + ", the branch of this work."})
		}
	}
	for p := range before.Files {
		if _, ok := worker.Files[p]; !ok {
			outside(p, "deleted")
		}
	}
	for p, f := range worker.Files {
		b, ok := before.Files[p]
		if !ok {
			outside(p, "added")
		} else if b.ID != f.ID || b.Mode != f.Mode {
			outside(p, "changed")
		}
	}
	order(out)
	return out
}

// Directions reads who uses whom, without asking for cards. links counts the uses
// from one folder to another, right ones too.
func Directions(root string, s Snapshot) (found []Finding, links int) {
	links = s.uses(root, nil, func(f Finding, _ string) { found = append(found, f) })
	order(found)
	return found, links
}

func order(all []Finding) {
	rank := func(f Finding) int {
		switch {
		case f.Existing:
			return 3
		case f.Kind == Unknown:
			return 2
		case f.Kind == Card || f.Kind == Placement:
			return 1 // the code first: that is what somebody has to rewrite
		}
		return 0
	}
	slices.SortStableFunc(all, func(a, b Finding) int {
		if n := rank(a) - rank(b); n != 0 {
			return n
		}
		if n := strings.Compare(a.File, b.File); n != 0 {
			return n
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Text, b.Text)
	})
}

func (s Snapshot) inspect(root string, legacy map[string]bool, report func(Finding, string)) {
	cards := s.cards(root, legacy, report)
	// Branch names in a package list are subject to the same directions as code.
	s.Uses = slices.Clip(s.Uses)
	for dir, c := range cards {
		for _, dep := range c.imports {
			name := strings.TrimPrefix(dep, "project/"+root+"/")
			name = strings.TrimPrefix(name, root+"/")
			branch, _, _ := strings.Cut(name, "/")
			to := path.Join(root, branch)
			if _, ok := cards[to]; ok && to != root {
				// A bare package name can also be a sibling's folder name.
				if name == dep && slices.ContainsFunc(s.Uses, func(u Use) bool {
					return u.External == dep && !s.Files[u.File].Foreign && within(u.File, dir)
				}) {
					continue
				}
				s.Uses = append(s.Uses, Use{File: path.Join(dir, cardName), Folder: to, Name: dep})
			}
		}
	}
	s.uses(root, cards, report)
}

func (s Snapshot) uses(root string, cards map[string]card, report func(Finding, string)) (links int) {
	// What lies above the root folder, such as an entry file or the settings of a
	// tool, belongs to the root.
	place := func(dir string) string {
		if within(root, dir) {
			return root
		}
		return dir
	}
	for _, u := range s.Uses {
		if s.Files[u.File].Foreign {
			continue
		}
		from := place(path.Dir(u.File))
		f := Finding{File: u.File, Line: u.Line, From: from}
		if u.External != "" {
			at, ok := head(cards, root, from)
			if !ok || cards[at].bad || Valid(u.External) && cards[at].allows(u.External) {
				continue
			}
			f.Kind, f.From = External, ""
			f.Text = "The card of " + Name(root, at) + " does not list the package " + u.External + "."
			report(f, u.Name)
			continue
		}
		if u.Folder == ".." {
			links++
			f.Kind, f.To = Boundary, u.Folder
			f.Text = "This import reaches outside the project folder."
			report(f, u.Name)
			continue
		}
		if u.Folder == "" {
			f.Kind, f.From = Unknown, ""
			f.Text = "Could not check what is loaded here."
			detail := u.Name
			if u.Line == 0 {
				f.Text = "Could not check the " + u.Name + " of this file."
			} else if lines := strings.Split(s.Files[u.File].Data, "\n"); u.Line <= len(lines) {
				detail += "\n" + strings.TrimSpace(lines[u.Line-1])
			}
			report(f, detail)
			continue
		}
		to := place(u.Folder)
		if from == to {
			continue
		}
		links++
		if path.Dir(to) == from && within(from, root) {
			continue
		}
		f.To = to
		me, it := Name(root, from), Name(root, to)
		switch {
		case !within(to, root) || !within(from, root):
			f.Kind = Boundary
			f.Text = me + " uses " + it + ", and one of them lies outside the tree."
		case within(from, to):
			f.Kind = Upward
			f.Text = me + " points up to " + it + ". A branch never uses what stands above it. Write what it needs in " + me + "."
		default:
			f.Father = path.Dir(to)
			only := " Only " + Name(root, f.Father) + " may use " + it + "."
			if f.Kind = Sideways; within(to, from) {
				f.Kind = Skipped
				f.Text = me + " reaches past its own children to " + it + "." + only
			} else {
				f.Text = me + " points sideways to " + it + "." + only + " Write what " + me + " needs in " + me + "."
			}
		}
		report(f, u.Name+"\n"+to)
	}
	return links
}

// head is the card that lists the packages of a folder: that of the root for the
// root, else the topmost card on the way down. Old folders without cards have none.
func head(cards map[string]card, root, dir string) (string, bool) {
	if _, ok := cards[root]; ok && dir == root {
		return root, true
	}
	at, ok := "", false
	for d := dir; d != root && d != "." && within(d, root); d = path.Dir(d) {
		if _, has := cards[d]; has {
			at, ok = d, true
		}
	}
	return at, ok
}
