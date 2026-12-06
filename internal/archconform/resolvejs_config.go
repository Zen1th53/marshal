package archconform

import (
	"encoding/json"
	"path"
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
	module, resolution, target           string
	dir, rootDir, outDir, declarationDir string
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
	CompilerOptions struct {
		RootDir          *string             `json:"rootDir"`
		OutDir           *string             `json:"outDir"`
		DeclarationDir   *string             `json:"declarationDir"`
		BaseURL          *string             `json:"baseUrl"`
		Paths            map[string][]string `json:"paths"`
		Module           string              `json:"module"`
		ModuleResolution string              `json:"moduleResolution"`
		Target           string              `json:"target"`
	} `json:"compilerOptions"`
}

func parseJSONC(text string, v any) bool {
	return json.Unmarshal(trailingCommas.ReplaceAll(stripJSONComments(text), []byte("$1")), v) == nil
}

// isJSConfig reports whether a path is a tsconfig.json or jsconfig.json
// the compiler would pick for the files under it.
func isJSConfig(f string) bool {
	base := path.Base(f)
	return (base == "tsconfig.json" || base == "jsconfig.json") && !hasSegment(f, "node_modules")
}

func hasSegment(p, seg string) bool {
	for _, s := range strings.Split(p, "/") {
		if s == seg {
			return true
		}
	}
	return false
}

// readJSConfigs reads every tsconfig.json and jsconfig.json of the tree and
// the files they extend, and indexes the nearest one per directory.
func (s *Snapshot) readJSConfigs() error {
	js := s.js
	js.configByDir = map[string]string{}
	js.configs = map[string]*jsConfig{}
	js.nearest = map[string]*jsConfig{}
	var first []string
	for _, f := range s.files {
		if !isJSConfig(f) || s.modes[f] != "" {
			continue
		}
		first = append(first, f)
		dir := path.Dir(f)
		// tsconfig.json wins over jsconfig.json in the same directory.
		if old, ok := js.configByDir[dir]; !ok || path.Base(old) == "jsconfig.json" && path.Base(f) == "tsconfig.json" {
			js.configByDir[dir] = f
		}
	}
	if len(first) == 0 || s.read == nil {
		return nil
	}
	raws := map[string]*jsConfigRaw{}
	for pending := first; len(pending) > 0; {
		texts, err := s.read(pending)
		if err != nil {
			return err
		}
		var next []string
		for _, f := range pending {
			raw := &jsConfigRaw{}
			if text, ok := texts[f]; !ok || !parseJSONC(text, raw) {
				raw = nil
			}
			raws[f] = raw
			if raw == nil {
				continue
			}
			for _, e := range s.jsExtends(f, raw) {
				if _, seen := raws[e]; !seen && !contains(next, e) {
					next = append(next, e)
				}
			}
		}
		pending = next
	}
	var effective func(f string, depth int) *jsConfig
	effective = func(f string, depth int) *jsConfig {
		if c, ok := js.configs[f]; ok {
			return c
		}
		c := &jsConfig{}
		raw := raws[f]
		if raw == nil || depth > 32 {
			return c
		}
		js.configs[f] = c // a cycle reads the partial config
		for _, e := range s.jsExtends(f, raw) {
			if base := effective(e, depth+1); base != nil {
				*c = *base
			}
		}
		dir := path.Dir(f)
		c.dir = dir
		for _, opt := range []struct {
			value *string
			dest  *string
		}{
			{raw.CompilerOptions.RootDir, &c.rootDir},
			{raw.CompilerOptions.OutDir, &c.outDir},
			{raw.CompilerOptions.DeclarationDir, &c.declarationDir},
		} {
			if opt.value != nil {
				*opt.dest = jsConfigPath(dir, *opt.value)
			}
		}
		if raw.CompilerOptions.BaseURL != nil {
			c.baseURL, c.hasBase = clean(path.Join(dir, *raw.CompilerOptions.BaseURL)), true
		}
		if raw.CompilerOptions.Paths != nil {
			c.paths, c.pathsBase = raw.CompilerOptions.Paths, dir
		}
		for _, o := range []struct {
			to *string
			v  string
		}{{&c.module, raw.CompilerOptions.Module}, {&c.resolution, raw.CompilerOptions.ModuleResolution}, {&c.target, raw.CompilerOptions.Target}} {
			if o.v != "" {
				*o.to = strings.ToLower(o.v)
			}
		}
		return c
	}
	for _, f := range first {
		effective(f, 0)
	}
	// Index every directory now, so extraction only reads the index and a
	// snapshot can be shared between goroutines.
	for dir := range s.isDir {
		s.nearestConfig(dir)
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// jsExtends lists the in-tree files a config extends, in order. A package
// name ("@tsconfig/node16") is outside the tree and adds nothing.
func (s *Snapshot) jsExtends(f string, raw *jsConfigRaw) []string {
	var names []string
	var one string
	if json.Unmarshal(raw.Extends, &one) == nil {
		names = []string{one}
	} else {
		_ = json.Unmarshal(raw.Extends, &names)
	}
	var out []string
	for _, n := range names {
		if !jsRelative(n) && !strings.HasPrefix(n, "/") {
			continue
		}
		p := clean(path.Join(path.Dir(f), n))
		if !s.isFile[p] && s.isFile[p+".json"] {
			p += ".json"
		}
		if s.isFile[p] {
			out = append(out, p)
		}
	}
	return out
}

// jsConfigFor is the effective config of the nearest tsconfig.json or
// jsconfig.json above a directory, or nil.
func (s *Snapshot) jsConfigFor(dir string) *jsConfig {
	if c, ok := s.js.nearest[dir]; ok {
		return c
	}
	for d := dir; ; d = path.Dir(d) {
		if f, ok := s.js.configByDir[d]; ok {
			return s.js.configs[f]
		}
		if d == "." || d == "" || d == "/" {
			return nil
		}
	}
}

// nearestConfig fills the per-directory index while the snapshot is built.
func (s *Snapshot) nearestConfig(dir string) *jsConfig {
	js := s.js
	if c, ok := js.nearest[dir]; ok {
		return c
	}
	var c *jsConfig
	if f, ok := js.configByDir[dir]; ok {
		c = js.configs[f]
	} else if dir != "." && dir != "" && dir != "/" {
		c = s.nearestConfig(path.Dir(dir))
	}
	js.nearest[dir] = c
	return c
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
			if t, ok := s.jsPath(path.Join(base, sub), r); ok {
				return t, true, true
			}
		}
		matched = true
	}
	if c.hasBase {
		if t, ok := s.jsPath(path.Join(c.baseURL, spec), r); ok {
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
