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
//	archbench submit <repo> <draft.json> <out.json> [commit]
//	                                                compile a draft as submit does: Marshal
//	                                                writes the dependencies; the result is
//	                                                checked and compared with the check's
//	                                                own view of the code
//	archbench sync <repo> <accepted.json> <out.json> [commit] [from:to ...]
//	                                                the next revision Marshal writes from the
//	                                                code, with no model; from:to allows a new use
//	archbench uses <repo> <contract.json> [commit]  every use of another part under the
//	                                                contract's grouping, with its import sites
//	archbench symbols <repo> <commit> <file>...     the declarations a symbol anchor
//	                                                (path#Symbol) can name, with their lines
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
	case cmd == "accuracy":
		err = runAccuracy(args)
	case cmd == "accuracy-evidence" && len(args) == 2:
		err = accuracyEvidence(args[0], args[1])
	case cmd == "accuracy-bootstrap" && len(args) == 1:
		err = accuracyBootstrap(args[0])
	case cmd == "accuracy-accept" && len(args) == 1:
		err = accuracyAccept(args[0])
	case cmd == "dump" && (len(args) == 2 || len(args) == 3):
		err = dump(args[0], args[1], optional(args, 2, "HEAD"))
	case cmd == "check" && (len(args) == 2 || len(args) == 3):
		err = check(args[0], args[1], optional(args, 2, "HEAD"))
	case cmd == "admit" && (len(args) == 2 || len(args) == 3):
		err = admit(args[0], args[1], optional(args, 2, "HEAD"))
	case cmd == "submit" && (len(args) == 3 || len(args) == 4):
		err = submit(args[0], args[1], args[2], optional(args, 3, "HEAD"))
	case cmd == "create" && (len(args) == 2 || len(args) == 3):
		err = create(args[0], args[1], optional(args, 2, "HEAD"))
	case cmd == "sync" && len(args) >= 3:
		err = syncCommand(args[0], args[1], args[2], args[3:])
	case cmd == "uses" && (len(args) == 2 || len(args) == 3):
		err = uses(args[0], args[1], optional(args, 2, "HEAD"))
	case cmd == "symbols" && len(args) >= 3:
		err = symbols(args[0], args[1], args[2:])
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
	fmt.Fprintln(os.Stderr, "usage: archbench accuracy <scratch> | dump <repo> <out.json> [commit] | check <repo> <contract.json> [commit] | admit <repo> <contract.json> [commit] | submit <repo> <draft.json> <out.json> [commit] | create <repo> <out.json> [commit] | sync <repo> <accepted.json> <out.json> [commit] [from:to ...] | uses <repo> <contract.json> [commit] | symbols <repo> <commit> <file>... | fixture <name> <dir> | fixtures")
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

// submitOut is what compiling a draft gave, and how the dependencies Marshal
// wrote compare with the uses the check itself reports for the same grouping
// when nothing is declared.
type submitOut struct {
	Admitted bool     `json:"admitted"`
	Problems []string `json:"problems"`
	// Typed is how many dependencies the draft typed.
	Typed        int      `json:"typed_dependencies"`
	Dependencies int      `json:"dependencies"`
	Added        int      `json:"added"`
	Dropped      int      `json:"dropped"`
	DroppedFirst []string `json:"dropped_first"`
	Planned      int      `json:"planned"`
	// Against the check: dependencies with no use behind them (unbacked)
	// and uses with no dependency (missing). Both are 0 by construction.
	TruePositive int     `json:"true_positive"`
	Unbacked     int     `json:"unbacked"`
	Missing      int     `json:"missing"`
	Precision    float64 `json:"precision"`
	Recall       float64 `json:"recall"`
	// Bytes is the compiled contract as JSON; Limit the submission cap.
	Bytes         int                `json:"bytes"`
	Limit         int                `json:"limit"`
	OverLimit     bool               `json:"over_limit"`
	Status        archconform.Status `json:"status"`
	Failures      map[string]int     `json:"failures"`
	UnknownCounts map[string]int     `json:"unknown_counts"`
	Snapshot      string             `json:"snapshot"`
	Seconds       float64            `json:"seconds"`
}

func submit(repo, draftPath, outPath, commit string) error {
	c, err := readContract(draftPath)
	if err != nil {
		return err
	}
	tree, err := commitTree(context.Background(), repo, commit)
	if err != nil {
		return err
	}
	out, compiled, err := submitContract(c, tree)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(compiled)
	if err != nil {
		return err
	}
	if err := os.WriteFile(outPath, raw, 0o644); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

func submitContract(c projectcontext.Contract, tree archconform.Tree) (submitOut, projectcontext.Contract, error) {
	started := time.Now()
	x, err := archconform.Extract(tree, archconform.ExtractOptions{Names: true})
	if err != nil {
		return submitOut{}, c, err
	}
	compilation, err := archconform.CompileExtraction(c, x)
	if err != nil {
		return submitOut{}, c, err
	}
	out := submitOut{Problems: compilation.Admission.Problems(), Dependencies: compilation.Dependencies, Added: len(compilation.Added), Dropped: len(compilation.Dropped), DroppedFirst: []string{},
		Planned: len(compilation.Planned), Bytes: compilation.Bytes, Limit: projectcontext.MaximumContractSubmissionBytes, Status: compilation.Report.Status,
		Failures: map[string]int{}, UnknownCounts: compilation.Report.UnknownCounts, Snapshot: x.Snapshot().Digest()}
	out.Admitted, out.OverLimit = len(out.Problems) == 0, out.Bytes > out.Limit
	for _, v := range c.Components {
		if !v.Removed {
			out.Typed += len(v.Dependencies)
		}
	}
	for _, p := range compilation.Dropped[:min(8, len(compilation.Dropped))] {
		out.DroppedFirst = append(out.DroppedFirst, p.String())
	}
	for _, f := range compilation.Report.Findings {
		out.Failures[f.Kind]++
	}
	score, err := scoreAgainstCheck(compilation.Contract, x)
	if err != nil {
		return out, compilation.Contract, err
	}
	out.TruePositive, out.Unbacked, out.Missing, out.Precision, out.Recall = score.TruePositive, score.Unbacked, score.Missing, score.Precision, score.Recall
	out.Seconds = time.Since(started).Seconds()
	return out, compilation.Contract, nil
}

// checkScore compares what a compiled contract declares with what the
// check finds when the same grouping declares nothing.
type checkScore struct {
	TruePositive, Unbacked, Missing int
	Precision, Recall               float64
}

func scoreAgainstCheck(compiled projectcontext.Contract, x *archconform.Extraction) (checkScore, error) {
	// The check's own view: the same grouping with nothing declared reports
	// every use as undeclared.
	bare := compiled
	bare.Components = append([]projectcontext.Component(nil), bare.Components...)
	for i := range bare.Components {
		bare.Components[i].Dependencies, bare.Components[i].PlannedDependencies = nil, nil
	}
	report, err := archconform.CheckExtraction(bare, x)
	if err != nil {
		return checkScore{}, err
	}
	seen := map[archconform.Pair]bool{}
	for _, f := range report.Edges {
		seen[archconform.Pair{From: f.Part, To: f.Uses}] = true
	}
	declared := map[archconform.Pair]bool{}
	for _, v := range compiled.Components {
		for _, d := range v.Dependencies {
			declared[archconform.Pair{From: v.ID, To: d}] = true
		}
	}
	out := checkScore{Precision: 1, Recall: 1}
	for p := range declared {
		if seen[p] {
			out.TruePositive++
		} else {
			out.Unbacked++
		}
	}
	for p := range seen {
		if !declared[p] {
			out.Missing++
		}
	}
	if n := out.TruePositive + out.Unbacked; n > 0 {
		out.Precision = float64(out.TruePositive) / float64(n)
	}
	if n := out.TruePositive + out.Missing; n > 0 {
		out.Recall = float64(out.TruePositive) / float64(n)
	}
	return out, nil
}

// createOut is what a structure-only draft of one tree measures.
type createOut struct {
	Parts        int      `json:"parts"`
	IDs          []string `json:"ids"`
	Opened       int      `json:"opened"`
	Bytes        int      `json:"bytes"`
	NamingBytes  int      `json:"naming_bytes"`
	Dependencies int      `json:"dependencies"`
	// Digest is the canonical digest of the compiled draft: the same tree
	// gives the same one every time.
	Digest string `json:"digest"`
	// Problems are what a submission of the draft would be refused for;
	// DoubleListed and Unowned are the files behind them.
	Problems     []string              `json:"problems"`
	DoubleListed int                   `json:"double_listed"`
	Unowned      int                   `json:"unowned"`
	Precision    float64               `json:"precision"`
	Recall       float64               `json:"recall"`
	Status       archconform.Status    `json:"status"`
	Failures     map[string]int        `json:"failures"`
	Grouping     *archconform.Grouping `json:"grouping"`
	Snapshot     string                `json:"snapshot"`
	Seconds      float64               `json:"seconds"`
}

// StructureBase is everything of a structure-only draft but its parts.
func StructureBase() projectcontext.Contract {
	return projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: projectcontext.ProjectBinding{CanonicalID: "archbench", StorageID: "archbench"},
		ID: "archbench", Revision: 1, Purpose: "Not described: the structure of the project as Marshal read it",
		Invariants: []string{"Every source file belongs to exactly one part"}, ReviewedInventoryDigest: strings.Repeat("0", 64)}
}

func create(repo, outPath, commit string) error {
	tree, err := commitTree(context.Background(), repo, commit)
	if err != nil {
		return err
	}
	out, compiled, err := createContract(tree)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(compiled)
	if err != nil {
		return err
	}
	if err := os.WriteFile(outPath, raw, 0o644); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

func createContract(tree archconform.Tree) (createOut, projectcontext.Contract, error) {
	started := time.Now()
	x, err := archconform.Extract(tree, archconform.ExtractOptions{Names: true})
	if err != nil {
		return createOut{}, projectcontext.Contract{}, err
	}
	draft, err := archconform.Skeleton(StructureBase(), x, archconform.SkeletonOptions{})
	if err != nil {
		return createOut{}, projectcontext.Contract{}, err
	}
	c := draft.Contract
	out := createOut{Parts: len(c.Components), IDs: []string{}, Opened: len(draft.Opened), Bytes: draft.Bytes, NamingBytes: draft.NamingBytes, Dependencies: draft.Dependencies,
		Problems: draft.Admission.Problems(), DoubleListed: len(draft.Admission.Ties), Unowned: len(draft.Admission.Unowned),
		Status: draft.Report.Status, Failures: map[string]int{}, Grouping: draft.Report.Grouping, Snapshot: x.Snapshot().Digest()}
	for _, v := range c.Components {
		out.IDs = append(out.IDs, v.ID)
	}
	for _, f := range draft.Report.Findings {
		out.Failures[f.Kind]++
	}
	if out.Digest, err = c.CanonicalDigest(); err != nil {
		return out, c, err
	}
	score, err := scoreAgainstCheck(c, x)
	if err != nil {
		return out, c, err
	}
	out.Precision, out.Recall = score.Precision, score.Recall
	out.Seconds = time.Since(started).Seconds()
	return out, c, nil
}

// syncOut is the revision Marshal writes from the code and how its
// dependencies compare with every use the code has.
type syncOut struct {
	Changed      bool                       `json:"changed"`
	Adopted      bool                       `json:"adopted"`
	Dropped      []archconform.Pair         `json:"dropped"`
	Built        []archconform.Pair         `json:"built"`
	NewUses      []archconform.PairSites    `json:"new_uses"`
	Allowed      []archconform.Pair         `json:"allowed"`
	Counts       []archconform.CountChange  `json:"counts"`
	Removed      []string                   `json:"removed"`
	DroppedPaths []string                   `json:"dropped_paths"`
	Proposed     []archconform.ProposedPart `json:"proposed"`
	NeedsReview  []string                   `json:"needs_review"`
	Problems     []string                   `json:"problems"`
	Status       archconform.Status         `json:"status"`
	Failures     map[string]int             `json:"failures"`
	Unknown      map[string]int             `json:"unknown"`
	Sync         int                        `json:"sync"`
	Dependencies int                        `json:"dependencies"`
	Uses         int                        `json:"uses"`
	Precision    float64                    `json:"precision"`
	Recall       float64                    `json:"recall"`
	Bytes        int                        `json:"bytes"`
	Reason       string                     `json:"reason"`
	Seconds      float64                    `json:"seconds"`
}

func syncCommand(repo, acceptedPath, outPath string, rest []string) error {
	accepted, err := readContract(acceptedPath)
	if err != nil {
		return err
	}
	commit := "HEAD"
	var opt archconform.SyncOptions
	for _, arg := range rest {
		if from, to, ok := strings.Cut(arg, ":"); ok {
			opt.Allow = append(opt.Allow, archconform.Pair{From: from, To: to})
		} else {
			commit = arg
		}
	}
	tree, err := commitTree(context.Background(), repo, commit)
	if err != nil {
		return err
	}
	out, revision, err := syncContract(accepted, tree, opt)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(revision)
	if err != nil {
		return err
	}
	if err := os.WriteFile(outPath, raw, 0o644); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

func syncContract(accepted projectcontext.Contract, tree archconform.Tree, opt archconform.SyncOptions) (syncOut, projectcontext.Contract, error) {
	started := time.Now()
	x, err := archconform.Extract(tree, archconform.ExtractOptions{Names: true})
	if err != nil {
		return syncOut{}, accepted, err
	}
	r, err := archconform.SyncExtraction(accepted, x, opt)
	if err != nil {
		return syncOut{}, accepted, err
	}
	out := syncOut{Changed: r.Changed, Adopted: r.Adopted, Dropped: r.Dropped, Built: r.Built, NewUses: r.NewUses, Allowed: r.Allowed, Counts: r.Counts, Removed: r.Removed,
		DroppedPaths: r.DroppedPaths, Proposed: r.Proposed, NeedsReview: r.NeedsReview, Problems: r.Admission.Problems(), Status: r.Report.Status, Failures: map[string]int{},
		Unknown: r.Report.UnknownCounts, Sync: len(r.Report.Sync), Bytes: r.Bytes, Reason: r.Contract.RevisionReason}
	for _, f := range r.Report.Findings {
		out.Failures[f.Kind]++
	}
	// The revision's dependencies against every use the code has.
	declared := map[archconform.Pair]bool{}
	for _, v := range r.Contract.Components {
		for _, d := range v.Dependencies {
			declared[archconform.Pair{From: v.ID, To: d}] = true
		}
	}
	observed := archconform.Uses(r.Contract, x)
	hit := 0
	for _, p := range observed {
		if declared[p] {
			hit++
		}
	}
	out.Dependencies, out.Uses = len(declared), len(observed)
	out.Precision, out.Recall = 1, 1
	if len(declared) > 0 {
		out.Precision = float64(hit) / float64(len(declared))
	}
	if len(observed) > 0 {
		out.Recall = float64(hit) / float64(len(observed))
	}
	out.Seconds = time.Since(started).Seconds()
	return out, r.Contract, nil
}

// uses prints every use of another part under a contract's grouping with
// the import sites behind it, as the check and the compile step read them.
func uses(repo, contractPath, commit string) error {
	c, err := readContract(contractPath)
	if err != nil {
		return err
	}
	tree, err := commitTree(context.Background(), repo, commit)
	if err != nil {
		return err
	}
	x, err := archconform.Extract(tree, archconform.ExtractOptions{})
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(archconform.UseSites(c, x))
}

// symbols prints, for each file, the declarations a symbol anchor can name
// and the line each is on. A file that is missing or in a language whose
// declarations are not read has null.
func symbols(repo, commit string, files []string) error {
	tree, err := commitTree(context.Background(), repo, commit)
	if err != nil {
		return err
	}
	texts, err := tree.Read(files)
	if err != nil {
		return err
	}
	out := map[string]map[string]int{}
	for _, f := range files {
		out[f] = nil
		if text, ok := texts[f]; ok {
			if decls, known := archconform.Symbols(f, text); known {
				out[f] = decls
			}
		}
	}
	return json.NewEncoder(os.Stdout).Encode(out)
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
