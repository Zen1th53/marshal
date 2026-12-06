package archconform

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
)

// jsPackageJSON is what Marshal reads from a package.json.
type jsPackageJSON struct {
	Type             string          `json:"type"`
	Name             string          `json:"name"`
	Workspaces       json.RawMessage `json:"workspaces"`
	Exports          json.RawMessage `json:"exports"`
	Imports          json.RawMessage `json:"imports"`
	Types            string          `json:"types"`
	Typings          string          `json:"typings"`
	Main             string          `json:"main"`
	imports, exports *jsOrdered
	Deps             [4]map[string]string
}

func parsePackageJSON(text string) *jsPackageJSON {
	var pj struct {
		jsPackageJSON
		Dependencies         map[string]string `json:"dependencies"`
		DevDependencies      map[string]string `json:"devDependencies"`
		PeerDependencies     map[string]string `json:"peerDependencies"`
		OptionalDependencies map[string]string `json:"optionalDependencies"`
	}
	if json.Unmarshal([]byte(text), &pj) != nil {
		return nil
	}
	out := pj.jsPackageJSON
	out.imports = decodeOrdered(out.Imports)
	if string(out.Exports) != "null" {
		out.exports = decodeOrdered(out.Exports)
	}
	out.Deps = [4]map[string]string{pj.Dependencies, pj.DevDependencies, pj.PeerDependencies, pj.OptionalDependencies}
	return &out
}

// readJSWorkspaces reads the workspace declarations (package.json
// "workspaces", lerna.json "packages", pnpm-workspace.yaml "packages") and
// every package.json of the tree.
func (s *Snapshot) readJSWorkspaces() error {
	js := s.js
	js.packages = map[string]*jsPackageJSON{}
	js.workspace = map[string]string{}
	if s.read == nil {
		return nil
	}
	var manifests []string
	for _, f := range s.files {
		if path.Base(f) == "package.json" && !hasSegment(f, "node_modules") {
			manifests = append(manifests, f)
		}
	}
	extra := []string{}
	for _, f := range []string{"lerna.json", "pnpm-workspace.yaml"} {
		if s.isFile[f] {
			extra = append(extra, f)
		}
	}
	texts, err := s.read(append(append([]string{}, manifests...), extra...))
	if err != nil {
		return err
	}
	for _, f := range manifests {
		js.packages[path.Dir(f)] = nil
		if s.modes[f] == "" {
			js.packages[path.Dir(f)] = parsePackageJSON(texts[f])
		}
	}
	var globs []string
	if root := js.packages["."]; root != nil {
		var list []string
		var obj struct {
			Packages []string `json:"packages"`
		}
		if json.Unmarshal(root.Workspaces, &list) == nil {
			globs = append(globs, list...)
		} else if json.Unmarshal(root.Workspaces, &obj) == nil {
			globs = append(globs, obj.Packages...)
		}
	}
	if text, ok := texts["lerna.json"]; ok {
		var lerna struct {
			Packages []string `json:"packages"`
		}
		if json.Unmarshal([]byte(text), &lerna) == nil {
			globs = append(globs, lerna.Packages...)
		}
	}
	if text, ok := texts["pnpm-workspace.yaml"]; ok {
		js.pnpm = true
		globs = append(globs, pnpmPackages(text)...)
	} else if s.isFile["pnpm-workspace.yaml"] {
		js.pnpm = true
	}
	var include, exclude []*regexp.Regexp
	for _, g := range globs {
		if neg, ok := strings.CutPrefix(g, "!"); ok {
			exclude = append(exclude, workspaceGlob(neg))
		} else {
			include = append(include, workspaceGlob(g))
		}
	}
	matches := func(dir string, res []*regexp.Regexp) bool {
		for _, re := range res {
			if re.MatchString(dir) {
				return true
			}
		}
		return false
	}
	for _, f := range manifests {
		dir := path.Dir(f)
		pj := js.packages[dir]
		if pj == nil || pj.Name == "" || !matches(dir, include) || matches(dir, exclude) {
			continue
		}
		if _, dup := js.workspace[pj.Name]; !dup {
			js.workspace[pj.Name] = dir
		}
	}
	return nil
}

var pnpmItem = regexp.MustCompile(`^\s*-\s*['"]?([^'"#]+?)['"]?\s*(#.*)?$`)

// pnpmPackages reads the "packages" list of a pnpm-workspace.yaml.
func pnpmPackages(text string) []string {
	var out []string
	in := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "packages") && strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(line, "packages")), ":") {
			in = true
			continue
		}
		if in && line != "" && line[0] != ' ' && line[0] != '\t' && line[0] != '-' {
			in = false
		}
		if m := pnpmItem.FindStringSubmatch(line); in && m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

// workspaceGlob compiles a workspace glob: "*" is one path segment, "**"
// any number.
func workspaceGlob(g string) *regexp.Regexp {
	g = strings.TrimSuffix(strings.TrimPrefix(g, "./"), "/")
	parts := strings.Split(g, "/")
	for i, p := range parts {
		if p == "**" {
			parts[i] = ".*"
			continue
		}
		parts[i] = strings.ReplaceAll(regexp.QuoteMeta(p), `\*`, `[^/]*`)
	}
	return regexp.MustCompile("^" + strings.Join(parts, "/") + "$")
}

// jsPackageName splits a bare specifier into a name and an optional subpath.
func jsPackageName(spec string) (name, sub string) {
	name, sub, _ = strings.Cut(spec, "/")
	if strings.HasPrefix(name, "@") {
		pkg, rest, _ := strings.Cut(sub, "/")
		name, sub = name+"/"+pkg, rest
	}
	return name, sub
}

func (s *Snapshot) jsPackageScope(dir string) (string, *jsPackageJSON) {
	for d := dir; ; d = path.Dir(d) {
		if pj, exists := s.js.packages[d]; exists {
			return d, pj
		}
		if d == "." || d == "/" || d == "" {
			return "", nil
		}
	}
}

// jsDeclaredDep is the version range the nearest package.json above a file
// that declares a dependency on name gives it.
func (s *Snapshot) jsDeclaredDep(file, name string) (string, bool) {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if pj := s.js.packages[dir]; pj != nil {
			for _, deps := range pj.Deps {
				if v, ok := deps[name]; ok {
					return v, true
				}
			}
		}
		if dir == "." || dir == "/" || dir == "" {
			return "", false
		}
	}
}

// jsWorkspace resolves the package a workspace links by name.
func (s *Snapshot) jsWorkspace(file, name, sub string, r jsRequest) (string, string) {
	dir, member := s.js.workspace[name]
	if !member {
		return "", ""
	}
	if dep, declared := s.jsDeclaredDep(file, name); s.js.pnpm && declared && !strings.HasPrefix(dep, "workspace:") {
		return "", ""
	}
	pj := s.js.packages[dir]
	if pj.exports != nil {
		if r.mappedPackages() {
			return s.jsPackageExport(dir, pj, sub, r)
		}
		// Legacy TypeScript resolution ignores exports. It cannot prove a
		// runtime edge through a subpath the package might encapsulate.
		return "", ReasonWorkspaceUnbuilt
	}
	var target string
	if sub != "" {
		if jsValidPackagePath(sub) {
			target, _ = s.jsPath(path.Join(dir, sub), r)
		}
	} else {
		target, _ = s.jsDirectory(dir, r, s.js.configs[s.js.configByDir[dir]])
	}
	return target, ReasonWorkspaceUnbuilt
}
