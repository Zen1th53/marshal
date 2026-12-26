package proposal

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

type Finding struct {
	File           string
	Line           int
	Target, Reason string
}

type Pair struct {
	First, Second string
	Places        int
	BothWays      bool
}

type Proposal struct {
	Root                                 string
	Folders, Independent                 []string
	Sources, Crossings, Breaks, Unknown  int
	Knots                                []Pair
	Recommendation, Alternative, Explain string
	Summary                              string
	why                                  string
}

func (p Proposal) Why() string { return p.why }

const (
	keep   = "Keep it a tree"
	follow = "Keep the existing branches"
	grow   = "Grow new features as separate branches"
	start  = "Start a root and the first branches"
)

// Build looks through a single enclosing folder, such as src, to find
// the first level where the code divides. A source line counts once
// per pair even when an import resolves to several files.
func Build(sources []string, breaks, unknown []Finding) Proposal {
	p := Proposal{Sources: len(sources), Breaks: len(breaks), Unknown: len(unknown), Alternative: "Leave it as it is", Explain: "Why this way?"}
	if len(sources) > 0 {
		prefix := sources[0]
		for _, file := range sources[1:] {
			for prefix != "" && !strings.HasPrefix(file, prefix) {
				prefix = prefix[:len(prefix)-1]
			}
		}
		p.Root = prefix[:strings.LastIndex(prefix, "/")+1]
	}
	head := func(file string) string {
		rel, ok := strings.CutPrefix(file, p.Root)
		name, _, dir := strings.Cut(rel, "/")
		if !ok || !dir {
			return ""
		}
		return name
	}
	seen, involved := map[string]bool{}, map[string]bool{}
	for _, file := range sources {
		if h := head(file); h != "" && !seen[h] {
			seen[h] = true
			p.Folders = append(p.Folders, h)
		}
	}
	slices.Sort(p.Folders)
	type place struct {
		file string
		line int
		a, b string
	}
	sites := map[place]bool{}
	pairs := map[[2]string]*Pair{}
	for _, f := range breaks {
		a, b := head(f.File), head(f.Target)
		involved[a], involved[b] = true, true
		if a == "" || b == "" || a == b {
			continue
		}
		key := [2]string{min(a, b), max(a, b)}
		pair := pairs[key]
		if pair == nil {
			pair = &Pair{First: a, Second: b}
			pairs[key] = pair
		}
		if a != pair.First {
			pair.BothWays = true
		}
		site := place{f.File, f.Line, a, b}
		if !sites[site] {
			sites[site] = true
			pair.Places++
			p.Crossings++
		}
	}
	for _, pair := range pairs {
		p.Knots = append(p.Knots, *pair)
	}
	slices.SortFunc(p.Knots, func(a, b Pair) int {
		return cmp.Or(cmp.Compare(b.Places, a.Places), cmp.Compare(a.First, b.First), cmp.Compare(a.Second, b.Second))
	})
	for _, f := range unknown {
		involved[head(f.File)] = true
	}
	for _, h := range p.Folders {
		if !involved[h] {
			p.Independent = append(p.Independent, h)
		}
	}
	p.Root = strings.TrimSuffix(p.Root, "/")
	p.recommend()
	return p
}

func count(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func (p *Proposal) recommend() {
	var why string
	switch {
	case len(p.Folders) < 2:
		p.Recommendation = start
		p.Summary = "I’ll connect the first branches around the files already here."
		why = fmt.Sprintf("I found %s and fewer than two main code folders. A root gives the first branches a place to connect.", count(p.Sources, "source file"))
	case p.Breaks == 1 && p.Unknown == 0:
		p.Recommendation = follow
		p.Summary = "I’ll keep new work within these branches and leave the old link alone."
		why = fmt.Sprintf("I found just one link outside the tree rules in %d main folders. New work can follow these branches without adding another such link.", len(p.Folders))
	case p.Breaks > 0 || p.Unknown > 0:
		p.Recommendation = grow
		p.Summary = "I’ll leave the old code as it is and give each new feature its own branch."
		why = fmt.Sprintf("I found %s in a project with %d main folders.", count(p.Breaks, "tree break"), len(p.Folders))
		if len(p.Knots) > 0 {
			k := p.Knots[0]
			if k.BothWays {
				why = fmt.Sprintf("%s and %s use each other in %d places.", k.First, k.Second, k.Places)
			} else {
				why = fmt.Sprintf("%s uses %s on %s.", k.First, k.Second, count(k.Places, "source line"))
			}
		}
		why += " Separate branches let new features stay clear of old dependencies."
	default:
		p.Recommendation = keep
		p.Summary = "I’ll hold new work to these branches."
		why = fmt.Sprintf("I found %d main folders and no links that break the tree rules. New work can follow those folders.", len(p.Folders))
	}
	if p.Unknown > 0 {
		why += fmt.Sprintf(" I could not check %s.", count(p.Unknown, "item"))
	}
	p.why = why + " Without sideways links, one worker can change or rebuild a branch without touching the others. What two branches need is written in each."
}

type Policy struct {
	Choice, Instruction               string
	CheckNewBranches, RejectNewBreaks bool
}

func (p Proposal) Policy(choice string) Policy {
	if choice == p.Alternative {
		return Policy{Choice: choice}
	}
	if choice != p.Recommendation {
		return Policy{}
	}
	instruction := "Follow the existing branches and grow under the closest fitting parent."
	switch choice {
	case grow:
		instruction = "Leave existing code alone and grow each new feature as its own branch."
	case start:
		instruction = "Use the project root to connect the first branches around the existing files."
	}
	return Policy{choice, instruction + " Edit old files only when asked. Import only direct children. Copy and adapt needed behavior inside your branch. Add no new tree breaks.", true, true}
}
