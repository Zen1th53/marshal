package archconform

import (
	"encoding/json"
	"path"
	"regexp"
	"sort"
	"strings"
)

// jsConfig is the module resolution a tsconfig.json or jsconfig.json gives
// the files under it, after its "extends" chain.
type jsConfig struct {
	// baseURL is the directory non-relative names resolve from; "" when
	// the chain sets none.
	baseURL string
	hasBase bool
	// paths are the compilerOptions.paths mappings.
	paths map[string][]string
	// pathsBase is the directory of the config that declared paths, which
	// substitutions are relative to when no baseUrl is set.
	pathsBase string
	// module, moduleResolution and target as the chain sets them, lower
	// case; they decide whether the compiler uses classic resolution.
	module, resolution, target                               string
	dir, rootDir, outDir, declarationDir                     string
	files, include, exclude                                  []string
	includeDirs, excludeDirs                                 []*regexp.Regexp
	allowJS, checkJS, composite, noEmit, emitDeclarationOnly *bool
	resolveExports, resolveImports                           *bool
	rootDirs, moduleSuffixes, customConditions               []string
	incomplete                                               bool
}

// classic reports whether the compiler resolves under this config with the
// classic strategy: set by name, or the default for an ES module kind
// (TypeScript 5: module defaults from target, moduleResolution from module).
func (c *jsConfig) classic() bool { return c.kind() == "classic" }

// kind is the compiler's module resolution strategy under this config:
// classic, node10, node16 (also nodenext) or bundler.
func (c *jsConfig) kind() string {
	if c == nil {
		return "node10"
	}
	switch c.resolution {
	case "classic", "bundler":
		return c.resolution
	case "node16", "nodenext":
		return "node16"
	case "node", "node10":
		return "node10"
	}
	module := c.module
	if module == "" {
		switch c.target {
		case "", "es3", "es5":
			module = "commonjs"
		default:
			module = "es2015"
		}
	}
	switch module {
	case "commonjs":
		return "node10"
	case "node16", "node18", "node20", "nodenext":
		return "node16"
	case "preserve":
		return "bundler"
	}
	return "classic"
}

type jsConfigRaw struct {
	Extends         json.RawMessage `json:"extends"`
	Files           []string        `json:"files"`
	Include         []string        `json:"include"`
	Exclude         []string        `json:"exclude"`
	CompilerOptions struct {
		AllowJS             *bool               `json:"allowJs"`
		CheckJS             *bool               `json:"checkJs"`
		Composite           *bool               `json:"composite"`
		NoEmit              *bool               `json:"noEmit"`
		EmitDeclarationOnly *bool               `json:"emitDeclarationOnly"`
		ResolveExports      *bool               `json:"resolvePackageJsonExports"`
		ResolveImports      *bool               `json:"resolvePackageJsonImports"`
		RootDirs            []string            `json:"rootDirs"`
		ModuleSuffixes      []string            `json:"moduleSuffixes"`
		CustomConditions    []string            `json:"customConditions"`
		RootDir             *string             `json:"rootDir"`
		OutDir              *string             `json:"outDir"`
		DeclarationDir      *string             `json:"declarationDir"`
		BaseURL             *string             `json:"baseUrl"`
		Paths               map[string][]string `json:"paths"`
		Module              string              `json:"module"`
		ModuleResolution    string              `json:"moduleResolution"`
		Target              string              `json:"target"`
	} `json:"compilerOptions"`
}

func parseJSONC(text string, v any) bool {
	return json.Unmarshal(stripJSONC(text), v) == nil
}

// isJSConfig reports whether a path is a tsconfig.json or jsconfig.json
// the compiler would pick for the files under it.
func isJSConfig(f string) bool {
	base := path.Base(f)
	return isJSConfigVariant(f) && (base == "tsconfig.json" || base == "jsconfig.json")
}

// Named variants can supply a compiler config through extends. The
// snapshot also records extends paths with arbitrary names as it reads them.
func isJSConfigVariant(file string) bool {
	base := path.Base(file)
	stem, json := strings.CutSuffix(base, ".json")
	return json && (stem == "tsconfig" || stem == "jsconfig" ||
		strings.HasPrefix(stem, "tsconfig.") || strings.HasPrefix(stem, "jsconfig.")) &&
		!hasSegment(file, "node_modules")
}

func hasSegment(p, seg string) bool {
	for _, s := range strings.Split(p, "/") {
		if s == seg {
			return true
		}
	}
	return false
}

// readJSConfigs reads the config graph and indexes project membership
// before extraction, so shared snapshots never need to mutate the index.
func (s *Snapshot) readJSConfigs() error {
	js := s.js
	js.configByDir = map[string]string{}
	js.configs = map[string]*jsConfig{}
	js.projectByFile = map[string]*jsConfig{}
	var first []string
	projectFiles := map[string][]string{}
	for _, f := range s.files {
		if !isJSConfig(f) {
			continue
		}
		first = append(first, f)
		dir := path.Dir(f)
		if path.Base(f) == "tsconfig.json" {
			projectFiles[dir] = append([]string{f}, projectFiles[dir]...)
		} else {
			projectFiles[dir] = append(projectFiles[dir], f)
		}
		js.configByDir[dir] = projectFiles[dir][0]
	}
	if len(first) == 0 || s.read == nil {
		return nil
	}

	raws := map[string]*jsConfigRaw{}
	extends := map[string][]string{}
	broken := map[string]bool{}
	queued := map[string]bool{}
	for _, f := range first {
		queued[f] = true
	}
	for pending := first; len(pending) > 0; {
		texts, err := readAll(s.read, pending)
		if err != nil {
			return err
		}
		var next []string
		for _, f := range pending {
			raw := &jsConfigRaw{}
			if s.modes[f] != "" || !parseJSONC(texts[f], raw) {
				broken[f] = true
				continue
			}
			raws[f] = raw
			extends[f], broken[f] = s.jsExtends(f, raw)
			for _, base := range extends[f] {
				if !queued[base] {
					next = append(next, base)
					queued[base] = true
				}
			}
		}
		pending = next
	}

	active := map[string]bool{}
	var effective func(string) *jsConfig
	effective = func(f string) *jsConfig {
		if c := js.configs[f]; c != nil {
			return c
		}
		if active[f] {
			return &jsConfig{incomplete: true}
		}
		active[f] = true
		c := &jsConfig{dir: path.Dir(f), incomplete: broken[f]}
		for _, base := range extends[f] {
			c.merge(effective(base))
		}
		if raw := raws[f]; raw != nil {
			c.merge(raw.options(c.dir))
		}
		delete(active, f)
		js.configs[f] = c
		return c
	}
	for _, f := range first {
		c := effective(f)
		c.includeDirs = jsConfigGlobs(c.include, false)
		if c.include == nil && c.files == nil {
			c.includeDirs = jsConfigGlobs([]string{path.Join(c.dir, "**/*")}, false)
		}
		c.excludeDirs = jsConfigGlobs(c.exclude, true)
		if c.exclude == nil && c.outDir != "" {
			c.excludeDirs = jsConfigGlobs([]string{c.outDir}, true)
		}
	}

	type project struct {
		paths  []string
		parent *project
	}
	projects := map[string]*project{}
	var nearest func(string) *project
	nearest = func(dir string) *project {
		if p, found := projects[dir]; found {
			return p
		}
		var p *project
		if dir != "." {
			p = nearest(path.Dir(dir))
		}
		if files := projectFiles[dir]; len(files) != 0 {
			p = &project{paths: files, parent: p}
		}
		projects[dir] = p
		return p
	}
	for _, f := range s.files {
		if lang, _ := Language(f); lang != "JavaScript" && lang != "TypeScript" {
			continue
		}
		closest := nearest(path.Dir(f))
		if closest == nil {
			continue
		}
		// A file outside all configured projects can still be analyzed
		// with the nearest settings. An including project takes precedence.
		js.projectByFile[f] = js.configs[closest.paths[0]]
	findProject:
		for p := closest; p != nil; p = p.parent {
			for _, config := range p.paths {
				c := js.configs[config]
				if c.owns(f, path.Base(config) == "jsconfig.json") {
					js.projectByFile[f] = c
					break findProject
				}
			}
		}
	}
	return nil
}

// merge applies only options supplied by a base or by the derived config.
// Array-valued properties, including files/include/exclude, replace wholesale.
func (c *jsConfig) merge(other *jsConfig) {
	c.incomplete = c.incomplete || other.incomplete
	if other.hasBase {
		c.baseURL, c.hasBase = other.baseURL, true
	}
	if other.paths != nil {
		c.paths, c.pathsBase = other.paths, other.pathsBase
	}
	for _, value := range []struct {
		dest *string
		src  string
	}{
		{&c.module, other.module}, {&c.resolution, other.resolution}, {&c.target, other.target},
		{&c.rootDir, other.rootDir}, {&c.outDir, other.outDir}, {&c.declarationDir, other.declarationDir},
	} {
		if value.src != "" {
			*value.dest = value.src
		}
	}
	for _, value := range []struct {
		dest **bool
		src  *bool
	}{
		{&c.allowJS, other.allowJS}, {&c.checkJS, other.checkJS}, {&c.composite, other.composite},
		{&c.noEmit, other.noEmit}, {&c.emitDeclarationOnly, other.emitDeclarationOnly},
		{&c.resolveExports, other.resolveExports}, {&c.resolveImports, other.resolveImports},
	} {
		if value.src != nil {
			*value.dest = value.src
		}
	}
	for _, value := range []struct {
		dest *[]string
		src  []string
	}{
		{&c.files, other.files}, {&c.include, other.include}, {&c.exclude, other.exclude},
		{&c.rootDirs, other.rootDirs}, {&c.moduleSuffixes, other.moduleSuffixes}, {&c.customConditions, other.customConditions},
	} {
		if value.src != nil {
			*value.dest = value.src
		}
	}
}

func (raw *jsConfigRaw) options(dir string) *jsConfig {
	opts := raw.CompilerOptions
	c := &jsConfig{
		paths: opts.Paths, pathsBase: dir,
		module: strings.ToLower(opts.Module), resolution: strings.ToLower(opts.ModuleResolution),
		target: strings.ToLower(opts.Target),
		files:  jsConfigPaths(dir, raw.Files), include: jsConfigPaths(dir, raw.Include), exclude: jsConfigPaths(dir, raw.Exclude),
		allowJS: opts.AllowJS, checkJS: opts.CheckJS, composite: opts.Composite,
		noEmit: opts.NoEmit, emitDeclarationOnly: opts.EmitDeclarationOnly,
		resolveExports: opts.ResolveExports, resolveImports: opts.ResolveImports,
		rootDirs: opts.RootDirs, moduleSuffixes: opts.ModuleSuffixes, customConditions: opts.CustomConditions,
	}
	if opts.BaseURL != nil {
		c.baseURL, c.hasBase = jsConfigPath(dir, *opts.BaseURL), true
	}
	for _, value := range []struct {
		dest *string
		src  *string
	}{
		{&c.rootDir, opts.RootDir}, {&c.outDir, opts.OutDir}, {&c.declarationDir, opts.DeclarationDir},
	} {
		if value.src != nil {
			*value.dest = jsConfigPath(dir, *value.src)
		}
	}
	return c
}

func jsConfigPaths(dir string, values []string) []string {
	if values == nil {
		return nil
	}
	paths := make([]string, 0, len(values))
	for _, value := range values {
		paths = append(paths, jsConfigPath(dir, value))
	}
	return paths
}

func jsConfigGlobs(patterns []string, exclude bool) []*regexp.Regexp {
	var out []*regexp.Regexp
	for _, pattern := range patterns {
		last := path.Base(pattern)
		if !strings.ContainsAny(last, "*?.") || pattern == "." {
			pattern = path.Join(pattern, "**/*")
		}
		var re strings.Builder
		re.WriteByte('^')
		parts := strings.Split(pattern, "/")
		for i, part := range parts {
			if part == "**" {
				if i+1 < len(parts) {
					re.WriteString("(?:[^/]+/)*")
				} else {
					re.WriteString(".*")
				}
				continue
			}
			re.WriteString(strings.NewReplacer(`\*`, `[^/]*`, `\?`, `[^/]`).Replace(regexp.QuoteMeta(part)))
			if i+1 < len(parts) {
				re.WriteByte('/')
			}
		}
		if exclude {
			re.WriteString("(?:/.*)?")
		}
		re.WriteByte('$')
		out = append(out, regexp.MustCompile(re.String()))
	}
	return out
}

func (c *jsConfig) owns(file string, jsconfig bool) bool {
	if contains(c.files, file) {
		return true
	}
	if c.incomplete && c.files == nil && c.include == nil {
		return jsWithin(c.dir, file)
	}
	switch path.Ext(file) {
	case ".js", ".jsx", ".cjs", ".mjs":
		if c.allowJS != nil && !*c.allowJS || c.allowJS == nil && !jsconfig && (c.checkJS == nil || !*c.checkJS) {
			return false
		}
	}
	if c.exclude == nil {
		for _, dir := range []string{"node_modules", "bower_components", "jspm_packages"} {
			if hasSegment(file, dir) {
				return false
			}
		}
	}
	for _, re := range c.excludeDirs {
		if re.MatchString(file) {
			return false
		}
	}
	for _, re := range c.includeDirs {
		if re.MatchString(file) {
			return true
		}
	}
	return false
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// jsExtends lists the readable in-tree bases in declaration order and
// records any base whose options cannot be inferred from the snapshot.
func (s *Snapshot) jsExtends(f string, raw *jsConfigRaw) (out []string, incomplete bool) {
	if len(raw.Extends) == 0 {
		return nil, false
	}
	var names []string
	var one string
	if json.Unmarshal(raw.Extends, &one) == nil {
		names = []string{one}
	} else if json.Unmarshal(raw.Extends, &names) != nil {
		return nil, true
	}
	for _, n := range names {
		if !jsRelative(n) {
			incomplete = true
			continue
		}
		p := jsConfigPath(path.Dir(f), n)
		if !s.isFile[p] && !strings.HasSuffix(p, ".json") {
			p += ".json"
		}
		if !s.isFile[p] {
			incomplete = true
			continue
		}
		out = append(out, p)
	}
	return out, incomplete
}

func jsConfigPath(dir, value string) string {
	if path.IsAbs(value) {
		return value
	}
	return path.Join(dir, value)
}

// jsPathMatch finds the paths key that applies to a specifier, as the
// compiler does: an exact key first, then the pattern with the longest
// prefix. It returns the substitutions with the wildcard filled in.
func (c *jsConfig) jsPathMatch(spec string) ([]string, bool) {
	if c == nil || len(c.paths) == 0 {
		return nil, false
	}
	if subs, ok := c.paths[spec]; ok && !strings.Contains(spec, "*") {
		return subs, true
	}
	keys := make([]string, 0, len(c.paths))
	for k := range c.paths {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	best, bestLen, star := "", -1, ""
	for _, k := range keys {
		prefix, suffix, wild := strings.Cut(k, "*")
		if !wild || strings.Contains(suffix, "*") {
			continue
		}
		if len(spec) >= len(prefix)+len(suffix) && strings.HasPrefix(spec, prefix) && strings.HasSuffix(spec, suffix) && len(prefix) > bestLen {
			best, bestLen, star = k, len(prefix), spec[len(prefix):len(spec)-len(suffix)]
		}
	}
	if bestLen < 0 {
		return nil, false
	}
	var out []string
	for _, sub := range c.paths[best] {
		out = append(out, strings.Replace(sub, "*", star, 1))
	}
	return out, true
}

// jsByConfig resolves a non-relative specifier through the paths and
// baseUrl of a config. matched reports that a paths key applied, so a
// failure is an unresolved alias.
func (s *Snapshot) jsByConfig(r jsRequest, spec string) (target string, matched, ok bool) {
	c := r.config
	if c == nil {
		return "", false, false
	}
	if subs, m := c.jsPathMatch(spec); m {
		base := c.pathsBase
		if c.hasBase {
			base = c.baseURL
		}
		for _, sub := range subs {
			if t, ok := s.jsPath(jsConfigPath(base, sub), r); ok {
				return t, true, true
			}
		}
		matched = true
	}
	if c.hasBase {
		if t, ok := s.jsPath(jsConfigPath(c.baseURL, spec), r); ok {
			return t, matched, true
		}
	}
	return "", matched, false
}

// jsClassic resolves a non-relative name the classic way: the name as a
// file (no directory, no package.json) in the importing directory and each
// one above it, TypeScript and declaration files in every directory first,
// then JavaScript.
func (s *Snapshot) jsClassic(dir, spec string) (string, bool) {
	for _, exts := range [][]string{{".ts", ".tsx", ".d.ts"}, {".js", ".jsx"}} {
		for d := dir; ; d = path.Dir(d) {
			p := clean(path.Join(d, spec))
			if p == ".." || strings.HasPrefix(p, "../") {
				break
			}
			stem := p
			for _, js := range []string{".js", ".jsx", ".mjs", ".cjs"} {
				if strings.HasSuffix(p, js) {
					stem = strings.TrimSuffix(p, js)
					break
				}
			}
			for _, ext := range exts {
				if target, found := s.jsCandidate(stem + ext); found {
					return target, true
				}
			}
			if d == "." || d == "" || d == "/" {
				break
			}
		}
	}
	return "", false
}
