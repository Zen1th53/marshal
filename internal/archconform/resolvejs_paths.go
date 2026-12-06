package archconform

import (
	"path"
	"strings"
)

// jsTwin lists the source files a compiled-output specifier may name: the
// TypeScript module system writes "./x.js" for the file x.ts.
func jsTwin(p string) []string {
	switch {
	case strings.HasSuffix(p, ".js"):
		stem := strings.TrimSuffix(p, ".js")
		return []string{stem + ".ts", stem + ".tsx", stem + ".d.ts"}
	case strings.HasSuffix(p, ".jsx"):
		return []string{strings.TrimSuffix(p, ".jsx") + ".tsx"}
	case strings.HasSuffix(p, ".mjs"):
		stem := strings.TrimSuffix(p, ".mjs")
		return []string{stem + ".mts", stem + ".d.mts"}
	case strings.HasSuffix(p, ".cjs"):
		stem := strings.TrimSuffix(p, ".cjs")
		return []string{stem + ".cts", stem + ".d.cts"}
	}
	return nil
}

// jsCandidate reports whether a file was selected. Links and submodules
// block resolution because the snapshot has no verified loadable target.
func (s *Snapshot) jsCandidate(p string) (string, bool) {
	if s.isFile[p] {
		if s.modes[p] != "" {
			return "", true
		}
		return p, true
	}
	return "", false
}

var nodeFileExtensions = []string{".js", ".json", ".node"}
var tsFileExtensions = []string{".ts", ".tsx", ".d.ts", ".js", ".jsx", ".json"}

func (s *Snapshot) jsProbeFile(p string, r jsRequest, extensions bool) (string, bool) {
	if p == ".." || strings.HasPrefix(p, "../") || strings.HasPrefix(p, "/") {
		return "", false
	}
	if r.typed {
		for _, twin := range jsTwin(p) {
			if target, found := s.jsCandidate(twin); found {
				return target, true
			}
		}
	}
	if target, found := s.jsCandidate(p); found || !extensions || p == "." {
		return target, found
	}
	exts := nodeFileExtensions
	if r.typed {
		exts = tsFileExtensions
	}
	for _, ext := range exts {
		if target, found := s.jsCandidate(p + ext); found {
			return target, true
		}
	}
	return "", false
}

func (s *Snapshot) jsPath(p string, r jsRequest) (string, bool) {
	p = clean(p)
	exact := r.exact()
	if target, found := s.jsProbeFile(p, r, !exact); found {
		return target, true
	}
	if exact || r.kind == "classic" || !s.isDir[p] {
		return "", false
	}
	return s.jsDirectory(p, r, nil)
}

// jsDirectory uses legacy directory resolution. A main entry can itself
// name an index directory, but does not recurse through its package.json.
func (s *Snapshot) jsDirectory(dir string, r jsRequest, build *jsConfig) (string, bool) {
	pj, manifest := s.js.packages[dir]
	if manifest && pj == nil {
		return "", true
	}
	if pj != nil {
		entry := pj.Main
		if r.typed {
			if pj.Types != "" {
				entry = pj.Types
			} else if pj.Typings != "" {
				entry = pj.Typings
			}
		}
		if entry != "" && !strings.HasPrefix(entry, "/") {
			p := path.Join(dir, entry)
			if target, found := s.jsProbeFile(p, r, true); found {
				return target, true
			}
			if target, found := s.jsProbeFile(path.Join(p, "index"), r, true); found {
				return target, true
			}
			if target, found := s.jsOutputSource(p, build, true); found {
				return target, true
			}
		}
	}
	return s.jsProbeFile(path.Join(dir, "index"), r, true)
}

// jsMappedFile implements the compiler's local-package remapping before
// trying the package map's output path and its extension substitutions.
func (s *Snapshot) jsMappedFile(dir, relative string, r jsRequest) (string, bool) {
	p := path.Join(dir, relative)
	if r.config != nil && jsWithin(dir, r.config.dir) {
		if target, found := s.jsOutputSource(p, r.config, false); found {
			return target, true
		}
	}
	return s.jsProbeFile(p, r, false)
}

func jsWithin(dir, p string) bool {
	return p == dir || strings.HasPrefix(p, dir+"/") ||
		dir == "." && !path.IsAbs(p) && p != ".." && !strings.HasPrefix(p, "../")
}

// jsOutputSource requires repository evidence of the input and output
// directories. An output suffix also has to match a compiler emit suffix.
func (s *Snapshot) jsOutputSource(p string, c *jsConfig, build bool) (string, bool) {
	if c == nil || c.incomplete || build && c.noEmit != nil && *c.noEmit {
		return "", false
	}
	root := c.rootDir
	if root == "" && c.composite != nil && *c.composite {
		root = c.dir
	}
	if root == "" {
		return "", false
	}
	out := c.outDir
	declaration := strings.HasSuffix(p, ".d.ts") || strings.HasSuffix(p, ".d.mts") || strings.HasSuffix(p, ".d.cts")
	if build && !declaration && c.emitDeclarationOnly != nil && *c.emitDeclarationOnly {
		return "", false
	}
	if declaration && c.declarationDir != "" {
		out = c.declarationDir
	}
	if out == "" || p == out || !jsWithin(out, p) {
		return "", false
	}
	rel := p
	if out != "." {
		rel = p[len(out)+1:]
	}
	input := path.Join(root, rel)
	for _, pair := range []struct {
		output string
		inputs []string
	}{
		{".d.mts", []string{".mts"}},
		{".d.cts", []string{".cts"}},
		{".d.ts", []string{".ts", ".tsx"}},
		{".mjs", []string{".mts"}},
		{".cjs", []string{".cts"}},
		{".js", []string{".ts", ".tsx"}},
		{".jsx", []string{".tsx"}},
	} {
		stem, ok := strings.CutSuffix(input, pair.output)
		if !ok {
			continue
		}
		inputs := pair.inputs
		if c.allowJS != nil && *c.allowJS || c.allowJS == nil && c.checkJS != nil && *c.checkJS {
			suffix := strings.TrimPrefix(pair.output, ".d")
			if declaration {
				suffix = strings.TrimSuffix(suffix, "ts") + "js"
			}
			inputs = append(append([]string(nil), inputs...), suffix)
		}
		var target string
		for _, ext := range inputs {
			input := stem + ext
			if build && !c.owns(input, false) {
				continue
			}
			if candidate, found := s.jsCandidate(input); found {
				if target != "" || candidate == "" {
					return "", true
				}
				target = candidate
			}
		}
		return target, target != ""
	}
	return "", false
}
