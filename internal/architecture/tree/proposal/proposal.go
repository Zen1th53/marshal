package proposal

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"
)

// Link is one break between two folders at one place.
type Link struct {
	File     string
	Line     int
	From, To string // folders
}

// Pair is two main folders that touch each other. First is the one that uses the
// other; with BothWays each uses the other.
type Pair struct {
	First, Second string
	Places        int
	BothWays      bool
}

// The shapes of a project.
const (
	Tree    = "tree" // or nearly one
	Tangled = "tangled"
	Flat    = "flat"
)

const (
	Keep  = "Keep it a tree"
	Grow  = "Grow new features as new branches"
	Start = "Start a root and the first branches"
	Leave = "Leave it as it is"
)

// Proposal is the one way that fits, with the figures it comes from.
type Proposal struct {
	Shape           string
	Root            string   // the folder below which the project divides; "." for the project itself
	Folders         []string // the main folders in it, each a branch if it were a tree
	Alone           []string // those that touch no other one in a wrong way
	Sources, Breaks int
	Unknown         int    // places that could not be followed
	Knots           []Pair // the worst first
	Choice, Leave   string // the two buttons
	Summary         string
	Ask, Why        string // Why is shown when the user clicks Ask
}

// count is one level of the project: how much code each folder of it has.
func count(sources []string, root string) (folders map[string]int, own int) {
	folders = map[string]int{}
	for _, file := range sources {
		rest, ok := below(file, root)
		if !ok || aside(file) {
			continue
		}
		if name, _, deep := strings.Cut(rest, "/"); deep {
			folders[name]++
		} else {
			own++
		}
	}
	return folders, own
}

func below(file, root string) (string, bool) {
	if root == "." {
		return file, true
	}
	return strings.CutPrefix(file, root+"/")
}

// aside tells what says nothing about the shape: tests look at the code from
// outside, and settings only name tools.
func aside(file string) bool {
	base := path.Base(file)
	if strings.Contains(base, ".config.") || strings.HasSuffix(base, ".html") {
		return true
	}
	for part := range strings.SplitSeq(path.Dir(file), "/") {
		switch part {
		case "test", "tests", "__tests__", "spec", "e2e", "testdata", "docs", "examples", "scripts":
			return true
		}
	}
	return false
}

// Root finds the folder below which the project divides, for example src: it goes
// down while nearly all the code lies in one folder that divides further.
func Root(sources []string) string {
	root := "."
	for {
		folders, own := count(sources, root)
		all, most := own, ""
		for name, n := range folders {
			all += n
			if most == "" || n > folders[most] || n == folders[most] && name < most {
				most = name
			}
		}
		if most == "" || len(folders) > 1 && folders[most]*5 < all*4 {
			return root
		}
		next := path.Join(root, most)
		if inner, _ := count(sources, next); len(inner) < 2 && !leads(sources, next) {
			return root
		}
		root = next
	}
}

// leads tells whether the project divides somewhere below a chain of single folders.
func leads(sources []string, root string) bool {
	for {
		folders, own := count(sources, root)
		if own > 0 || len(folders) != 1 {
			return len(folders) > 1
		}
		for name := range folders {
			root = path.Join(root, name)
		}
	}
}

// Build makes the proposal from what a study found below root. links is how many
// uses there are between folders, right ones too.
func Build(root string, sources []string, breaks []Link, links, unknown int, held bool) Proposal {
	p := Proposal{Root: root, Unknown: unknown, Leave: Leave, Ask: "Why this way?"}
	folders, _ := count(sources, root)
	for name := range folders {
		p.Folders = append(p.Folders, name)
	}
	slices.Sort(p.Folders)
	for _, file := range sources {
		if !aside(file) {
			p.Sources++
		}
	}
	main := func(folder string) string {
		rest, ok := below(folder, root)
		if !ok || folder == root {
			return ""
		}
		name, _, _ := strings.Cut(rest, "/")
		return name
	}
	touched := map[string]bool{}
	pairs := map[[2]string]*Pair{}
	seen := map[Link]bool{}
	for _, l := range breaks {
		if aside(l.File) || seen[l] {
			continue
		}
		seen[l] = true
		p.Breaks++
		a, b := main(l.From), main(l.To)
		if a == "" || b == "" || a == b {
			continue
		}
		touched[a], touched[b] = true, true
		key := [2]string{min(a, b), max(a, b)}
		pair := pairs[key]
		if pair == nil {
			pair = &Pair{First: a, Second: b}
			pairs[key] = pair
		}
		pair.BothWays = pair.BothWays || a != pair.First
		pair.Places++
	}
	for _, pair := range pairs {
		p.Knots = append(p.Knots, *pair)
	}
	slices.SortFunc(p.Knots, func(a, b Pair) int {
		return cmp.Or(cmp.Compare(b.Places, a.Places), cmp.Compare(a.First, b.First), cmp.Compare(a.Second, b.Second))
	})
	for _, name := range p.Folders {
		if !touched[name] {
			p.Alone = append(p.Alone, name)
		}
	}
	p.recommend(links, held)
	return p
}

func many(n int, one, more string) string {
	switch n {
	case 0:
		return "no " + more
	case 1:
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, more)
}

const general = " Nobody points sideways in a tree, so a branch can be changed, rebuilt or given to one worker without touching the others. What two branches need is written in each."

func (p *Proposal) recommend(links int, held bool) {
	circle := slices.ContainsFunc(p.Knots, func(k Pair) bool { return k.BothWays })
	folders := many(len(p.Folders), "main folder", "main folders")
	switch {
	case !held && len(p.Folders) < 2:
		p.Shape, p.Choice = Flat, Start
		p.Summary = "This project has no branches yet. I will put a root card around what is there and grow the first branches from it. Your files stay as they are."
		p.Why = fmt.Sprintf("I found %s and %s. There is nothing yet that divides the work, so every change meets every other one.", many(p.Sources, "code file", "code files"), folders)
	case !circle && p.Breaks <= max(1, links/10):
		p.Shape, p.Choice = Tree, Keep
		p.Summary = "This project is a tree. I will hold new work to its branches."
		p.Why = fmt.Sprintf("I found %s and no link that breaks a tree.", folders)
		if p.Breaks > 0 {
			p.Summary = "This project is nearly a tree. I will hold new work to its branches and leave the old links alone."
			p.Why = fmt.Sprintf("I found %s, and only %s between folders outside a tree.", folders, many(p.Breaks, "link", "links"))
		}
	default:
		p.Shape, p.Choice = Tangled, Grow
		p.Summary = "I will leave the old code as it is and grow new features as new branches. Nothing old is rewritten unless you ask for it."
		p.Why = fmt.Sprintf("I found %s, and %s between folders outside a tree.", folders, many(p.Breaks, "link", "links"))
		if len(p.Knots) > 0 {
			k := p.Knots[0]
			if k.BothWays {
				p.Why += fmt.Sprintf(" %s and %s reach into each other in %d places; a change in one can break the other.", k.First, k.Second, k.Places)
			} else {
				p.Why += fmt.Sprintf(" %s reaches into %s in %s; a change in %s can break %s.", k.First, k.Second, many(k.Places, "place", "places"), k.Second, k.First)
			}
		}
		p.Why += " New features grown as their own branches cannot add to that."
	}
	if p.Unknown > 0 {
		p.Why += fmt.Sprintf(" I could not follow %s.", many(p.Unknown, "place", "places"))
	}
	p.Why += general
}
