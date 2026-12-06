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
	if len(configs) == 0 || s.read == nil {
		return nil
	}
	texts, err := s.read(configs)
	if err != nil {
		return err
	}
	for _, f := range configs {
		aliases, _ := pathConfig(texts[f])
		s.js.aliases = append(s.js.aliases, aliases...)
	}
	return nil
}

// jsDirectory resolves an import of a directory to its entry file.
func (s *Snapshot) jsDirectory(dir string) (string, bool) { return s.jsIndexFile(dir) }

// jsResolve decides what one JavaScript or TypeScript specifier names.
func (s *Snapshot) jsResolve(file, dir string, site *Import) {
	spec := site.Spec
	if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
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

// jsExtraSites records the import sites the specifier pattern does not see.
func (s *Snapshot) jsExtraSites(file, text, masked string, facts *FileFacts) {}
