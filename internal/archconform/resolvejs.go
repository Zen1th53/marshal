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
	// nearest caches the config that applies to a directory.
	nearest map[string]*jsConfig
	// packages are the package.json files by directory.
	packages map[string]*jsPackageJSON
	// workspace maps a workspace package name to its directory.
	workspace map[string]string
	// pnpm marks a pnpm workspace, which links a member only through a
	// "workspace:" dependency.
	pnpm bool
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

// jsDirectory resolves an import of a directory to its entry file.
func (s *Snapshot) jsDirectory(dir string) (string, bool) { return s.jsIndexFile(dir) }

// jsResolve decides what one JavaScript or TypeScript specifier names.
func (s *Snapshot) jsResolve(file, dir string, site *Import) {
	spec := site.Spec
	if jsRelative(spec) {
		target, ok := s.jsFile(path.Join(dir, spec))
		if !ok {
			site.Unknown = ReasonMissingTarget
			return
		}
		site.Target = target
		if language, _ := Language(target); language == "" {
			site.Asset = true
		}
		return
	}
	if strings.HasPrefix(spec, "#") {
		// Subpath imports: node16, nodenext and bundler resolution read
		// the nearest package.json "imports"; node10 and classic do not,
		// so the compiler treats the name as external there.
		kind := s.jsConfigFor(dir).kind()
		target, matched, ok := s.jsImportsMap(file, spec, kind)
		switch {
		case ok && (kind == "node16" || kind == "bundler"):
			site.Target = target
			if language, _ := Language(target); language == "" {
				site.Asset = true
			}
		case matched:
			site.Unknown = ReasonUnresolvedAlias
		default:
			site.External = true
		}
		return
	}
	if spec == "" || strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") {
		site.External = true
		return
	}
	// The compiler's order: paths and baseUrl of the nearest config, then
	// node_modules (not in the tree), then a workspace package by name.
	config := s.jsConfigFor(dir)
	target, matched, ok := s.jsByConfig(config, spec)
	if !ok && config.classic() {
		target, ok = s.jsClassic(dir, spec)
	}
	if !ok {
		var member, registry bool
		target, member, registry = s.jsWorkspace(file, spec)
		ok = target != ""
		if !ok && member && !registry {
			site.Unknown = ReasonWorkspaceUnbuilt
			return
		}
	}
	if ok {
		site.Target = target
		if language, _ := Language(target); language == "" {
			site.Asset = true
		}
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
	site.External = true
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
				s.jsResolve(file, dir, &site)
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
