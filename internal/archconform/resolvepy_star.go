package archconform

import (
	"path"
	"slices"
	"strings"
)

func pyReadExportList(src string, tokens []pyToken, facts pyModuleFacts) pyExportList {
	if len(facts.bindings["__all__"]) == 0 {
		return pyExportList{}
	}
	refs := map[string]pyExportSource{}
	result := pyExportList{set: true}
	writes := 0
	for _, stmt := range facts.statements {
		if imp := stmt.imported; imp != nil && imp.from {
			for _, alias := range imp.names {
				if alias.name != "__all__" {
					continue
				}
				name := alias.binding()
				ref := pyExportSource{imp.level, imp.module}
				if len(facts.bindings[name]) == 1 {
					refs[name] = ref
				}
				if name == "__all__" {
					result = pyExportList{set: true, sources: []pyExportSource{ref}}
					writes++
				}
			}
		}
		if slices.Contains(stmt.targets, "__all__") {
			switch stmt.op {
			case '=':
				result = pyExportList{set: true}
				result.opaque = !pyExportListValue(src, tokens, stmt.value, refs, &result, 0)
			case '+':
				result.opaque = writes == 0 || result.opaque || !pyExportListValue(src, tokens, stmt.value, refs, &result, 0)
			default:
				result.opaque = true
			}
			writes++
		}
	}
	// The list can also change without rebinding the name. Subscript
	// writes and method calls on it leave its final contents unknown.
	for i, token := range tokens {
		if token.kind == pyWord && token.text(src) == "__all__" && i+1 < len(tokens) &&
			(tokens[i+1].kind == '.' || tokens[i+1].kind == '[' && pyPathMayChange(src, tokens, i)) {
			result.opaque = true
			break
		}
	}
	result.opaque = result.opaque || writes == 0 || len(facts.bindings["__all__"]) != writes
	return result
}

func pyExportListValue(src string, tokens []pyToken, expr pyArgument, refs map[string]pyExportSource, list *pyExportList, depth int) bool {
	if expr.empty() || depth >= 32 {
		return false
	}
	inner := expr.unwrapped(tokens)
	if tokens[inner.start].match == inner.end-1 && tokens[inner.start].kind == '[' {
		return pyExportEntries(src, tokens, pyArgument{inner.start + 1, inner.end - 1}, list)
	}
	if tokens[inner.start].kind == '(' && tokens[inner.start].match == inner.end-1 {
		return inner.end-inner.start == 2 // empty tuple
	}
	if pyFindToken(tokens, inner, ',') < inner.end {
		return pyExportEntries(src, tokens, inner, list)
	}
	if inner.end-inner.start == 1 {
		ref, ok := refs[pyWordAt(src, tokens, inner.start)]
		if ok {
			list.sources = append(list.sources, ref)
		}
		return ok
	}
	if pyFindToken(tokens, inner, '+') == inner.end || tokens[inner.end-1].kind == '+' {
		return false
	}
	for part := range pyParts(tokens, inner, '+') {
		if !pyExportListValue(src, tokens, part, refs, list, depth+1) {
			return false
		}
	}
	return true
}

func pyExportEntries(src string, tokens []pyToken, entries pyArgument, list *pyExportList) bool {
	for entry := range pyParts(tokens, entries, ',') {
		name, ok := pyArgumentString(src, tokens, entry)
		if !ok {
			return false
		}
		list.names = append(list.names, name)
	}
	return true
}

func (s *Snapshot) pyStarMayExport(file, name string) bool {
	// Keep repeated visits to shared export sources bounded as well as
	// the longest individual chain.
	remaining := 1024
	return s.pyCheckStarExports(file, name, 0, false, &remaining)
}

func (s *Snapshot) pyCheckStarExports(file, name string, depth int, requireAll bool, remaining *int) bool {
	e, read := s.py.exports[file]
	if !read || e.opaque || depth >= 32 || *remaining == 0 {
		return true
	}
	*remaining--
	if e.all.set {
		if e.all.opaque {
			// A computed export list still cannot obtain a missing ordinary
			// module attribute unless the module has dynamic exports.
			if e.getattr || e.names[name] || e.loaded[name] != 0 ||
				path.Base(file) == "__init__.py" && (s.py.dirs[path.Join(path.Dir(file), name)] || s.isFile[path.Join(path.Dir(file), name)+".py"]) {
				return true
			}
			for _, star := range e.stars {
				if s.pyCheckStarExports(star.target, name, depth+1, false, remaining) {
					return true
				}
			}
			return false
		}
		if slices.Contains(e.all.names, name) {
			return true
		}
		for _, source := range e.all.targets {
			if s.pyCheckStarExports(source, name, depth+1, true, remaining) {
				return true
			}
		}
		return false
	}
	if requireAll {
		return true
	}
	if strings.HasPrefix(name, "_") {
		return false
	}
	if e.names[name] || e.loaded[name] != 0 {
		return true
	}
	for _, star := range e.stars {
		if s.pyCheckStarExports(star.target, name, depth+1, false, remaining) {
			return true
		}
	}
	return false
}
