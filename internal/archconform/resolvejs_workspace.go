package archconform

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
)

// jsPackageJSON is what Marshal reads from a package.json.
type jsPackageJSON struct {
	Name       string          `json:"name"`
	Workspaces json.RawMessage `json:"workspaces"`
	Exports    json.RawMessage `json:"exports"`
	Imports    json.RawMessage `json:"imports"`
	Types      string          `json:"types"`
	Typings    string          `json:"typings"`
	Module     string          `json:"module"`
	Main       string          `json:"main"`
	Deps       [4]map[string]string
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
		if path.Base(f) == "package.json" && !hasSegment(f, "node_modules") && s.modes[f] == "" {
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
		if text, ok := texts[f]; ok {
			if pj := parsePackageJSON(text); pj != nil {
				js.packages[path.Dir(f)] = pj
			}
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

// jsWorkspaceSplit splits a specifier into a workspace package and the
// subpath under it.
func (s *Snapshot) jsWorkspaceSplit(spec string) (name, dir, sub string, ok bool) {
	parts := strings.Split(spec, "/")
	n := 1
	if strings.HasPrefix(spec, "@") {
		n = 2
	}
	if len(parts) < n {
		return "", "", "", false
	}
	name = strings.Join(parts[:n], "/")
	dir, ok = s.js.workspace[name]
	return name, dir, strings.Join(parts[n:], "/"), ok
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

var buildOutputPrefix = regexp.MustCompile(`^(\./)?(dist|lib|build|out|esm|cjs)/`)

// jsWorkspace resolves an import of a workspace package by name. registry
// reports a pnpm package that installs the published copy, not the
// workspace one.
func (s *Snapshot) jsWorkspace(file, spec string) (target string, member, registry bool) {
	name, dir, sub, ok := s.jsWorkspaceSplit(spec)
	if !ok {
		return "", false, false
	}
	self := file == dir || strings.HasPrefix(file, dir+"/") || dir == "."
	if dep, declared := s.jsDeclaredDep(file, name); !self && s.js.pnpm && declared && !strings.HasPrefix(dep, "workspace:") {
		return "", true, true
	}
	if sub != "" {
		if t, ok := s.jsFile(path.Join(dir, sub)); ok {
			return t, true, false
		}
		if t, ok := s.jsFile(path.Join(dir, "src", sub)); ok {
			return t, true, false
		}
		return "", true, false
	}
	pj := s.js.packages[dir]
	var cands []string
	if pj != nil {
		exp := jsExportsRoot(pj.Exports)
		var push func(e any)
		push = func(e any) {
			switch v := e.(type) {
			case string:
				cands = append(cands, v)
			case map[string]any:
				for _, k := range []string{"types", "import", "require", "default", "node"} {
					push(v[k])
				}
			}
		}
		push(exp)
		for _, c := range []string{pj.Types, pj.Typings, pj.Module, pj.Main} {
			if c != "" {
				cands = append(cands, c)
			}
		}
	}
	for _, c := range cands {
		for _, v := range []string{c, buildOutputPrefix.ReplaceAllString(c, "${1}src/")} {
			if t, ok := s.jsFile(path.Join(dir, v)); ok {
				return t, true, false
			}
		}
	}
	for _, v := range []string{"index", "src/index"} {
		if t, ok := s.jsFile(path.Join(dir, v)); ok {
			return t, true, false
		}
	}
	return "", true, false
}

// jsExportsRoot is the "." entry of a package.json "exports" field.
func jsExportsRoot(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	if m, ok := v.(map[string]any); ok {
		if root, ok := m["."]; ok {
			return root
		}
	}
	return v
}
