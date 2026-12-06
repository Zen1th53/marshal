package archconform

import (
	"go/build/constraint"
	"sort"
	"strings"
)

type goBuildMatch uint8

const (
	goBuildNo goBuildMatch = iota
	goBuildMaybe
	goBuildYes
)

type goPlatform struct {
	os, arch string
	unix     bool
}

// The GOOS/GOARCH pairs from go tool dist list. Filename suffixes also
// recognize retired targets, via goKnownOS and goKnownArch.
var goBuildPlatforms = []goPlatform{
	{"aix", "ppc64", true},
	{"android", "386", true}, {"android", "amd64", true}, {"android", "arm", true}, {"android", "arm64", true},
	{"darwin", "amd64", true}, {"darwin", "arm64", true},
	{"dragonfly", "amd64", true},
	{"freebsd", "386", true}, {"freebsd", "amd64", true}, {"freebsd", "arm", true}, {"freebsd", "arm64", true},
	{"illumos", "amd64", true},
	{"ios", "amd64", true}, {"ios", "arm64", true},
	{"js", "wasm", false},
	{"linux", "386", true}, {"linux", "amd64", true}, {"linux", "arm", true}, {"linux", "arm64", true},
	{"linux", "loong64", true}, {"linux", "mips", true}, {"linux", "mipsle", true}, {"linux", "mips64", true}, {"linux", "mips64le", true},
	{"linux", "ppc64", true}, {"linux", "ppc64le", true}, {"linux", "riscv64", true}, {"linux", "s390x", true},
	{"netbsd", "386", true}, {"netbsd", "amd64", true}, {"netbsd", "arm", true}, {"netbsd", "arm64", true},
	{"openbsd", "386", true}, {"openbsd", "amd64", true}, {"openbsd", "arm", true}, {"openbsd", "arm64", true},
	{"openbsd", "ppc64", true}, {"openbsd", "riscv64", true},
	{"plan9", "386", false}, {"plan9", "amd64", false}, {"plan9", "arm", false},
	{"solaris", "amd64", true},
	{"wasip1", "wasm", false},
	{"windows", "386", false}, {"windows", "amd64", false}, {"windows", "arm64", false},
}

type goBuildEnv struct {
	platform goPlatform
	tags     map[string]goBuildMatch
	budget   int
}

func (env *goBuildEnv) tag(name string) (goBuildMatch, string) {
	p := env.platform
	switch {
	case name == p.os || name == p.arch || name == "unix" && p.unix:
		return goBuildYes, ""
	case name == "linux" && p.os == "android", name == "darwin" && p.os == "ios", name == "solaris" && p.os == "illumos":
		return goBuildYes, ""
	case goKnownOS[name] || goKnownArch[name] || name == "unix":
		return goBuildNo, ""
	}
	if value, decided := env.tags[name]; decided {
		return value, ""
	}
	return goBuildMaybe, name
}

// eval propagates an unknown value only when changing it could change the
// result. It returns a tag whose two assignments can advance the search.
func (env *goBuildEnv) eval(expr constraint.Expr) (value goBuildMatch, tag string) {
	switch e := expr.(type) {
	case nil:
		return goBuildYes, ""
	case *constraint.TagExpr:
		return env.tag(e.Tag)
	case *constraint.NotExpr:
		value, tag := env.eval(e.X)
		return goBuildYes - value, tag
	case *constraint.AndExpr:
		left, tag := env.eval(e.X)
		if left == goBuildNo {
			return left, tag
		}
		right, other := env.eval(e.Y)
		if right < left {
			return right, other
		}
		return left, tag
	case *constraint.OrExpr:
		left, tag := env.eval(e.X)
		if left == goBuildYes {
			return left, tag
		}
		right, other := env.eval(e.Y)
		if right > left {
			return right, other
		}
		return left, tag
	}
	return goBuildMaybe, ""
}

func (env *goBuildEnv) search(expr constraint.Expr) goBuildMatch {
	value, tag := env.eval(expr)
	if value != goBuildMaybe || tag == "" || env.budget == 0 {
		return value
	}
	env.budget--
	env.tags[tag] = goBuildYes
	result := env.search(expr)
	if result != goBuildYes {
		env.tags[tag] = goBuildNo
		result = max(result, env.search(expr))
	}
	delete(env.tags, tag)
	return result
}

func goBuildOverlap(importer, target string) goBuildMatch {
	var terms []constraint.Expr
	for _, label := range []string{importer, target} {
		if label == "" {
			continue
		}
		expr, err := constraint.Parse("//go:build " + label)
		if err != nil {
			return goBuildMaybe
		}
		terms = append(terms, expr)
	}
	if len(terms) == 0 {
		return goBuildYes
	}
	expr := terms[0]
	if len(terms) == 2 {
		expr = &constraint.AndExpr{X: expr, Y: terms[1]}
	}
	// Bound the search over configurable build tags. Platform-only matches
	// continue to be decided after the search budget is exhausted.
	env := goBuildEnv{tags: map[string]goBuildMatch{}, budget: 512}
	match := goBuildNo
	for _, platform := range goBuildPlatforms {
		env.platform = platform
		match = max(match, env.search(expr))
		if match == goBuildYes {
			break
		}
	}
	return match
}

type goFileBuild struct {
	constraint string
	known      bool
}

type goPackageBuild struct {
	targets     []string
	packageName string
	unknown     bool
}

type goPackageBuildKey struct {
	dir, constraint string
}

// goPackageFiles returns the source candidates before build constraints
// are applied. Go tests are considered only for a test-only directory.
func (s *Snapshot) goPackageFiles(dir string) []string {
	files := s.goDirs[dir]
	var lib []string
	for _, f := range files {
		if !strings.HasSuffix(f, "_test.go") {
			lib = append(lib, f)
		}
	}
	if len(lib) > 0 {
		return lib
	}
	return files
}

// resolveGoBuilds records which files can share a build with each import.
// A subset check reads the required targets using the same snapshot reader.
func (s *Snapshot) resolveGoBuilds(facts map[string]*FileFacts) error {
	packages := map[string][]string{}
	missing := map[string]bool{}
	for _, one := range facts {
		if one.Language != "Go" {
			continue
		}
		for _, site := range one.Imports {
			if site.Package == "" {
				continue
			}
			if _, found := packages[site.Package]; found {
				continue
			}
			targets := s.goPackageFiles(site.Package)
			packages[site.Package] = targets
			for _, target := range targets {
				if facts[target] == nil {
					missing[target] = true
				}
			}
		}
	}
	var paths []string
	for f := range missing {
		paths = append(paths, f)
	}
	sort.Strings(paths)
	targetFacts := map[string]*FileFacts{}
	readErr := s.readSourceChunks(paths, ExtractOptions{}, targetFacts)

	byPackage := map[goPackageBuildKey]goPackageBuild{}
	byConstraint := map[[2]string]goBuildMatch{}
	for _, one := range facts {
		if one.Language != "Go" {
			continue
		}
		for i := range one.Imports {
			site := &one.Imports[i]
			if site.Package == "" {
				continue
			}
			key := goPackageBuildKey{dir: site.Package, constraint: site.Constraint}
			build, compared := byPackage[key]
			if !compared {
				for _, target := range packages[site.Package] {
					f := facts[target]
					if f == nil {
						f = targetFacts[target]
					}
					known := f != nil && f.goBuild.known
					var label string
					if known {
						label = f.goBuild.constraint
					} else {
						// The filename can rule out a target even when
						// its header could not be read.
						label, _ = goConstraint(target, "")
					}
					pair := [2]string{site.Constraint, label}
					matches, tested := byConstraint[pair]
					if !tested {
						matches = goBuildOverlap(pair[0], pair[1])
						byConstraint[pair] = matches
					}
					switch {
					case matches == goBuildYes && known:
						if len(build.targets) == 0 {
							build.packageName = f.goPackageName
						} else if build.packageName != f.goPackageName {
							build.packageName = ""
						}
						build.targets = append(build.targets, target)
					case matches != goBuildNo:
						build.unknown = true
					}
				}
				byPackage[key] = build
			}
			site.goTargets = build.targets
			switch {
			case site.goAlias != "":
				site.Names = one.goSelectors[site.goAlias]
			case !build.unknown:
				site.Names = one.goSelectors[build.packageName]
			}
			if build.unknown {
				if len(build.targets) == 0 {
					site.Package, site.Unknown = "", ReasonGoBuildUndecided
				} else {
					site.goBuildUnknown = true
				}
			}
		}
		one.goSelectors = nil
	}
	return readErr
}

// GoBuildsChanged reports whether a Go file changed the builds it can join.
// When it did, the change gate must also check its unchanged importers.
func GoBuildsChanged(before, after *Snapshot, changed []string) (bool, error) {
	var paths []string
	for _, file := range changed {
		file = clean(file)
		if language, _ := Language(file); language == "Go" &&
			before.isFile[file] && after.isFile[file] && before.scope.InScope(file) && after.scope.InScope(file) {
			paths = append(paths, file)
		}
	}
	old, next := map[string]*FileFacts{}, map[string]*FileFacts{}
	if err := before.readSourceChunks(paths, ExtractOptions{}, old); err != nil {
		return false, err
	}
	if err := after.readSourceChunks(paths, ExtractOptions{}, next); err != nil {
		return false, err
	}
	for _, f := range paths {
		if old[f].goBuild != next[f].goBuild {
			return true, nil
		}
	}
	return false, nil
}
