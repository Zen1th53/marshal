package script

import (
	"io/fs"
	"path"
	"strings"
)

func relative(spec string) bool {
	return spec == "." || spec == ".." || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../")
}

// usual are names that a file which is not read here gives, but that nearly every
// tool for web pages gives in the same way.
var usual = []struct {
	begin string
	in    []string
}{{"@/", []string{"src", "", "app"}}, {"~/", []string{"src", "", "app"}}, {"$lib/", []string{"src/lib"}}}

type conditions struct {
	kind                                 string
	strict, incomplete, bundler, sources bool
}

// resolve finds the code file that a name stands for. "" is something else than the
// project's code. known is false when it should be code of the project, but is not found.
func (r *resolver) resolve(file, spec, kind string) (to string, known bool) {
	spec = spec[strings.LastIndex(spec, "!")+1:] // a loader before the name
	spec, _, _ = strings.Cut(spec, "?")
	first, _, _ := strings.Cut(spec, "/")
	if spec == "" || strings.Contains(first, ":") {
		return "", true
	}
	dir := path.Dir(file)
	if relative(spec) {
		p := path.Join(dir, spec)
		if p == ".." || strings.HasPrefix(p, "../") {
			return "", false // outside the project
		}
		return r.must(spec, p)
	}
	scope, own := r.scope(dir)
	if first == "" { // from the root of the web page
		return code(r.probe(path.Join(scope, spec))), true
	}
	mode := conditions{kind: kind}
	aliased := false
	if c := r.nearest(dir); c != nil {
		mode.incomplete = c.incomplete
		mode.bundler = c.resolution == "bundler"
		mode.strict = mode.bundler || c.resolution == "node16" || c.resolution == "nodenext" || c.incomplete
		to, matched := r.byConfig(c, spec)
		if to != "" {
			return code(to), true
		}
		aliased = matched
	}
	if own != nil && strings.HasPrefix(spec, "#") {
		if all, found := places(own.Imports, spec, mode); found {
			var in []string
			for _, p := range all {
				if !relative(p) {
					return "", true // an installed package
				}
				in = append(in, path.Join(scope, p))
			}
			return r.must(spec, in...)
		}
	}
	for _, u := range usual {
		if rest, ok := strings.CutPrefix(spec, u.begin); ok {
			if mode.incomplete {
				return "", false
			}
			var in []string
			for _, folder := range u.in {
				in = append(in, path.Join(scope, folder, rest))
			}
			return r.must(spec, in...)
		}
	}
	name, inner := first, ""
	if strings.HasPrefix(spec, "@") {
		if parts := strings.SplitN(spec, "/", 3); len(parts) > 1 {
			name = parts[0] + "/" + parts[1]
		}
	}
	inner = strings.TrimPrefix(spec[len(name):], "/")
	switch at := r.named[name]; {
	case builtIn[name]:
		return "", true
	case len(at) == 1:
		to := r.inPackage(at[0], inner, mode)
		return to, to != "" || isAsset(spec)
	case len(at) > 1:
		return "", false
	}
	if own != nil && (own.Dependencies[name] != "" || own.Dev[name] != "" || own.Peer[name] != "" || own.Optional[name] != "") {
		return "", true
	}
	return "", !aliased || isAsset(spec)
}

// must finds a name that is the project's own at one of these places.
func (r *resolver) must(spec string, at ...string) (string, bool) {
	for _, p := range at {
		if to := r.probe(p); to != "" {
			return code(to), true
		}
	}
	return "", isAsset(spec)
}

// isAsset reports whether a name is a picture or the like: when it is not there, no
// use of code is hidden.
func isAsset(spec string) bool {
	switch strings.ToLower(path.Ext(spec)) {
	case ".css", ".scss", ".sass", ".less", ".styl", ".svg", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".ico", ".woff", ".woff2", ".ttf",
		".mp3", ".mp4", ".json", ".md", ".mdx", ".html", ".txt", ".wasm", ".node", ".graphql", ".gql", ".yaml", ".yml":
		return true
	}
	return false
}

func code(p string) string {
	if Reads(p) {
		return p
	}
	return ""
}

// Only the nearest default config and its explicit parents supply aliases.
// Named build configs still participate in the all-targets boundary check.
func (r *resolver) nearest(dir string) *config {
	for ; ; dir = path.Dir(dir) {
		for _, c := range r.settings[dir] {
			if c.defaultConfig {
				return c
			}
		}
		if dir == "." {
			return nil
		}
	}
}

// byConfig resolves a name with a config. matched reports that one of the names in
// it applies, and not only its star for everything.
func (r *resolver) byConfig(c *config, spec string) (to string, matched bool) {
	best, star, length := "", "", -1
	for pattern := range c.paths {
		s, ok := fits(pattern, spec)
		if !ok {
			continue
		}
		n, _, _ := strings.Cut(pattern, "*")
		if pattern == spec {
			best, star = pattern, ""
			break
		}
		if len(n) > length {
			best, star, length = pattern, s, len(n)
		}
	}
	base := c.from
	if c.based {
		base = c.base
	}
	for _, p := range c.paths[best] {
		if to := r.probe(path.Join(base, strings.Replace(p, "*", star, 1))); to != "" {
			return to, true
		}
	}
	if c.based {
		if to := r.probe(path.Join(c.base, spec)); to != "" {
			return to, true
		}
	}
	return "", best != "" && best != "*"
}

// Follow matching exports in declaration order, then root entry fields.
// Infer a source only after checking all the declared destinations.
func (r *resolver) inPackage(dir, inner string, mode conditions) string {
	m := r.packages[dir]
	key := "."
	if inner != "" {
		if len(m.Exports) == 0 {
			to, _ := r.must(inner, path.Join(dir, inner), path.Join(dir, "src", inner))
			return to
		}
		key = "./" + inner
	}
	mode.sources = !r.folders[path.Join(dir, "dist")]
	at, _ := places(m.Exports, key, mode)
	if len(m.Exports) > 0 && len(at) == 0 {
		return "" // the package does not expose this name
	}
	strict := len(m.Exports) > 0 && (mode.strict || inner != "")
	probe := r.probe
	if strict {
		probe = r.file
	}
	for _, entry := range at {
		if to := probe(path.Join(dir, entry)); to != "" {
			return code(to)
		}
	}
	if strict && !mode.sources {
		return ""
	}
	if inner == "" {
		entries := m.entries()
		if len(at) == 0 && len(entries) == 0 {
			entries = []string{"src/index", "index", "src/main"}
		}
		for _, entry := range entries {
			if to := r.probe(path.Join(dir, entry)); to != "" {
				return code(to)
			}
		}
		at = append(at, entries...)
	}
	if !mode.sources {
		return ""
	}
	return r.unbuilt(dir, at)
}

// unbuilt follows a missing dist tree only when all matching outputs
// point to one source file. Several conditions can name the same file.
func (r *resolver) unbuilt(dir string, entries []string) string {
	roots := []string{"src"}
	if r.packages[dir].Svelte != "" {
		roots = append(roots, "src/lib") // default input of svelte-package
	}
	var match string
	for _, entry := range entries {
		rel, ok := strings.CutPrefix(strings.TrimPrefix(entry, "./"), "dist/")
		if !ok || !fs.ValidPath(rel) {
			continue
		}
		names := []string{rel}
		for _, suffix := range []string{".js", ".d.ts"} {
			if stem, ok := strings.CutSuffix(rel, suffix); ok {
				names = []string{stem + ".ts", stem + ".tsx", stem + ".svelte", stem + ".js"}
				break
			}
		}
		for _, root := range roots {
			for _, name := range names {
				p := path.Join(dir, root, name)
				if !r.files[p] || !Reads(p) {
					continue
				}
				if match != "" && match != p {
					return ""
				}
				match = p
			}
		}
	}
	return match
}

// scope is the folder of the nearest package.json, or the project's own folder.
func (r *resolver) scope(dir string) (string, *manifest) {
	for ; ; dir = path.Dir(dir) {
		if m := r.packages[dir]; m != nil || dir == "." {
			return dir, m
		}
	}
}

// probe finds the file for a path that may lack its ending or name a folder.
func (r *resolver) probe(p string) string {
	if to := r.file(p); to != "" || !r.folders[p] {
		return to
	}
	if m := r.packages[p]; m != nil {
		for _, entry := range m.entries() {
			if to := r.file(path.Join(p, entry)); to != "" {
				return to
			}
		}
	}
	return r.file(path.Join(p, "index"))
}

var (
	added = []string{".ts", ".tsx", ".d.ts", ".js", ".jsx", ".vue", ".svelte", ".json"}
	// made maps the ending of a file that a compiler makes to what it is made from.
	made = map[string][]string{".js": {".ts", ".tsx", ".d.ts"}, ".jsx": {".tsx", ".ts", ".d.ts"}, ".mjs": {".mts", ".d.mts"}, ".cjs": {".cts", ".d.cts"}}
)

func (r *resolver) file(p string) string {
	ext := path.Ext(p)
	for _, from := range made[ext] {
		if q := strings.TrimSuffix(p, ext) + from; r.files[q] {
			return q
		}
	}
	if r.files[p] {
		return p
	}
	for _, ending := range added {
		if r.files[p+ending] {
			return p + ending
		}
	}
	return ""
}

// builtIn are the packages that come with Node, whatever the project has.
var builtIn = map[string]bool{}

func init() {
	for name := range strings.FieldsSeq("assert buffer child_process cluster console crypto dgram dns events fs http http2 https module net os path perf_hooks process querystring readline repl stream string_decoder timers tls tty url util v8 vm worker_threads zlib") {
		builtIn[name] = true
	}
}
