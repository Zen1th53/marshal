// Command archbench is a development tool that measures Marshal's
// architecture engine on a repository checkout. It calls the same exported
// functions the product calls (archconform through archtree) and writes what
// they return as JSON, so an outside scorer can compare it with an
// independent truth. It is not part of the shipped product and it runs no
// project code.
//
//	archbench dump <repo> <out.json> [commit]       extraction and the whole-tree check
//	                                                under one part per directory
//	archbench check <repo> <contract.json> [commit] whole-tree check of a contract
//	archbench admit <repo> <contract.json> [commit] what submit would refuse: paths listed
//	                                                twice, source no part owns
//	archbench fixture <name> <dir>                  write a fixture of the built-in corpus
//	archbench fixtures                              list the built-in corpus
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/archtree"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; {
	case cmd == "dump" && (len(args) == 2 || len(args) == 3):
		err = dump(args[0], args[1], optional(args, 2, "HEAD"))
	case cmd == "check" && (len(args) == 2 || len(args) == 3):
		err = check(args[0], args[1], optional(args, 2, "HEAD"))
	case cmd == "admit" && (len(args) == 2 || len(args) == 3):
		err = admit(args[0], args[1], optional(args, 2, "HEAD"))
	case cmd == "fixture" && len(args) == 2:
		err = writeFixture(args[0], args[1])
	case cmd == "fixtures" && len(args) == 0:
		for _, name := range fixtureNames() {
			fmt.Println(name)
		}
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "archbench:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: archbench dump <repo> <out.json> [commit] | check <repo> <contract.json> [commit] | admit <repo> <contract.json> [commit] | fixture <name> <dir> | fixtures")
	os.Exit(2)
}

func optional(args []string, i int, fallback string) string {
	if len(args) > i {
		return args[i]
	}
	return fallback
}

// commitTree resolves a commit and reads its tree from Git objects.
func commitTree(ctx context.Context, repo, commit string) (archconform.Tree, error) {
	repo, err := filepath.Abs(repo)
	if err != nil {
		return archconform.Tree{}, err
	}
	cmd, err := hostgit.Command(ctx, repo, "rev-parse", "--verify", "--end-of-options", commit+"^{commit}")
	if err != nil {
		return archconform.Tree{}, err
	}
	out, err := cmd.Output()
	if err != nil {
		return archconform.Tree{}, fmt.Errorf("no such commit %q in %s", commit, repo)
	}
	return archtree.Commit(ctx, repo, strings.TrimSpace(string(out)))
}

// PartitionContract is the benchmark's fixed grouping: one part per
// directory that holds in-scope source, the repository root's own files in a
// part of their own, and no declared dependency, so every use of another
// part is reported.
func PartitionContract(sources []string) projectcontext.Contract {
	dirs := map[string]bool{}
	for _, f := range sources {
		dirs[path.Dir(f)] = true
	}
	c := projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, ID: "archbench", Revision: 1, Purpose: "benchmark partition",
		Invariants: []string{"one part per directory"}, ExplicitDependencies: true, Compiled: &projectcontext.Compiled{Engine: archconform.EngineVersion}}
	for d := range dirs {
		p := d
		if d == "." {
			p = "*"
		}
		c.Components = append(c.Components, projectcontext.Component{ID: d, Responsibility: "directory " + d, Paths: []string{p}})
	}
	sort.Slice(c.Components, func(i, j int) bool { return c.Components[i].ID < c.Components[j].ID })
	return c
}

type dumpFile struct {
	Language string               `json:"language"`
	Read     bool                 `json:"read"`
	Problem  *archconform.Finding `json:"problem,omitempty"`
	Specs    []string             `json:"specs"`
	Sites    []archconform.Import `json:"sites"`
}

type dumpEdge struct {
	From   string `json:"from"`
	ToPart string `json:"to_part"`
	Import string `json:"import"`
	Line   int    `json:"line,omitempty"`
}

type dumpOut struct {
	Schema          string                               `json:"schema"`
	Engine          string                               `json:"engine"`
	Partition       map[string]any                       `json:"partition"`
	Repo            string                               `json:"repo"`
	Commit          string                               `json:"commit"`
	Snapshot        string                               `json:"snapshot"`
	FilesTotal      int                                  `json:"files_total"`
	InScope         []string                             `json:"in_scope"`
	OutOfScope      map[string]int                       `json:"out_of_scope_source_by_rule"`
	Files           map[string]*dumpFile                 `json:"files"`
	CheckStatus     archconform.Status                   `json:"check_status"`
	CheckUnknown    map[string]int                       `json:"check_unknown_counts"`
	CheckFindings   map[string]int                       `json:"check_finding_counts"`
	CheckLanguages  map[string]archconform.LanguageCount `json:"check_languages"`
	UnknownByReason map[string]int                       `json:"unknown_sites_by_reason"`
	PartEdges       []dumpEdge                           `json:"part_edges"`
	Parts           int                                  `json:"parts"`
	Seconds         map[string]float64                   `json:"seconds"`
}

func dump(repo, outPath, commit string) error {
	ctx := context.Background()
	tree, err := commitTree(ctx, repo, commit)
	if err != nil {
		return err
	}
	o := dumpOut{Schema: "archbench-dump/2", Engine: "v2", Repo: repo, Commit: tree.Commit, FilesTotal: len(tree.Files),
		Files: map[string]*dumpFile{}, Seconds: map[string]float64{}, OutOfScope: map[string]int{}, UnknownByReason: map[string]int{}, CheckFindings: map[string]int{}}
	t0 := time.Now()
	x, err := archconform.Extract(tree, archconform.ExtractOptions{})
	if err != nil {
		return err
	}
	o.Seconds["extract"] = time.Since(t0).Seconds()
	snap := x.Snapshot()
	o.Snapshot = snap.Digest()
	o.InScope = snap.Sources()
	for _, f := range snap.Files() {
		if language, _ := archconform.Language(f); language != "" {
			if rule := snap.Scope().Excluded(f); rule != "" {
				o.OutOfScope[rule]++
			}
		}
	}
	for _, f := range o.InScope {
		language, _ := archconform.Language(f)
		df := &dumpFile{Language: language, Specs: []string{}, Sites: []archconform.Import{}}
		if facts := x.Files[f]; facts != nil {
			df.Read, df.Problem, df.Sites = facts.Read, facts.Problem, facts.Imports
			for _, site := range facts.Imports {
				if site.Unknown != archconform.ReasonDynamicImport {
					df.Specs = append(df.Specs, site.Spec)
				}
				if site.Unknown != "" {
					o.UnknownByReason[site.Unknown]++
				}
			}
		}
		o.Files[f] = df
	}
	contract := PartitionContract(o.InScope)
	o.Parts = len(contract.Components)
	o.Partition = map[string]any{"kind": "directory", "root": "star", "parts": o.Parts}
	t1 := time.Now()
	report, err := archconform.CheckExtraction(contract, x)
	if err != nil {
		return err
	}
	o.Seconds["check"] = time.Since(t1).Seconds()
	o.CheckStatus, o.CheckUnknown, o.CheckLanguages = report.Status, report.UnknownCounts, report.Languages
	for _, f := range report.Findings {
		o.CheckFindings[f.Kind]++
		if f.Kind == archconform.KindUndeclaredDependency {
			o.PartEdges = append(o.PartEdges, dumpEdge{From: f.File, ToPart: f.Uses, Import: f.Import, Line: f.Line})
		}
	}
	w, err := os.Create(outPath)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(w).Encode(o); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	fmt.Printf("%s: files=%d in_scope=%d parts=%d edges=%d status=%s unknown=%v extract=%.1fs check=%.1fs\n",
		filepath.Base(repo), len(tree.Files), len(o.InScope), o.Parts, len(o.PartEdges), o.CheckStatus, o.CheckUnknown, o.Seconds["extract"], o.Seconds["check"])
	return nil
}

// checkOut is the whole-tree check of one contract, with ownership and the
// allowed relation as Marshal decides them, so a scorer never re-implements
// either.
type checkOut struct {
	Report   archconform.Report    `json:"report"`
	Edges    []archconform.Finding `json:"edges"`
	Seconds  float64               `json:"seconds"`
	Owners   map[string]string     `json:"owners"`
	Allowed  [][2]string           `json:"allowed"`
	Enforces bool                  `json:"enforces_dependencies"`
	Files    []string              `json:"files"`
	Compiled bool                  `json:"compiled"`
}

func readContract(file string) (projectcontext.Contract, error) {
	var c projectcontext.Contract
	raw, err := os.ReadFile(file)
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(raw, &c)
}

func check(repo, contractPath, commit string) error {
	c, err := readContract(contractPath)
	if err != nil {
		return err
	}
	ctx := context.Background()
	tree, err := commitTree(ctx, repo, commit)
	if err != nil {
		return err
	}
	out, err := checkContract(c, tree)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

// admitOut is what the exact ownership rules say about a contract before it
// is admitted.
type admitOut struct {
	Admitted     bool        `json:"admitted"`
	Problems     []string    `json:"problems"`
	Ties         []string    `json:"ties"`
	TiedParts    [][3]string `json:"tied_parts"`
	Unowned      []string    `json:"unowned"`
	MissingPaths []string    `json:"missing_paths"`
	Snapshot     string      `json:"snapshot"`
}

func admit(repo, contractPath, commit string) error {
	c, err := readContract(contractPath)
	if err != nil {
		return err
	}
	tree, err := commitTree(context.Background(), repo, commit)
	if err != nil {
		return err
	}
	out, err := admitContract(c, tree)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

func admitContract(c projectcontext.Contract, tree archconform.Tree) (admitOut, error) {
	snap, err := archconform.NewSnapshot(tree)
	if err != nil {
		return admitOut{}, err
	}
	a := archconform.Admit(c, snap)
	out := admitOut{Problems: a.Problems(), Ties: []string{}, TiedParts: [][3]string{}, Unowned: a.Unowned, MissingPaths: a.MissingPaths, Snapshot: snap.Digest()}
	for _, t := range a.Ties {
		out.Ties = append(out.Ties, t.String())
		out.TiedParts = append(out.TiedParts, [3]string{t.Path, t.First, t.Second})
	}
	out.Admitted = len(out.Problems) == 0
	return out, nil
}

func checkContract(c projectcontext.Contract, tree archconform.Tree) (checkOut, error) {
	t0 := time.Now()
	report, err := archconform.CheckTree(c, tree)
	if err != nil {
		return checkOut{}, err
	}
	out := checkOut{Report: report, Edges: report.Edges, Seconds: time.Since(t0).Seconds(), Owners: map[string]string{}, Files: tree.Files, Compiled: c.Compiled != nil}
	m := archconform.NewMap(c)
	scope := archconform.ScopeOf(c, tree.Files)
	for _, f := range tree.Files {
		if f != "" && scope.InScope(f) {
			out.Owners[f] = m.Owner(f)
		}
	}
	for _, a := range c.Components {
		if a.Removed {
			continue
		}
		for _, b := range c.Components {
			if !b.Removed && a.ID != b.ID && m.Allowed(a.ID, b.ID) {
				out.Allowed = append(out.Allowed, [2]string{a.ID, b.ID})
			}
		}
	}
	out.Enforces = m.EnforcesDependencies()
	return out, nil
}
