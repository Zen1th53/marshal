package script

import (
	"context"
	"encoding/json"
	"path"
	"regexp"
	"strings"
)

var (
	scriptSource = regexp.MustCompile(`(?i)<script\b[^>]*\ssrc\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>]+))`)
	customLoad   = regexp.MustCompile(`\b(?:import\s*\.\s*meta\s*\.\s*glob\w*|require\s*\.\s*context|module\s*\.\s*require|System\s*\.\s*import)\s*\(`)
)

// Imports reads every script site before the map groups uses by destination.
func Imports(paths []string, data map[string]string, read Reader, emit func(string, int, string, string, string)) {
	r, err := settle(context.Background(), paths, read)
	if err != nil {
		emit(".", 0, "script settings", "", "")
		return
	}
	for _, file := range paths {
		if base := path.Base(file); base == "package.json" || isConfig(base) {
			if !json.Valid(plainJSON([]byte(data[file]))) {
				emit(file, 0, "script settings", "", "")
			}
		}
		ext := path.Ext(file)
		if !endings[ext] {
			continue
		}
		text := data[file]
		masked, whole := mask(ext, text)
		if !whole {
			emit(file, 0, "script imports", "", "")
		}
		found := sites(file, text, masked)
		if ext == ".vue" || ext == ".svelte" {
			for _, m := range scriptSource.FindAllStringSubmatchIndex(text, -1) {
				for i := 2; i < len(m); i += 2 {
					if m[i] >= 0 {
						found = append(found, site{line: 1 + strings.Count(text[:m[i]], "\n"), spec: text[m[i]:m[i+1]]})
					}
				}
			}
		}
		for _, m := range customLoad.FindAllStringIndex(masked, -1) {
			emit(file, 1+strings.Count(text[:m[0]], "\n"), "custom loader", "", "")
		}
		for _, s := range found {
			spec, _, _ := strings.Cut(s.spec, "?")
			if s.computed || strings.Contains(spec, "!") || spec == "" {
				emit(file, s.line, s.spec, "", "")
				continue
			}
			targets, external := r.targets(file, spec)
			if external {
				emit(file, s.line, s.spec, "", spec)
			}
			for _, target := range targets {
				folder := ""
				if target != "" {
					folder = path.Dir(target)
				}
				emit(file, s.line, s.spec, folder, "")
			}
		}
	}
}

// Keep all conditional destinations. An empty destination is unresolved.
// Built-ins need neither a local destination nor a dependency declaration.
func (r *resolver) targets(file, spec string) ([]string, bool) {
	dir := path.Dir(file)
	scope, own := r.scope(dir)
	if relative(spec) {
		return []string{r.probe(path.Join(dir, spec))}, false
	}
	if strings.HasPrefix(spec, "/") {
		return []string{r.probe(path.Join(scope, spec))}, false
	}
	if n, ok := strings.CutPrefix(spec, "node:"); ok {
		first, _, _ := strings.Cut(n, "/")
		if builtIn[first] {
			return nil, false
		}
	}
	if strings.Contains(spec, ":") {
		return []string{""}, false
	}
	var targets []string
	for d := dir; ; d = path.Dir(d) {
		for _, c := range r.settings[d] {
			if to, alias := r.byConfig(c, spec); to != "" || alias {
				targets = append(targets, to)
			}
		}
		if d == "." {
			break
		}
	}
	if len(targets) > 0 {
		return targets, false
	}
	if strings.HasPrefix(spec, "#") {
		if own != nil {
			entries, _ := places(own.Imports, spec)
			for _, p := range entries {
				target := ""
				if relative(p) {
					target = r.probe(path.Join(scope, p))
				}
				targets = append(targets, target)
			}
		}
		if len(targets) == 0 {
			targets = append(targets, "")
		}
		return targets, false
	}
	for _, alias := range usual {
		if rest, ok := strings.CutPrefix(spec, alias.begin); ok {
			for _, base := range alias.in {
				if to := r.probe(path.Join(scope, base, rest)); to != "" {
					targets = append(targets, to)
				}
			}
			if len(targets) == 0 {
				targets = append(targets, "")
			}
			return targets, false
		}
	}
	name, inner, _ := strings.Cut(spec, "/")
	if strings.HasPrefix(name, "@") {
		pkg, rest, _ := strings.Cut(inner, "/")
		name += "/" + pkg
		inner = rest
	}
	if builtIn[name] {
		return nil, false
	}
	for _, d := range r.named[name] {
		key := "."
		if inner != "" {
			key = "./" + inner
		}
		entries, ok := places(r.packages[d].Exports, key)
		if !ok && inner == "" {
			entries = r.packages[d].entries()
		}
		if len(entries) == 0 {
			to := r.inPackage(d, inner)
			if to == path.Join(d, "package.json") {
				to = ""
			}
			targets = append(targets, to)
		}
		for _, entry := range entries {
			targets = append(targets, r.probe(path.Join(d, entry)))
		}
	}
	return targets, len(targets) == 0
}
