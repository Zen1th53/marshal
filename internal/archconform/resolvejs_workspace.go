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
	Version          string          `json:"version"`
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
	js.workspaceDirs = map[string]bool{}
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
	for _, f := range []string{"lerna.json", "pnpm-workspace.yaml", ".npmrc", "pnpm-lock.yaml"} {
		if s.isFile[f] {
			extra = append(extra, f)
		}
	}
	texts, err := readAll(s.read, append(extra, manifests...))
	if err != nil {
		return err
	}
	for _, f := range manifests {
		js.packages[path.Dir(f)] = nil
		if s.modes[f] == "" {
			js.packages[path.Dir(f)] = parsePackageJSON(texts[f])
		}
	}
	s.indexJSPackageScopes()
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
	if s.isFile["pnpm-workspace.yaml"] {
		js.pnpm = true
		globs = s.jsPNPMConfig(texts)
		js.workspaceDirs["."] = true
	}
	var include, exclude []*regexp.Regexp
	for _, g := range globs {
		if strings.ContainsAny(g, "[]{}()") {
			js.workspaceIncomplete = true
			continue
		}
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
		if !js.workspaceDirs[dir] && (!matches(dir, include) || matches(dir, exclude)) {
			continue
		}
		js.workspaceDirs[dir] = true
		if pj == nil || pj.Name == "" {
			continue
		}
		if _, dup := js.workspace[pj.Name]; dup {
			js.workspace[pj.Name] = ""
		} else {
			js.workspace[pj.Name] = dir
		}
	}
	return nil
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

// indexJSPackageScopes memoizes package boundaries, including unread manifests.
func (s *Snapshot) indexJSPackageScopes() {
	scopes := map[string]string{}
	var nearest func(string) string
	nearest = func(dir string) string {
		if scope, known := scopes[dir]; known {
			return scope
		}
		scope := ""
		if _, manifest := s.js.packages[dir]; manifest {
			scope = dir
		} else if dir != "." && path.Base(dir) != "node_modules" {
			scope = nearest(path.Dir(dir))
		}
		scopes[dir] = scope
		return scope
	}
	for dir := range s.isDir {
		nearest(dir)
	}
	s.js.packageScopes = scopes
}

func (s *Snapshot) jsPackageScope(dir string) (string, *jsPackageJSON) {
	for {
		if scope, known := s.js.packageScopes[dir]; known {
			return scope, s.js.packages[scope]
		}
		if dir == "." || dir == "" || dir == "/" || path.Base(dir) == "node_modules" {
			return "", nil
		}
		dir = path.Dir(dir)
	}
}

const ReasonWorkspaceLinkUnverified = "workspace_link_unverified"

// jsWorkspace resolves the package a workspace links by name.
func (s *Snapshot) jsWorkspace(file, name, sub string, r jsRequest) (string, string) {
	dir, member := s.js.workspace[name]
	if s.js.pnpm {
		var state jsWorkspaceLink
		dir, state = s.jsPNPMLink(path.Dir(file), name)
		switch state {
		case jsLinkUnrelated:
			return "", ""
		case jsLinkUnverified:
			return "", ReasonWorkspaceLinkUnverified
		}
	} else if !member {
		return "", ""
	}
	if dir == "" || s.js.workspaceIncomplete {
		return "", ReasonWorkspaceLinkUnverified
	}
	pj := s.js.packages[dir]
	if pj.exports != nil && r.packageExports() {
		return s.jsPackageExport(dir, pj, sub, r)
	}
	if r.kind == "classic" {
		// Classic describes the compiler lookup. A verified workspace
		// link still supplies a package, using its declared entry points.
		r.kind = "node10"
	}
	var target string
	if sub != "" {
		if jsValidPackagePath(sub) {
			target, _ = s.jsPath(path.Join(dir, sub), r)
		}
	} else {
		target, _ = s.jsDirectory(dir, r, s.js.configs[s.js.configByDir[dir]])
	}
	if pj.exports != nil {
		// Legacy TypeScript does not read exports. Its result can establish
		// an edge only when the package also exposes the same path.
		exported, reason := s.jsPackageExport(dir, pj, sub, r)
		if exported == "" {
			return "", reason
		}
		if target != exported {
			return "", ReasonUnresolvedAlias
		}
	}
	return target, ReasonWorkspaceUnbuilt
}
