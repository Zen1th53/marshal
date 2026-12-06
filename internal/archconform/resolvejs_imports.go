package archconform

import (
	"bytes"
	"encoding/json"
	"path"
	"strings"
)

// jsOrdered is a JSON value whose objects keep their key order, which
// decides the condition a package.json "imports" entry picks.
type jsOrdered struct {
	str  *string
	keys []string
	vals []*jsOrdered
	list []*jsOrdered
}

func decodeOrdered(raw json.RawMessage) *jsOrdered {
	if len(raw) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	v, err := readOrdered(dec)
	if err != nil {
		return nil
	}
	return v
}

func readOrdered(dec *json.Decoder) (*jsOrdered, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case string:
		return &jsOrdered{str: &t}, nil
	case json.Delim:
		v := &jsOrdered{}
		if t == '{' {
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				val, err := readOrdered(dec)
				if err != nil {
					return nil, err
				}
				key, _ := k.(string)
				v.keys, v.vals = append(v.keys, key), append(v.vals, val)
			}
		} else {
			for dec.More() {
				val, err := readOrdered(dec)
				if err != nil {
					return nil, err
				}
				v.list = append(v.list, val)
			}
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return v, nil
	}
	return &jsOrdered{}, nil
}

// jsImportsMap resolves a "#name" specifier through the "imports" field of
// the nearest package.json above the importing file. matched reports that
// the field has an entry for it.
func (s *Snapshot) jsImportsMap(file, spec, kind string) (target string, matched, ok bool) {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if pj := s.js.packages[dir]; pj != nil {
			imports := decodeOrdered(pj.Imports)
			if imports == nil || len(imports.keys) == 0 {
				return "", false, false
			}
			entry, star, found := orderedMatch(imports, spec)
			if !found {
				return "", false, false
			}
			conditions := map[string]bool{"types": true, "import": true, "require": true, "default": true, "node": kind != "bundler"}
			for _, t := range orderedTargets(entry, conditions) {
				t = strings.ReplaceAll(t, "*", star)
				if !strings.HasPrefix(t, "./") {
					continue
				}
				if got, ok := s.jsFile(path.Join(dir, t)); ok {
					return got, true, true
				}
			}
			return "", true, false
		}
		if dir == "." || dir == "/" || dir == "" {
			return "", false, false
		}
	}
}

// orderedMatch finds the entry for a key: exact, else the pattern with the
// longest prefix before its "*".
func orderedMatch(m *jsOrdered, spec string) (*jsOrdered, string, bool) {
	for i, k := range m.keys {
		if k == spec && !strings.Contains(k, "*") {
			return m.vals[i], "", true
		}
	}
	best, bestLen, star := -1, -1, ""
	for i, k := range m.keys {
		prefix, suffix, wild := strings.Cut(k, "*")
		if wild && len(spec) >= len(prefix)+len(suffix) && strings.HasPrefix(spec, prefix) && strings.HasSuffix(spec, suffix) && len(prefix) > bestLen {
			best, bestLen, star = i, len(prefix), spec[len(prefix):len(spec)-len(suffix)]
		}
	}
	if best < 0 {
		return nil, "", false
	}
	return m.vals[best], star, true
}

// orderedTargets lists the target strings of an entry: the first condition
// in key order that applies wins; an array is tried in order.
func orderedTargets(v *jsOrdered, conditions map[string]bool) []string {
	switch {
	case v == nil:
		return nil
	case v.str != nil:
		return []string{*v.str}
	case len(v.list) > 0:
		var out []string
		for _, x := range v.list {
			out = append(out, orderedTargets(x, conditions)...)
		}
		return out
	}
	for i, k := range v.keys {
		if conditions[k] {
			if got := orderedTargets(v.vals[i], conditions); len(got) > 0 {
				return got
			}
		}
	}
	return nil
}
