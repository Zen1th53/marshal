package script

import (
	"bytes"
	"context"
	"encoding/json"
	"path"
	"slices"
	"sort"
	"strings"
)

// resolver knows the project's files and how their settings name them.
type resolver struct {
	files    map[string]bool
	folders  map[string]bool
	settings map[string][]*config // by folder: tsconfig.json first
	packages map[string]*manifest // by folder
	named    map[string][]string  // a package's name to its folders
}

// config is what a tsconfig or jsconfig file says about names.
type config struct {
	Extends json.RawMessage `json:"extends"`
	Options struct {
		Resolution string              `json:"moduleResolution"`
		Base       *string             `json:"baseUrl"`
		Paths      map[string][]string `json:"paths"`
	} `json:"compilerOptions"`

	resolution    string
	incomplete    bool
	defaultConfig bool
	folder        string // where the file is
	base          string // the folder of baseUrl
	based         bool   // there is a baseUrl
	paths         map[string][]string
	from          string // the folder that paths begin at without a baseUrl
	done          bool
}

// manifest is what a package.json says about names.
type manifest struct {
	Dependencies map[string]string `json:"dependencies"`
	Dev          map[string]string `json:"devDependencies"`
	Peer         map[string]string `json:"peerDependencies"`
	Optional     map[string]string `json:"optionalDependencies"`
	Name         string            `json:"name"`
	Main         string            `json:"main"`
	Module       string            `json:"module"`
	Types        string            `json:"types"`
	Typings      string            `json:"typings"`
	Source       string            `json:"source"`
	Svelte       string            `json:"svelte"`
	Exports      json.RawMessage   `json:"exports"`
	Imports      json.RawMessage   `json:"imports"`
}

func (m *manifest) entries() []string {
	return slices.DeleteFunc([]string{m.Source, m.Svelte, m.Types, m.Typings, m.Module, m.Main}, func(e string) bool { return e == "" })
}

// settle reads the settings files.
func settle(ctx context.Context, paths []string, read Reader) (*resolver, error) {
	r := &resolver{files: map[string]bool{}, folders: map[string]bool{".": true},
		settings: map[string][]*config{}, packages: map[string]*manifest{}, named: map[string][]string{}}
	var asked []string
	for _, p := range paths {
		r.files[p] = true
		for d := path.Dir(p); !r.folders[d]; d = path.Dir(d) {
			r.folders[d] = true
		}
		if base := path.Base(p); base == "package.json" || isConfig(base) {
			asked = append(asked, p)
		}
	}
	configs := map[string]*config{}
	for len(asked) > 0 { // a config may extend one that has any name
		var next []string
		err := read(ctx, asked, func(p string, data []byte, problem string) {
			if problem != "" {
				return
			}
			if path.Base(p) == "package.json" {
				m := &manifest{}
				_ = json.Unmarshal(data, m) // what can be read counts
				r.packages[path.Dir(p)] = m
				if m.Name != "" {
					r.named[m.Name] = append(r.named[m.Name], path.Dir(p))
				}
				return
			}
			c := &config{}
			_ = json.Unmarshal(plainJSON(data), c)
			c.folder = path.Dir(p)
			c.defaultConfig = path.Base(p) == "tsconfig.json" || path.Base(p) == "jsconfig.json"
			configs[p] = c
			parents := r.extended(c)
			c.incomplete = len(c.Extends) > 0 && len(parents) == 0
			next = append(next, parents...)
		})
		if err != nil {
			return nil, err
		}
		slices.Sort(next)
		asked = slices.DeleteFunc(slices.Compact(next), func(p string) bool { return configs[p] != nil })
	}
	var names []string
	for p, c := range configs {
		r.inherit(c, configs, 0)
		if isConfig(path.Base(p)) {
			names = append(names, p)
		}
	}
	sort.Slice(names, func(i, j int) bool {
		if a, b := path.Base(names[i]) == "tsconfig.json", path.Base(names[j]) == "tsconfig.json"; a != b {
			return a
		}
		return names[i] < names[j]
	})
	for _, p := range names {
		r.settings[path.Dir(p)] = append(r.settings[path.Dir(p)], configs[p])
	}
	return r, nil
}

func isConfig(base string) bool {
	return (strings.HasPrefix(base, "tsconfig") || strings.HasPrefix(base, "jsconfig")) && strings.HasSuffix(base, ".json")
}

// extended lists the files of the project that a config extends. An installed one
// names nothing in this project.
func (r *resolver) extended(c *config) []string {
	var names []string
	var one string
	if json.Unmarshal(c.Extends, &one) == nil {
		names = []string{one}
	} else {
		_ = json.Unmarshal(c.Extends, &names)
	}
	var out []string
	for _, n := range names {
		p := path.Join(c.folder, n)
		if !r.files[p] {
			p += ".json"
		}
		if relative(n) && r.files[p] {
			out = append(out, p)
		}
	}
	return out
}

// inherit takes over what the extended configs say and this one does not.
func (r *resolver) inherit(c *config, all map[string]*config, depth int) {
	if c.done || depth > 20 { // they may extend each other in a circle
		return
	}
	for _, p := range r.extended(c) {
		if from := all[p]; from != nil && from != c {
			r.inherit(from, all, depth+1)
			c.incomplete = c.incomplete || from.incomplete
			if from.resolution != "" {
				c.resolution = from.resolution
			}
			if from.based {
				c.base, c.based = from.base, true
			}
			if from.paths != nil {
				c.paths, c.from = from.paths, from.from
			}
		}
	}
	if c.Options.Resolution != "" {
		c.resolution = strings.ToLower(c.Options.Resolution)
	}
	if c.Options.Base != nil {
		c.base, c.based = path.Join(c.folder, *c.Options.Base), true
	}
	if c.Options.Paths != nil {
		c.paths, c.from = c.Options.Paths, c.folder
	}
	c.done = true
}

// plainJSON blanks comments and trailing commas.
func plainJSON(data []byte) []byte {
	b := bytes.Clone(data)
	inside, comma := false, -1
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case inside && c == '\\':
			i++
		case c == '"':
			inside, comma = !inside, -1
		case inside || space(c):
		case c == '/' && i+1 < len(b) && (b[i+1] == '/' || b[i+1] == '*'):
			end := "\n"
			if b[i+1] == '*' {
				end = "*/"
			}
			stop := len(b)
			if n := bytes.Index(b[i+2:], []byte(end)); n >= 0 {
				stop = i + 2 + n + len(end)
			}
			blank(b, i, stop)
			i = stop - 1
		case c == ',':
			comma = i
		default:
			if (c == '}' || c == ']') && comma >= 0 {
				b[comma] = ' '
			}
			comma = -1
		}
	}
	return b
}

// places lists, in their order, all places that an "exports" or "imports" table
// gives a name. An empty mode keeps every branch for boundary checks.
func places(table json.RawMessage, key string, mode conditions) (out []string, found bool) {
	if len(table) == 0 {
		return nil, false
	}
	star := ""
	var rows map[string]json.RawMessage
	if json.Unmarshal(table, &rows) == nil {
		best := ""
		for k := range rows {
			if !strings.HasPrefix(k, ".") && !strings.HasPrefix(k, "#") {
				best = "" // conditions, not names
				break
			}
			if s, ok := fits(k, key); ok && (k == key || best != key && moreSpecific(k, best)) {
				best, star = k, s
			}
		}
		if best != "" {
			table = rows[best]
		} else if key != "." {
			return nil, false
		}
	} else if key != "." {
		return nil, false
	}
	collect(table, mode, func(p string) { out = append(out, strings.ReplaceAll(p, "*", star)) })
	return out, true
}

// Export patterns prefer the longest prefix before the star, then
// the longest suffix. Exact keys are handled before comparing patterns.
func moreSpecific(pattern, best string) bool {
	a, b := strings.IndexByte(pattern, '*'), strings.IndexByte(best, '*')
	return a > b || a == b && len(pattern) > len(best)
}

func (mode conditions) accepts(key string) bool {
	if mode.kind == "" || key == mode.kind || key == "default" || key == "types" {
		return true
	}
	return key == "node" && !mode.bundler || mode.sources && (key == "source" || key == "development" || key == "svelte")
}

// collect visits the texts of a table that are no keys.
func collect(table json.RawMessage, mode conditions, visit func(string)) {
	in := json.NewDecoder(bytes.NewReader(table))
	var value func() bool
	value = func() bool {
		t, err := in.Token()
		if err != nil {
			return false
		}
		switch t := t.(type) {
		case string:
			visit(t)
		case json.Delim:
			for in.More() {
				if t == '{' {
					key, err := in.Token()
					if err != nil {
						return false
					}
					if !mode.accepts(key.(string)) {
						var skip json.RawMessage
						if in.Decode(&skip) != nil {
							return false
						}
						continue
					}
				}
				if !value() {
					return false
				}
			}
			_, err = in.Token()
		}
		return err == nil
	}
	value()
}

// fits matches a name with a pattern that may have one star, and returns what the
// star stands for.
func fits(pattern, name string) (string, bool) {
	before, after, wild := strings.Cut(pattern, "*")
	if !wild {
		return "", pattern == name
	}
	if len(name) < len(before)+len(after) || !strings.HasPrefix(name, before) || !strings.HasSuffix(name, after) {
		return "", false
	}
	return name[len(before) : len(name)-len(after)], true
}
