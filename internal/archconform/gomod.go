package archconform

import (
	"maps"
	"path"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// GoModule reads the module path from go.mod text.
func GoModule(gomod string) string { return modfile.ModulePath([]byte(gomod)) }

type goReplacement struct {
	to  module.Version
	dir string // repository-relative directory, if the replacement is local and in the tree
}

type goReplacements map[module.Version]goReplacement

func goReplaceMap(dir string, directives []*modfile.Replace) (goReplacements, bool) {
	replaces := make(goReplacements, len(directives))
	for _, r := range directives {
		if prev, ok := replaces[r.Old]; ok && prev.to != r.New {
			return nil, false
		}
		next := goReplacement{to: r.New}
		if r.New.Version == "" {
			next.dir = localGoPath(dir, r.New.Path)
		}
		replaces[r.Old] = next
	}
	return replaces, true
}

func (r goReplacements) lookup(version module.Version) (goReplacement, bool) {
	if repl, ok := r[version]; ok {
		return repl, true
	}
	repl, ok := r[module.Version{Path: version.Path}]
	return repl, ok
}

// localGoPath resolves a manifest path without any filesystem access.
func localGoPath(dir, p string) string {
	if p == "" || path.IsAbs(p) || strings.ContainsAny(p, "\\:") {
		return ""
	}
	joined := path.Join(dir, p)
	if joined == ".." || strings.HasPrefix(joined, "../") {
		return ""
	}
	return joined
}

type goMod struct {
	file     *modfile.File
	replaces goReplacements
}

type goWork struct {
	uses     []string
	replaces goReplacements
}

func parseGoMod(name, text string) *goMod {
	file, err := modfile.Parse(name, []byte(text), nil)
	if err != nil || (file.Module != nil && file.Module.Mod.Path == "") {
		return nil
	}
	replaces, ok := goReplaceMap(path.Dir(name), file.Replace)
	if !ok {
		return nil
	}
	return &goMod{file: file, replaces: replaces}
}

func parseGoWork(name, text string) *goWork {
	file, err := modfile.ParseWork(name, []byte(text), nil)
	if err != nil {
		return nil
	}
	dir := path.Dir(name)
	replaces, ok := goReplaceMap(dir, file.Replace)
	if !ok {
		return nil
	}
	work := &goWork{replaces: replaces}
	for _, use := range file.Use {
		work.uses = append(work.uses, localGoPath(dir, use.Path))
	}
	return work
}

// goModuleSet describes the module graph visible to a main module or a
// workspace. Keep the root requirements distinct from the full graph: cmd/go
// checks the roots first and only loads the dependency graph on demand.
type goModuleSet struct {
	graphIncomplete bool
	available       bool
	main            map[string]string
	work            *goWork
	replaces        []goReplacements
	roots           map[string]string
	graph           map[string]string
	excludes        map[module.Version]bool
	highest         map[string]string // candidate replacements when resolving a missing requirement
}

func (s *Snapshot) newGoModuleSet(dirs []string, work *goWork) *goModuleSet {
	set := &goModuleSet{
		main: map[string]string{}, work: work, roots: map[string]string{},
		excludes: map[module.Version]bool{}, highest: map[string]string{},
	}
	var mains []*goMod
	for _, dir := range dirs {
		mod := s.modules.mods[dir]
		if mod == nil || mod.file.Module == nil {
			return set
		}
		name := mod.file.Module.Mod.Path
		if prev, ok := set.main[name]; ok && prev != dir {
			return set
		}
		set.main[name] = dir
		mains = append(mains, mod)
		for _, ex := range mod.file.Exclude {
			set.excludes[ex.Mod] = true
		}
	}
	merged := goReplacements{}
	for _, mod := range mains {
		for old, repl := range mod.replaces {
			if _, overridden := workReplacement(work, old); overridden {
				continue
			}
			if prev, exists := merged[old]; exists && !prev.sameTarget(repl) {
				return set
			}
			merged[old] = repl
			saveGoVersion(set.highest, old)
		}
		set.replaces = append(set.replaces, mod.replaces)
		for _, req := range mod.file.Require {
			if !set.excludes[req.Mod] {
				saveGoVersion(set.roots, req.Mod)
			}
		}
	}
	if work != nil {
		for old := range work.replaces {
			if old.Version == "" && set.main[old.Path] != "" {
				return set
			}
			saveGoVersion(set.highest, old)
		}
	}
	set.available = true
	set.graph = maps.Clone(set.roots)
	set.addLocalRequirements(s.modules.mods)
	return set
}

func saveGoVersion(versions map[string]string, v module.Version) {
	if prev, exists := versions[v.Path]; !exists || semver.Compare(v.Version, prev) > 0 {
		versions[v.Path] = v.Version
	}
}

func workReplacement(work *goWork, version module.Version) (goReplacement, bool) {
	if work == nil {
		return goReplacement{}, false
	}
	return work.replaces.lookup(version)
}

func (r goReplacement) sameTarget(other goReplacement) bool {
	return r.dir == other.dir && (r.dir != "" || r.to == other.to)
}

func (set *goModuleSet) replacement(version module.Version) (goReplacement, string) {
	if repl, ok := workReplacement(set.work, version); ok {
		return repl, ""
	}
	var found goReplacement
	for _, replacements := range set.replaces {
		repl, ok := replacements.lookup(version)
		if !ok {
			continue
		}
		if found.to.Path != "" && !found.sameTarget(repl) {
			return goReplacement{}, ReasonGoModuleUnavailable
		}
		found = repl
	}
	return found, ""
}

// addLocalRequirements follows requirements whose manifests are in the tree.
// A dependency's replace and exclude directives apply only in its own build.
func (set *goModuleSet) addLocalRequirements(mods map[string]*goMod) {
	var queue []module.Version
	for p, v := range set.roots {
		queue = append(queue, module.Version{Path: p, Version: v})
	}
	seen := map[module.Version]bool{}
	for len(queue) > 0 {
		v := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if seen[v] || set.excludes[v] || set.main[v.Path] != "" {
			continue
		}
		seen[v] = true
		saveGoVersion(set.graph, v)
		repl, reason := set.replacement(v)
		if reason != "" {
			set.graphIncomplete = true
			continue
		}
		if repl.to.Path == "" || repl.to.Version != "" {
			continue
		}
		if mod := mods[repl.dir]; mod != nil {
			for _, req := range mod.file.Require {
				queue = append(queue, req.Mod)
			}
		} else {
			set.graphIncomplete = true
		}
	}
}

// goModuleSet uses the nearest workspace for modules it lists. A module
// outside that workspace has its own standalone build (GOWORK=off).
func (s *Snapshot) goModuleSet(own string) *goModuleSet {
	for dir := own; ; dir = path.Dir(dir) {
		if work, ok := s.modules.works[dir]; ok {
			if work == nil {
				return nil
			}
			for _, used := range work.uses {
				if used == own {
					return s.modules.workspace[dir]
				}
			}
			break
		}
		if dir == "." {
			break
		}
	}
	return s.modules.standalone[own]
}

// goPackage resolves an import using the main modules, selected versions,
// and applicable replacements. Other manifests are evidence of a possible
// repository dependency, even though Go does not select their directories.
func (s *Snapshot) goPackage(set *goModuleSet, spec string) (dir, reason string) {
	if err := module.CheckImportPath(spec); err != nil {
		return "", ReasonMissingTarget
	}
	if set == nil || !set.available {
		return "", ReasonGoModuleUnavailable
	}
	if spec == "C" || spec == "unsafe" {
		return "", ""
	}
	dir, reason = s.goPackageIn(set, set.roots, spec)
	if dir != "" || reason != "" {
		return dir, reason
	}
	if set.graphIncomplete {
		return "", ReasonGoModuleUnavailable
	}
	dir, reason = s.goPackageIn(set, set.graph, spec)
	if dir != "" || reason != "" {
		return dir, reason
	}

	if set.work == nil {
		dir, reason = s.goPackageFromNewRequirement(set, spec)
		if dir != "" || reason != "" {
			return dir, reason
		}
	}
	for prefix := spec; prefix != "." && prefix != "/"; prefix = path.Dir(prefix) {
		if set.main[prefix] != "" {
			return "", ReasonMissingTarget
		}
		if version := set.graph[prefix]; version != "" {
			if at, _ := s.goReplacementDir(set, module.Version{Path: prefix, Version: version}); at != "" {
				return "", ReasonMissingTarget
			}
			if repl, _ := set.replacement(module.Version{Path: prefix, Version: version}); repl.to.Version != "" {
				return "", ""
			}
		} else if version, replaced := set.highest[prefix]; replaced {
			repl, _ := set.replacement(module.Version{Path: prefix, Version: version})
			// Module mode can select a replacement when adding a requirement.
			if repl.to.Version != "" && set.work == nil {
				return "", ""
			}
			if repl.to.Path != "" && repl.to.Version == "" {
				return "", ReasonGoModuleUnselected
			}
		}
		if len(s.modules.byPath[prefix]) > 0 {
			return "", ReasonGoModuleUnselected
		}
	}
	return "", ""
}

// In -mod=mod mode, Go can add a requirement for a replaced module after
// the selected modules fail to supply the package. A selected version
// outside the repository cannot be checked for that absence.
func (s *Snapshot) goPackageFromNewRequirement(set *goModuleSet, spec string) (dir, reason string) {
	for prefix := spec; prefix != "." && prefix != "/"; prefix = path.Dir(prefix) {
		version, replaced := set.highest[prefix]
		if !replaced || set.main[prefix] != "" {
			continue
		}
		if selected := set.graph[prefix]; selected != "" {
			at, _ := s.goReplacementDir(set, module.Version{Path: prefix, Version: selected})
			if at == "" || semver.Compare(version, selected) <= 0 {
				continue
			}
		}
		at, why := s.goReplacementDir(set, module.Version{Path: prefix, Version: version})
		if why != "" {
			return "", why
		}
		if candidate := s.goPackageDir(spec, prefix, at); candidate != "" {
			return candidate, ""
		}
	}
	return "", ""
}

func (s *Snapshot) goPackageIn(set *goModuleSet, versions map[string]string, spec string) (dir, reason string) {
	possibleExternal := false
	for prefix := spec; prefix != "." && prefix != "/"; prefix = path.Dir(prefix) {
		at := set.main[prefix]
		if version := versions[prefix]; at == "" && version != "" {
			at, reason = s.goReplacementDir(set, module.Version{Path: prefix, Version: version})
			if reason != "" {
				return "", reason
			}
			possibleExternal = possibleExternal || at == ""
		}
		if candidate := s.goPackageDir(spec, prefix, at); candidate != "" {
			if dir != "" && dir != candidate {
				return "", ReasonGoModuleAmbiguous
			}
			dir = candidate
		}
	}
	if dir != "" && possibleExternal {
		return "", ReasonGoModuleUnavailable
	}
	return dir, ""
}

func (s *Snapshot) goReplacementDir(set *goModuleSet, version module.Version) (dir, reason string) {
	repl, reason := set.replacement(version)
	if reason != "" || repl.to.Path == "" || repl.to.Version != "" {
		return "", reason
	}
	if repl.dir == "" {
		return "", ReasonGoModuleUnavailable
	}
	mod, exists := s.modules.mods[repl.dir]
	if !exists {
		return "", ReasonModuleMismatch
	}
	if mod == nil {
		return "", ReasonGoModuleUnavailable
	}
	// Go uses the replaced module's import path. A local replacement's
	// manifest can omit the module directive or declare a different path.
	return repl.dir, ""
}

func (s *Snapshot) goPackageDir(spec, prefix, root string) string {
	if root == "" {
		return ""
	}
	dir := path.Join(root, strings.TrimPrefix(strings.TrimPrefix(spec, prefix), "/"))
	if len(s.goDirs[dir]) == 0 {
		return ""
	}
	for d := dir; d != root; d = path.Dir(d) {
		if s.isFile[path.Join(d, "go.mod")] {
			return ""
		}
	}
	return dir
}
