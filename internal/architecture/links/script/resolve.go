package script

import (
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

// resolve finds the code file that a name stands for. "" is something else than the
// project's code. known is false when it should be code of the project, but is not found.
func (r *resolver) resolve(file, spec string) (to string, known bool) {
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
	aliased := false
	for d := dir; ; d = path.Dir(d) {
		for _, c := range r.settings[d] {
			to, matched := r.byConfig(c, spec)
			if to != "" {
				return code(to), true
			}
			aliased = aliased || matched
		}
		if d == "." {
			break
		}
	}
	if own != nil && strings.HasPrefix(spec, "#") {
		if all, found := places(own.Imports, spec); found {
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
		return r.inPackage(at[0], inner), true
	case len(at) > 1:
		return "", false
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

// inPackage finds a file of a package that lies in this project. When its entry is
// built and not among the files, the package as a whole is meant: its package.json.
func (r *resolver) inPackage(dir, inner string) string {
	m, key := r.packages[dir], "."
	if inner != "" {
		key = "./" + inner
	}
	at, _ := places(m.Exports, key)
	if inner == "" {
		at = append(append(at, m.entries()...), "src/index", "index", "src/main")
	} else {
		at = append(at, inner, "src/"+inner)
	}
	for _, p := range at {
		if to := r.probe(path.Join(dir, p)); to != "" {
			return code(to)
		}
	}
	return path.Join(dir, "package.json")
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
	added = []string{".ts", ".tsx", ".js", ".jsx", ".mts", ".cts", ".mjs", ".cjs", ".vue", ".svelte", ".d.ts", ".json"}
	// made maps the ending of a file that a compiler makes to what it is made from.
	made = map[string][]string{".js": {".ts", ".tsx"}, ".jsx": {".tsx"}, ".mjs": {".mts"}, ".cjs": {".cts"}}
)

func (r *resolver) file(p string) string {
	if r.files[p] {
		return p
	}
	ext := path.Ext(p)
	for _, from := range made[ext] {
		if q := strings.TrimSuffix(p, ext) + from; r.files[q] {
			return q
		}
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
