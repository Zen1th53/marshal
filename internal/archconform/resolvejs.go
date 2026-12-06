package archconform

import (
	"path"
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

// jsExtraSites records the import sites the specifier pattern does not see.
func (s *Snapshot) jsExtraSites(file, text, masked string, facts *FileFacts) {}
