package archconform

import (
	"go/parser"
	"go/token"
	"path"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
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
	// ReasonModuleMismatch: a Go import that a replace directive points at
	// a directory whose go.mod declares another module path, or that has
	// no go.mod. The go command refuses that build, so the import names
	// nothing.
	ReasonModuleMismatch = "go_module_mismatch"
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
	for _, chunk := range s.chunks(queue) {
		texts, err := s.readSources(chunk)
		if err != nil {
			return nil, err
		}
		// Each file is read on its own against the same snapshot, so the
		// files of a chunk are extracted side by side; the result does not
		// depend on the order.
		facts := make([]FileFacts, len(chunk))
		var wg sync.WaitGroup
		workers := min(runtime.GOMAXPROCS(0), 8, len(chunk))
		next := make(chan int)
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range next {
					facts[i] = s.fileFacts(chunk[i], texts, opt)
				}
			}()
		}
		for i := range chunk {
			next <- i
		}
		close(next)
		wg.Wait()
		for i, f := range chunk {
			x.Files[f] = &facts[i]
		}
	}
	return x, nil
}

// readSources reads source files, following a symbolic link whose target is
// a regular file of the tree.
func (s *Snapshot) readSources(paths []string) (map[string]string, error) {
	var ask []string
	seen := map[string]bool{}
	for _, f := range paths {
		if s.modes[f] == modeSubmodule {
			continue
		}
		if !seen[f] {
			seen[f] = true
			ask = append(ask, f)
		}
	}
	texts, err := s.read(ask)
	if err != nil {
		return nil, err
	}
	// A symbolic link's blob is its target path: read the file it names.
	var follow []string
	link := map[string]string{}
	for _, f := range paths {
		if s.modes[f] != modeSymlink {
			continue
		}
		text, ok := texts[f]
		delete(texts, f)
		if !ok {
			continue
		}
		target := strings.TrimSpace(text)
		if target == "" || path.IsAbs(target) {
			continue
		}
		resolved := path.Join(path.Dir(f), target)
		if resolved == ".." || strings.HasPrefix(resolved, "../") || !s.isFile[resolved] || s.modes[resolved] != "" {
			continue
		}
		link[f] = resolved
		follow = append(follow, resolved)
	}
	if len(follow) > 0 {
		more, err := s.read(follow)
		if err != nil {
			return nil, err
		}
		for f, target := range link {
			if text, ok := more[target]; ok {
				texts[f] = text
			}
		}
	}
	return texts, nil
}

// unreadReason says why a file's text is missing from a read.
func (s *Snapshot) unreadReason(f string) string {
	switch s.modes[f] {
	case modeSubmodule:
		return "submodule"
	case modeSymlink:
		return "a symbolic link whose target is not a file of this tree"
	}
	if s.unread != nil {
		if why := s.unread(f); why != "" {
			return why
		}
	}
	return "too large or not a regular file"
}

func (s *Snapshot) fileFacts(f string, texts map[string]string, opt ExtractOptions) FileFacts {
	language, _ := Language(f)
	text, ok := texts[f]
	if !ok {
		return FileFacts{Language: language, Imports: []Import{}, Problem: &Finding{Kind: KindUnread, File: f, Reason: s.unreadReason(f)}}
	}
	facts := s.ExtractFile(f, text, opt)
	return facts
}

// ExtractFile reads the import sites of one file's text and resolves them
// against the snapshot.
func (s *Snapshot) ExtractFile(file, text string, opt ExtractOptions) FileFacts {
	file = clean(file)
	language, _ := Language(file)
	facts := FileFacts{Language: language, Read: true, Imports: []Import{}}
	switch ext := strings.ToLower(path.Ext(file)); ext {
	case ".go":
		s.goFacts(file, text, opt, &facts)
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".vue", ".svelte":
		s.jsFacts(file, ext, text, opt, &facts)
	case ".py":
		s.pyFacts(file, text, opt, &facts)
	}
	return facts
}

// ---------------------------------------------------------------- Go

func (s *Snapshot) goFacts(file, text string, opt ExtractOptions, facts *FileFacts) {
	if _, ok := s.moduleOf(file); !ok {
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
	constraint := goConstraint(file, text)
	var names map[string][]string
	if opt.Names && len(text) <= namesByteLimit {
		names = goUsedNames(file, text)
	}
	for _, spec := range f.Imports {
		p, unquoteErr := strconv.Unquote(spec.Path.Value)
		if unquoteErr != nil {
			continue
		}
		site := Import{Line: fset.Position(spec.Pos()).Line, Spec: p, Constraint: constraint}
		dir, local, mismatch := s.goPackage(file, p)
		switch {
		case mismatch:
			site.Unknown = ReasonModuleMismatch
		case !local:
			site.External = true
		case len(s.goDirs[dir]) == 0:
			site.Unknown = ReasonMissingTarget
		default:
			site.Package = dir
			site.Names = names[p]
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
			return "ignored by the Go toolchain, not parsed"
		}
	}
	return ""
}

// ---------------------------------------------------------------- JS/TS

var jsSourceExts = []string{".ts", ".tsx", ".d.ts", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts", ".vue", ".svelte", ".json"}

// jsTwin lists the source files a compiled-output specifier may name: the
// TypeScript module system writes "./x.js" for the file x.ts.
func jsTwin(p string) []string {
	switch {
	case strings.HasSuffix(p, ".js"):
		stem := strings.TrimSuffix(p, ".js")
		return []string{stem + ".ts", stem + ".tsx", stem + ".d.ts"}
	case strings.HasSuffix(p, ".jsx"):
		return []string{strings.TrimSuffix(p, ".jsx") + ".tsx"}
	case strings.HasSuffix(p, ".mjs"):
		stem := strings.TrimSuffix(p, ".mjs")
		return []string{stem + ".mts", stem + ".d.mts"}
	case strings.HasSuffix(p, ".cjs"):
		stem := strings.TrimSuffix(p, ".cjs")
		return []string{stem + ".cts", stem + ".d.cts"}
	}
	return nil
}

// jsFile resolves a path a JavaScript or TypeScript import names to a file
// of the tree, in this order: the exact file; the TypeScript source of a
// compiled-output name; the path with a source extension added (a file wins
// over a directory of the same stem); the index file of a directory.
func (s *Snapshot) jsFile(p string) (string, bool) {
	p = clean(p)
	if p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	if s.isFile[p] {
		return p, true
	}
	for _, twin := range jsTwin(p) {
		if s.isFile[twin] {
			return twin, true
		}
	}
	if p != "." {
		for _, ext := range jsSourceExts {
			if s.isFile[p+ext] {
				return p + ext, true
			}
		}
	}
	if s.isDir[p] {
		if target, ok := s.jsDirectory(p); ok {
			return target, true
		}
	}
	return "", false
}

// jsIndexFile is the index file of a directory, if the tree has one.
func (s *Snapshot) jsIndexFile(dir string) (string, bool) {
	for _, ext := range jsSourceExts[:len(jsSourceExts)-1] {
		candidate := "index" + ext
		if dir != "." {
			candidate = dir + "/index" + ext
		}
		if s.isFile[candidate] {
			return candidate, true
		}
	}
	return "", false
}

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
	masked, ok := "", true
	if ext == ".vue" || ext == ".svelte" {
		masked, ok = maskScripts(text)
	} else {
		masked, ok = maskJS(text)
	}
	if !ok {
		facts.Problem = &Finding{Kind: KindUnparsed, File: file, Reason: "a comment or template literal never ends"}
	}
	dir := path.Dir(file)
	at, line := 0, 1
	for _, m := range jsImport.FindAllStringSubmatchIndex(masked, -1) {
		group := 0
		for g := 1; g <= 4; g++ {
			if m[2*g] >= 0 {
				group = g
			}
		}
		if group == 0 {
			continue
		}
		spec := text[m[2*group]:m[2*group+1]]
		site := Import{Line: lineAt(text, m[2*group], &at, &line), Spec: spec}
		if opt.Names && group == 1 {
			site.Names = jsClauseNames(masked[m[0]:m[2*group]])
		}
		s.jsResolve(file, dir, &site)
		facts.Imports = append(facts.Imports, site)
	}
	s.jsExtraSites(file, text, masked, facts)
	sort.SliceStable(facts.Imports, func(i, j int) bool { return facts.Imports[i].Line < facts.Imports[j].Line })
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
			names = append(names, name)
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

func (s *Snapshot) pyFacts(file, text string, opt ExtractOptions, facts *FileFacts) {
	masked, ok := maskPython(text)
	if !ok {
		facts.Problem = &Finding{Kind: KindUnparsed, File: file, Reason: "a triple-quoted string never ends"}
	}
	if why := pyUnbalanced(masked); ok && why != "" {
		// Brackets or strings that never close: no statement of the file
		// can be trusted, so it gives no edge.
		facts.Problem = &Finding{Kind: KindUnparsed, File: file, Reason: why}
		return
	}
	masked = pyJoinLines(masked)
	dir := path.Dir(file)
	at, line := 0, 1
	for _, m := range pyFrom.FindAllStringSubmatchIndex(masked, -1) {
		dots, name := group(masked, m, 1), group(masked, m, 2)
		start := m[0]
		if m[4] >= 0 {
			start = m[4]
		} else if m[2] >= 0 {
			start = m[2]
		}
		ln := lineAt(masked, start, &at, &line)
		var imported []string
		star := false
		for _, n := range strings.Split(strings.Trim(strings.TrimSpace(group(masked, m, 3)), "()"), ",") {
			n = strings.TrimSpace(n)
			if i := strings.IndexAny(n, " \t\n"); i >= 0 {
				n = n[:i] // "a as b"
			}
			switch {
			case n == "*":
				star = true
			case pyIdent.MatchString(n):
				imported = append(imported, n)
			}
		}
		s.pyFromSites(file, dir, dots, name, imported, star, ln, facts)
	}
	at, line = 0, 1
	for _, m := range pyImport.FindAllStringSubmatchIndex(masked, -1) {
		ln := lineAt(masked, m[2], &at, &line)
		for _, name := range strings.Split(group(masked, m, 1), ",") {
			name = strings.TrimSpace(name)
			if i := strings.IndexAny(name, " \t"); i >= 0 {
				name = name[:i] // "a.b as c"
			}
			if pyName.MatchString(name) {
				site := Import{Line: ln, Spec: name}
				s.pyResolveAbsolute(file, name, &site)
				facts.Imports = append(facts.Imports, site)
			}
		}
	}
	s.pyDynamicSites(file, text, masked, facts)
	sort.SliceStable(facts.Imports, func(i, j int) bool { return facts.Imports[i].Line < facts.Imports[j].Line })
}

func group(text string, m []int, g int) string {
	if m[2*g] < 0 {
		return ""
	}
	return text[m[2*g]:m[2*g+1]]
}

// pyModule finds the file of a Python module path below a root directory:
// the module file, then the package's __init__.py. A directory without
// __init__.py is a namespace package and has no file of its own.
func (s *Snapshot) pyModule(p string) (target string, namespace bool, found bool) {
	p = clean(p)
	if p == ".." || strings.HasPrefix(p, "../") {
		return "", false, false
	}
	if p != "." && s.isFile[p+".py"] {
		return p + ".py", false, true
	}
	init := "__init__.py"
	if p != "." {
		init = p + "/__init__.py"
	}
	if s.isFile[init] {
		return init, false, true
	}
	if p != "." && s.isDir[p] {
		return "", true, true
	}
	return "", false, false
}

// pyFromSites records the sites of "from <dots><name> import a, b". Each
// imported name that is a submodule is its own site; the others are
// attributes of the module itself.
func (s *Snapshot) pyFromSites(file, dir, dots, name string, imported []string, star bool, line int, facts *FileFacts) {
	spec := dots + name
	bases := s.pyBases(file, dots, name)
	if len(bases) == 0 {
		// A relative import that climbs above the repository root.
		facts.Imports = append(facts.Imports, Import{Line: line, Spec: spec, Unknown: ReasonMissingTarget})
		return
	}
	// The first base under which the module (or one imported submodule)
	// exists is the one Python would use.
	for _, base := range bases {
		target, namespace, found := s.pyModule(base)
		if !found {
			continue
		}
		var attributes []string
		for _, n := range imported {
			sub, subNamespace, ok := s.pyModule(path.Join(base, n))
			if !ok {
				attributes = append(attributes, n)
				continue
			}
			site := Import{Line: line, Spec: strings.TrimSuffix(spec, ".") + "." + n}
			if dots != "" && name == "" {
				site.Spec = dots + n
			}
			if subNamespace {
				site.Package = path.Join(base, n)
			} else {
				site.Target = sub
			}
			facts.Imports = append(facts.Imports, site)
		}
		if len(attributes) > 0 || star || len(imported) == 0 {
			site := Import{Line: line, Spec: spec, Names: attributes}
			switch {
			case namespace:
				site.Package = clean(base)
			default:
				site.Target = target
			}
			if !namespace || len(s.pyDirs[clean(base)]) > 0 {
				facts.Imports = append(facts.Imports, site)
			}
		}
		return
	}
	site := Import{Line: line, Spec: spec}
	if dots != "" {
		site.Unknown = ReasonMissingTarget
	} else {
		s.pyUnresolved(file, name, &site)
	}
	facts.Imports = append(facts.Imports, site)
}

// pyResolveAbsolute resolves "import a.b.c" to the module a.b.c.
func (s *Snapshot) pyResolveAbsolute(file, name string, site *Import) {
	for _, base := range s.pyBases(file, "", name) {
		target, namespace, found := s.pyModule(base)
		if !found {
			continue
		}
		if namespace {
			site.Package = clean(base)
		} else {
			site.Target = target
		}
		return
	}
	s.pyUnresolved(file, name, site)
}
