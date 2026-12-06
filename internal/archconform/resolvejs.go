package archconform

import (
	"path"
	"regexp"
	"strings"
)

// jsIndex is what the tree says about how JavaScript and TypeScript name
// the project's own code beyond relative paths.
type jsIndex struct {
	// aliases are the path alias keys of a root tsconfig.json or
	// jsconfig.json.
	aliases []string
	// roots are the tree's top-level directory names.
	roots map[string]bool
	// configByDir maps a directory to its tsconfig.json or jsconfig.json.
	configByDir map[string]string
	// configs are the effective configs by file.
	configs map[string]*jsConfig
	// projectByFile records which config includes a source file.
	projectByFile map[string]*jsConfig
	// packages are the package.json files by directory.
	packages map[string]*jsPackageJSON
	// workspace maps a workspace package name to its directory.
	workspace map[string]string
	// workspaceDirs are the directories admitted by the package manager.
	workspaceDirs       map[string]bool
	pnpm                bool
	pnpmLinks           bool
	workspaceIncomplete bool
	pnpmHasLock         bool
	pnpmImporters       map[string]pnpmImporter
}

func (s *Snapshot) readJSIndex() error {
	s.js = &jsIndex{roots: map[string]bool{}}
	var configs []string
	for _, f := range s.files {
		if !s.scope.Holds(f) {
			continue
		}
		if i := strings.IndexByte(f, '/'); i > 0 {
			s.js.roots[f[:i]] = true
		}
		if f == "tsconfig.json" || f == "jsconfig.json" {
			configs = append(configs, f)
		}
	}
	if err := s.readJSConfigs(); err != nil {
		return err
	}
	if err := s.readJSWorkspaces(); err != nil {
		return err
	}
	if len(configs) == 0 || s.read == nil {
		return nil
	}
	texts, err := s.read(configs)
	if err != nil {
		return err
	}
	for _, f := range configs {
		s.js.aliases = append(s.js.aliases, pathAliases(texts[f])...)
	}
	return nil
}

// jsSiteMode distinguishes emitted static imports from explicit calls.
type jsSiteMode uint8

const (
	ReasonJSConfigUnavailable   = "js_project_config_unavailable"
	ReasonJSPackageMetadata     = "package_metadata_unavailable"
	ReasonJSPackageUnavailable  = "js_package_unavailable"
	ReasonJSNonRepositoryTarget = "js_non_repository_target"
)

const (
	jsStatic jsSiteMode = iota
	jsImportCall
	jsRequireCall
)

type jsRequest struct {
	config         *jsConfig
	kind           string
	typed, require bool
}

func (s *Snapshot) jsRequest(file string, mode jsSiteMode) jsRequest {
	config := s.js.projectByFile[file]
	r := jsRequest{config: config, kind: config.kind(), typed: config != nil}
	switch path.Ext(file) {
	case ".ts", ".tsx", ".mts", ".cts", ".vue", ".svelte":
		r.typed = true
	}
	if !r.typed {
		r.kind = "node"
	}
	switch {
	case mode == jsRequireCall:
		r.require = true
	case mode == jsImportCall || r.kind == "node" || r.kind == "bundler":
	case r.kind == "node16":
		switch path.Ext(file) {
		case ".mjs", ".mts":
		case ".cjs", ".cts":
			r.require = true
		default:
			_, pj := s.jsPackageScope(path.Dir(file))
			r.require = pj == nil || pj.Type != "module"
		}
	default:
		r.require = r.kind == "node10"
	}
	return r
}

func (r jsRequest) exact() bool {
	return !r.require && (r.kind == "node" || r.kind == "node16")
}

func (r jsRequest) mappedPackages() bool {
	return r.kind == "node" || r.kind == "node16" || r.kind == "bundler"
}

func (r jsRequest) packageExports() bool {
	return r.mappedPackages() && (r.config == nil || r.config.resolveExports == nil || *r.config.resolveExports)
}

func (r jsRequest) condition(key string) bool {
	switch key {
	case "default":
		return true
	case "node":
		return r.kind != "bundler"
	case "types":
		return r.typed
	case "require":
		return r.require
	case "import":
		return !r.require
	}
	return r.config != nil && contains(r.config.customConditions, key)
}

func jsSetTarget(site *Import, target, reason string) {
	if target == "" {
		site.Unknown = reason
		return
	}
	site.Target = target
	language, _ := Language(target)
	site.Asset = language == ""
}

// jsResolve decides what one JavaScript or TypeScript specifier names.
func (s *Snapshot) jsResolve(file, dir string, site *Import, mode jsSiteMode) {
	spec := site.Spec
	r := s.jsRequest(file, mode)
	if c := r.config; c != nil && (c.incomplete || c.moduleSuffixes != nil || jsRelative(spec) && len(c.rootDirs) != 0) {
		site.Unknown = ReasonJSConfigUnavailable
		return
	}
	if jsRelative(spec) {
		var target string
		if !r.exact() || spec != "." && spec != ".." && !strings.HasSuffix(spec, "/") {
			target, _ = s.jsPath(path.Join(dir, spec), r)
		}
		jsSetTarget(site, target, ReasonMissingTarget)
		return
	}
	if strings.HasPrefix(spec, "#") {
		target, reason := s.jsImportsMap(dir, spec, r)
		if reason != "" || target != "" {
			jsSetTarget(site, target, reason)
		} else {
			site.Unknown = ReasonUnresolvedAlias
		}
		return
	}
	if spec == "" || strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") || strings.Contains(strings.SplitN(spec, "/", 2)[0], ":") {
		site.Unknown = ReasonJSNonRepositoryTarget
		return
	}
	target, matched, ok := s.jsByConfig(r, spec)
	if !ok && r.config.classic() {
		target, ok = s.jsClassic(dir, spec)
	}
	if ok {
		jsSetTarget(site, target, ReasonUnresolvedAlias)
		return
	}
	name, sub := jsPackageName(spec)
	scope, pj := s.jsPackageScope(dir)
	if scope != "" && pj == nil {
		site.Unknown = ReasonJSPackageMetadata
		return
	}
	if pj != nil && pj.Name == name && pj.exports != nil {
		if !r.packageExports() {
			site.Unknown = ReasonUnresolvedAlias
			return
		}
		target, reason := s.jsPackageExport(scope, pj, sub, r)
		jsSetTarget(site, target, reason)
		return
	}
	if target, reason := s.jsWorkspace(file, name, sub, r); target != "" || reason != "" {
		jsSetTarget(site, target, reason)
		return
	}
	if matched {
		site.Unknown = ReasonUnresolvedAlias
		return
	}
	for _, alias := range s.js.aliases {
		if prefix, wild := strings.CutSuffix(alias, "*"); wild && prefix != "" && strings.HasPrefix(spec, prefix) || !wild && spec == alias {
			site.Unknown = ReasonUnresolvedAlias
			return
		}
	}
	if first, _, nested := strings.Cut(spec, "/"); nested && s.js.roots[first] {
		site.Unknown = ReasonUnresolvedAlias
		return
	}
	site.Unknown = ReasonJSPackageUnavailable
}

// jsRelative reports whether a specifier names a path relative to the
// importing file: "./x", "../x", and the bare "." and ".." (a directory).
func jsRelative(spec string) bool {
	return spec == "." || spec == ".." || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../")
}

// jsExtraSites records the import sites the specifier pattern does not see:
// require.resolve of a literal, a require or import() of a template literal
// without substitutions, and a require or import() whose name is computed,
// which is a counted unknown (dynamic_import), never dropped.
func (s *Snapshot) jsExtraSites(file, text, masked string, facts *FileFacts) {
	dir := path.Dir(file)
	declarations := strings.HasSuffix(file, ".d.ts") || strings.HasSuffix(file, ".d.mts") || strings.HasSuffix(file, ".d.cts")
	at, line := 0, 1
	for _, m := range jsCallSite.FindAllStringSubmatchIndex(masked, -1) {
		callee := strings.Join(strings.Fields(masked[m[2]:m[3]]), "")
		j := skipSpace(masked, m[1])
		if j >= len(masked) {
			continue
		}
		site := Import{}
		switch c := masked[j]; c {
		case '\'', '"', '`':
			end := strings.IndexByte(masked[j+1:], c)
			if end < 0 {
				continue
			}
			k := j + 1 + end
			next := skipSpace(masked, k+1)
			literal := next < len(masked) && (masked[next] == ')' || masked[next] == ',') && !strings.Contains(text[j+1:k], "${")
			switch {
			case literal && c != '`' && callee != "require.resolve" && masked[next] == ')':
				continue // the specifier pattern reads it
			case literal:
				site = Import{Line: lineAt(text, j+1, &at, &line), Spec: strings.Clone(text[j+1 : k])}
				mode := jsImportCall
				if callee != "import" {
					mode = jsRequireCall
				}
				s.jsResolve(file, dir, &site, mode)
			default:
				site = jsComputedSite(text, masked, m[2], j, &at, &line)
			}
		default:
			if declarations || callee == "require.resolve" || jsDeclaresCall(masked, m[2], j) {
				continue
			}
			site = jsComputedSite(text, masked, m[2], j, &at, &line)
		}
		facts.Imports = append(facts.Imports, site)
	}
}

// jsCallSite finds a call of require, require.resolve or import() that is
// not a property of another object.
var jsCallSite = regexp.MustCompile(`(?:^|[^.\w$])(require\s*\.\s*resolve|require|import)\s*\(`)

func skipSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	return i
}

// jsDeclaresCall reports a declaration named require or import rather than
// a call: "function require(id)", a method "require(id: string): T" or
// "require(id) { ... }".
func jsDeclaresCall(masked string, name, arg int) bool {
	if strings.HasSuffix(strings.TrimRight(masked[:name], " \t\r\n"), "function") {
		return true
	}
	depth := 1
	k := arg
	for ; k < len(masked) && depth > 0; k++ {
		switch masked[k] {
		case '(':
			depth++
		case ')':
			depth--
		}
	}
	next := skipSpace(masked, k)
	return next < len(masked) && (masked[next] == '{' || masked[next] == ':')
}

// jsComputedSite is the counted unknown for an import whose name is computed
// at run time; its spec is the argument's source text.
func jsComputedSite(text, masked string, name, arg int, at, line *int) Import {
	depth := 1
	k := arg
	for ; k < len(masked) && depth > 0; k++ {
		switch masked[k] {
		case '(':
			depth++
		case ')':
			depth--
		}
	}
	end := k - 1
	if end < arg {
		end = arg
	}
	spec := strings.Join(strings.Fields(text[arg:end]), " ")
	if len(spec) > 80 {
		spec = spec[:80]
	}
	return Import{Line: lineAt(text, name, at, line), Spec: spec, Unknown: ReasonDynamicImport}
}
