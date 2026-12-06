package archconform

import (
	"fmt"
	"go/parser"
	"go/token"
	"path"
	"strconv"
	"strings"
)

// Reasons an import site is undecided. Each is reported per site, with the
// file and the line, and keeps the status at PARTIAL.
const (
	// ReasonMissingTarget: the import names the project's own code, but no
	// file of the tree is at that place (a generated file, a typo, a file
	// that was moved). It is never charged to a part above it.
	ReasonMissingTarget = "missing_target"
	// ReasonUnresolvedAlias: a specifier that a path alias or a top-level
	// directory of the tree could supply, not resolved.
	ReasonUnresolvedAlias = "unresolved_alias"
	// ReasonPossiblyInternal: a Python name that sits under some source root
	// of the tree, but not under one this file resolves from.
	ReasonPossiblyInternal = "py_possibly_internal"
	// ReasonWorkspaceUnbuilt: a workspace package whose entry file is a
	// build output that is not in the tree.
	ReasonWorkspaceUnbuilt = "workspace_entry_unbuilt"
	// ReasonDynamicImport: an import whose name is computed at run time.
	ReasonDynamicImport = "dynamic_import"
	// ReasonModuleMismatch: the local replacement directory has no go.mod.
	ReasonModuleMismatch = "go_module_mismatch"
	// ReasonPythonImportPath: the runtime search path or its order is unknown.
	ReasonPythonImportPath = "py_import_path"
	// ReasonPythonNamespace: the module is a namespace without a source file.
	ReasonPythonNamespace = "py_namespace_target"
	// ReasonPythonPackageAttribute: the package can provide the name itself,
	// in which case importing it does not load the same-named submodule.
	ReasonPythonPackageAttribute = "py_package_attribute"
	// These reasons distinguish a module graph that cannot be read, one
	// that has no selection for a repository module, and competing targets.
	ReasonGoModuleUnavailable = "go_module_unavailable"
	ReasonGoModuleUnselected  = "go_module_unselected"
	ReasonGoModuleAmbiguous   = "go_module_ambiguous"
	ReasonGoBuildUndecided    = "go_build_undecided"
)

// namesByteLimit is the largest file whose imported names are read. They
// are text for a connection's description only, and reading them parses
// the whole file.
const namesByteLimit = 512 << 10

// Import is one import site of a source file, resolved against the
// snapshot. Exactly one of Target, Package, Unknown and External says what
// the site is.
type Import struct {
	Line int    `json:"line,omitempty"`
	Spec string `json:"spec"`
	// Target is the repository file the import names. It always exists in
	// the snapshot.
	Target string `json:"target,omitempty"`
	// Package is a directory whose source files the import names together:
	// a Go package, or a Python namespace package.
	Package string `json:"package,omitempty"`
	// Unknown is the reason the site could not be decided.
	Unknown string `json:"unknown,omitempty"`
	// External marks an import of code outside the repository.
	External bool `json:"external,omitempty"`
	// Asset marks a target that is not source code (a stylesheet, an image,
	// a JSON file): it is recorded and never charged as a dependency.
	Asset bool `json:"asset,omitempty"`
	// Names are the imported names, when the statement lists them.
	Names []string `json:"names,omitempty"`
	// Constraint is the build constraint the importing file carries, for an
	// edge that exists only in some builds.
	Constraint string `json:"constraint,omitempty"`
	// A Go package can have known build-compatible targets alongside
	// unread or undecidable ones. Preserve the proven files and count
	// the undecided part of the import separately.
	goTargets      []string
	goBuildUnknown bool
	goAlias        string
}

// FileFacts is what Marshal extracted from one source file.
type FileFacts struct {
	Language string `json:"language"`
	// Read is false when the file's text could not be read; Problem then
	// says why.
	Read    bool     `json:"read"`
	Problem *Finding `json:"problem,omitempty"`
	Imports []Import `json:"imports"`
	// Note is a remark that does not hold the status, such as a file the
	// language's own toolchain ignores.
	Note string `json:"note,omitempty"`

	goBuild       goFileBuild
	goPackageName string
	goSelectors   map[string][]string
}

// Extraction is every checkable fact of one snapshot: for each in-scope
// source file, its import sites resolved against the tree. The check, the
// compile step, the structure-only draft and a generated revision all read
// the same Extraction.
type Extraction struct {
	snap *Snapshot
	// Files holds the facts of every in-scope source file in a language
	// Marshal reads.
	Files map[string]*FileFacts
}

// Snapshot is the snapshot the facts were extracted from.
func (x *Extraction) Snapshot() *Snapshot { return x.snap }

// ExtractOptions tune an extraction.
type ExtractOptions struct {
	// Names also reads the imported names of every site (for the text of an
	// import connection). The edges are the same with and without it.
	Names bool
}

// Extract takes a snapshot of the tree and reads every in-scope source file
// of it. Nothing is cached between calls: resolution always runs over the
// whole tree.
func Extract(t Tree, opt ExtractOptions) (*Extraction, error) {
	snap, err := NewSnapshot(t)
	if err != nil {
		return nil, err
	}
	return snap.Extract(opt)
}

// Extract reads every in-scope source file of the snapshot.
func (s *Snapshot) Extract(opt ExtractOptions) (*Extraction, error) {
	x := &Extraction{snap: s, Files: map[string]*FileFacts{}}
	var queue []string
	for _, f := range s.sources {
		if _, adapter := Language(f); adapter {
			queue = append(queue, f)
		}
	}
	if len(queue) > 0 && s.read == nil {
		return nil, errNoReader
	}
	if err := s.readSourceFacts(queue, opt, x.Files); err != nil {
		return nil, err
	}
	return x, nil
}

func (s *Snapshot) readSourceFacts(paths []string, opt ExtractOptions, facts map[string]*FileFacts) error {
	if err := s.readSourceChunks(paths, opt, facts); err != nil {
		return err
	}
	return s.resolveGoBuilds(facts)
}

func (s *Snapshot) readSourceChunks(paths []string, opt ExtractOptions, facts map[string]*FileFacts) error {
	readable := make([]string, 0, len(paths))
	for _, f := range paths {
		if goIgnoredBasename(f) {
			one := s.extractFile(f, "", opt)
			facts[f] = &one
			continue
		}
		readable = append(readable, f)
	}
	return s.visitSources(readable, func(f, text, unread string) {
		if unread != "" {
			facts[f] = unreadFacts(f, unread)
			return
		}
		one := s.extractFile(f, text, opt)
		facts[f] = &one
	})
}

func (s *Snapshot) visitSources(paths []string, visit func(path, text, unread string)) error {
	for start := 0; start < len(paths); start += ReadChunk {
		if err := s.visitSourceChunk(paths[start:min(start+ReadChunk, len(paths))], visit); err != nil {
			return err
		}
	}
	return nil
}

// visitSourceChunk visits each path in order, following links to regular files
// in this tree and reporting unread paths in place.
func (s *Snapshot) visitSourceChunk(paths []string, visit func(path, text, unread string)) error {
	var links []string
	for _, f := range paths {
		if s.modes[f] == modeSymlink {
			links = append(links, f)
		}
	}
	var linkTexts map[string]string
	if len(links) > 0 {
		var err error
		linkTexts, err = s.read(links)
		if err != nil {
			return err
		}
	}
	visitUnread := func(f string) {
		why := "too large or not a regular file"
		switch s.modes[f] {
		case modeSubmodule:
			why = "submodule"
		case modeSymlink:
			why = "a symbolic link whose target is not a file of this tree"
		}
		visit(f, "", why)
	}
	ask := make([]string, 0, len(paths))
	positions := make(map[string]int, len(paths))
	next := 0
	flush := func(end int) error {
		if err := s.readImports(ask, func(f, text, unread string) {
			at := positions[f]
			for ; next < at; next++ {
				visitUnread(paths[next])
			}
			visit(paths[at], text, unread)
			next = at + 1
		}); err != nil {
			return err
		}
		for ; next < end; next++ {
			visitUnread(paths[next])
		}
		ask = ask[:0]
		clear(positions)
		return nil
	}
	for i, f := range paths {
		target := f
		switch s.modes[f] {
		case modeSubmodule:
			continue
		case modeSymlink:
			target = s.linkTarget(f, linkTexts[f])
			if target == "" {
				continue
			}
		}
		// Keep targets unique within a read so omitted files and repeated link
		// targets can still be matched to their original paths in order.
		if _, exists := positions[target]; exists {
			if err := flush(i); err != nil {
				return err
			}
		}
		positions[target] = i
		ask = append(ask, target)
	}
	return flush(len(paths))
}

func unreadFacts(f, why string) *FileFacts {
	language, _ := Language(f)
	return &FileFacts{Language: language, Imports: []Import{}, Problem: &Finding{Kind: KindUnread, File: f, Reason: why}}
}

// ExtractFile reads the import sites of one file's text and resolves them
// against the snapshot.
func (s *Snapshot) ExtractFile(file, text string, opt ExtractOptions) FileFacts {
	facts := s.extractFile(file, text, opt)
	if facts.Language == "Go" {
		// On a target read error the resolver still marks each affected
		// site undecided. This single-file entry point returns facts only.
		_ = s.resolveGoBuilds(map[string]*FileFacts{clean(file): &facts})
	}
	return facts
}

func (s *Snapshot) extractFile(file, text string, opt ExtractOptions) FileFacts {
	file = clean(file)
	language, _ := Language(file)
	facts := FileFacts{Language: language, Read: true, Imports: []Import{}}
	switch ext := strings.ToLower(path.Ext(file)); ext {
	case ".go":
		s.goFacts(file, text, opt, &facts)
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".vue", ".svelte":
		s.jsFacts(file, ext, text, opt, &facts)
	case ".py":
		s.pyFacts(file, text, &facts)
	}
	return facts
}

// ---------------------------------------------------------------- Go

const goIgnoredNote = "ignored by the Go toolchain, not parsed"

func goIgnoredBasename(file string) bool {
	name := path.Base(file)
	return (strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".")) && strings.EqualFold(path.Ext(name), ".go")
}

func (s *Snapshot) goFacts(file, text string, opt ExtractOptions, facts *FileFacts) {
	if goIgnoredBasename(file) {
		facts.Read = false
		facts.Note = goIgnoredNote
		return
	}
	constraint, constraintErr := goConstraint(file, text)
	if constraintErr != nil {
		facts.Problem = &Finding{Kind: KindUnparsed, File: file, Reason: constraintErr.Error()}
		return
	}
	facts.goBuild = goFileBuild{constraint: constraint, known: true}
	own, ok := s.moduleOf(file)
	if !ok {
		facts.Problem = &Finding{Kind: KindNoGoModule, File: file}
		return
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, text, parser.ImportsOnly|parser.SkipObjectResolution)
	if err != nil {
		if note := goToolIgnored(file); note != "" {
			// The go command never builds this file, so its syntax error
			// is not the project's: it is listed and does not hold the
			// status.
			facts.Note = note
			return
		}
		facts.Problem = &Finding{Kind: KindUnparsed, File: file, Reason: "the Go import section does not parse"}
	}
	if f == nil {
		return
	}
	if f.Name != nil {
		facts.goPackageName = strings.Clone(f.Name.Name)
	}
	if mod := s.modules.mods[own]; facts.Problem == nil && mod != nil && mod.file.Module == nil {
		facts.Problem = &Finding{Kind: KindNoGoModule, File: file, Reason: path.Join(own, "go.mod") + " has no module directive"}
	}
	readNames := opt.Names && len(text) <= namesByteLimit && len(f.Imports) > 0
	if readNames {
		facts.goSelectors = goSelectors(file, text)
	}
	modules := s.goModuleSet(own)
	for _, spec := range f.Imports {
		p, unquoteErr := strconv.Unquote(spec.Path.Value)
		if unquoteErr != nil {
			continue
		}
		site := Import{Line: fset.Position(spec.Pos()).Line, Spec: p, Constraint: constraint}
		dir, reason := s.goPackage(modules, p)
		switch {
		case reason != "":
			site.Unknown = reason
		case dir == "":
			site.External = true
		default:
			site.Package = dir
			if readNames && spec.Name != nil {
				site.goAlias = spec.Name.Name
			}
		}
		facts.Imports = append(facts.Imports, site)
	}
}

// goToolIgnored says why the go command ignores a file, or "": it lies
// under a testdata directory or a directory whose name starts with "_" or
// ".".
func goToolIgnored(file string) string {
	dirs := strings.Split(file, "/")
	for _, d := range dirs[:len(dirs)-1] {
		if d == "testdata" || strings.HasPrefix(d, "_") || strings.HasPrefix(d, ".") {
			return goIgnoredNote
		}
	}
	return ""
}

// ---------------------------------------------------------------- JS/TS

func lineAt(text string, offset int, at *int, line *int) int {
	// Offsets only grow, so the line count continues from the last one.
	if offset < *at {
		*at, *line = 0, 1
	}
	*line += strings.Count(text[*at:offset], "\n")
	*at = offset
	return *line
}

func (s *Snapshot) jsFacts(file, ext, text string, opt ExtractOptions, facts *FileFacts) {
	masked, ok, guessed := jsMask(ext, text)
	if !ok {
		facts.Problem = &Finding{Kind: KindUnparsed, File: file, Reason: "a JavaScript literal or comment never ends"}
	} else if hidden := hiddenJSImport(text, masked, guessed); hidden != "" {
		facts.Problem = &Finding{Kind: KindUnparsed, File: file, Reason: fmt.Sprintf("the import %q may be hidden by text read as a regular expression or a string", hidden)}
	}
	dir := path.Dir(file)
	jsScanSites(file, text, masked, func(site Import, mode jsSiteMode, clause string) {
		if opt.Names && clause != "" {
			site.Names = jsClauseNames(clause)
		}
		if site.Unknown == "" {
			s.jsResolve(file, dir, &site, mode)
		}
		facts.Imports = append(facts.Imports, site)
	})
}

// jsClauseNames reads the names an import or export clause lists:
// "import a, { b, c as d } from" gives a, b, c.
func jsClauseNames(clause string) []string {
	clause = strings.TrimSpace(clause)
	for _, prefix := range []string{"import", "export"} {
		clause = strings.TrimSpace(strings.TrimPrefix(clause, prefix))
	}
	clause = strings.TrimSpace(strings.TrimPrefix(clause, "type "))
	if i := strings.LastIndex(clause, "from"); i >= 0 {
		clause = clause[:i]
	}
	var names []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		name = strings.TrimSpace(strings.TrimPrefix(name, "type "))
		if i := strings.Index(name, " as "); i >= 0 {
			name = strings.TrimSpace(name[:i])
		}
		if name != "" && name != "*" && pyIdent.MatchString(strings.ReplaceAll(name, "$", "_")) {
			names = append(names, strings.Clone(name))
		}
	}
	if open := strings.IndexByte(clause, '{'); open >= 0 {
		if end := strings.IndexByte(clause[open:], '}'); end >= 0 {
			for _, name := range strings.Split(clause[open+1:open+end], ",") {
				add(name)
			}
		}
		clause = clause[:open]
	}
	for _, name := range strings.Split(clause, ",") {
		if !strings.Contains(name, "*") {
			add(name)
		}
	}
	return names
}

// ---------------------------------------------------------------- Python

func (s *Snapshot) pyFacts(file, text string, facts *FileFacts) {
	text, problem := pySourceText(file, text)
	if problem != nil {
		facts.Problem = problem
		return
	}
	tokens, statements, why := pyParseImports(text)
	if why != "" {
		facts.Problem = &Finding{Kind: KindUnparsed, File: file, Reason: why}
		return
	}
	var changes []pyPathChange
	if pyHasPathCalls(text) {
		changes = s.pyScanLiteralPaths(file, text, tokens, statements, false)
	}
	for _, stmt := range statements {
		if stmt.from {
			names, star := stmt.imported()
			s.pyFromSites(file, strings.Repeat(".", stmt.level), stmt.module, names, star, changes, stmt.line, facts)
			continue
		}
		for _, name := range stmt.names {
			facts.Imports = append(facts.Imports, s.pyAbsolute(file, name.name, changes, stmt.line).site(stmt.line, name.name))
		}
	}
	var calls FileFacts
	s.pyDynamicSites(file, text, tokens, statements, changes, &calls)
	if len(calls.Imports) == 0 {
		return
	}
	statics, dynamic := facts.Imports, calls.Imports
	merged := make([]Import, 0, len(statics)+len(dynamic))
	for len(statics) > 0 && len(dynamic) > 0 {
		if statics[0].Line <= dynamic[0].Line {
			merged = append(merged, statics[0])
			statics = statics[1:]
		} else {
			merged = append(merged, dynamic[0])
			dynamic = dynamic[1:]
		}
	}
	facts.Imports = append(append(merged, statics...), dynamic...)
}
