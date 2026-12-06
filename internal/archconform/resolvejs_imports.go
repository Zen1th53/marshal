package archconform

import (
	"bytes"
	"encoding/json"
	"path"
	"strconv"
	"strings"
)

// jsOrdered is a JSON value whose objects keep their key order, which
// decides which package.json condition is selected.
type jsOrdered struct {
	str  *string
	kind byte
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
		return &jsOrdered{str: &t, kind: 's'}, nil
	case json.Delim:
		v := &jsOrdered{kind: byte(t)}
		if t == '{' {
			offsets := map[string]int{}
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
				if offset, exists := offsets[key]; exists {
					v.vals[offset] = val
				} else {
					offsets[key] = len(v.keys)
					v.keys, v.vals = append(v.keys, key), append(v.vals, val)
				}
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
	if tok == nil {
		return &jsOrdered{kind: 'n'}, nil
	}
	return &jsOrdered{}, nil
}

const ReasonPackageNotExported = "package_subpath_not_exported"

func (s *Snapshot) jsImportsMap(dir, spec string, r jsRequest) (string, string) {
	scope, pj := s.jsPackageScope(dir)
	if scope != "" && pj == nil {
		return "", ReasonJSPackageMetadata
	}
	if pj == nil || pj.imports == nil {
		return "", ReasonUnresolvedAlias
	}
	entry, star, found := orderedMatch(pj.imports, spec)
	if !found {
		return "", ReasonUnresolvedAlias
	}
	if !r.mappedPackages() || r.config != nil && r.config.resolveImports != nil && !*r.config.resolveImports {
		return "", ReasonUnresolvedAlias
	}
	p, status := jsPackageTarget(entry, star, r, true)
	if status != jsTargetSelected {
		return "", ReasonUnresolvedAlias
	}
	target, _ := s.jsMappedFile(scope, p, r)
	return target, ReasonUnresolvedAlias
}

func (s *Snapshot) jsPackageExport(dir string, pj *jsPackageJSON, sub string, r jsRequest) (string, string) {
	entry := pj.exports
	star := ""
	if len(entry.keys) > 0 && strings.HasPrefix(entry.keys[0], ".") {
		for _, key := range entry.keys {
			if !strings.HasPrefix(key, ".") {
				return "", ReasonUnresolvedAlias
			}
		}
		spec := "."
		if sub != "" {
			spec = "./" + sub
		}
		var found bool
		entry, star, found = orderedMatch(entry, spec)
		if !found {
			return "", ReasonPackageNotExported
		}
	} else {
		for _, key := range entry.keys {
			if strings.HasPrefix(key, ".") {
				return "", ReasonUnresolvedAlias
			}
		}
		if sub != "" {
			return "", ReasonPackageNotExported
		}
	}
	p, status := jsPackageTarget(entry, star, r, false)
	switch status {
	case jsTargetAbsent, jsTargetBlocked:
		return "", ReasonPackageNotExported
	case jsTargetInvalid, jsTargetUnverified:
		return "", ReasonUnresolvedAlias
	}
	target, found := s.jsMappedFile(dir, p, r)
	if !found {
		target, _ = s.jsOutputSource(path.Join(dir, p), s.js.configs[s.js.configByDir[dir]], true)
	}
	return target, ReasonWorkspaceUnbuilt
}

// jsValidPackagePath rejects paths whose package URL semantics cannot be
// represented by a plain path in the snapshot.
func jsValidPackagePath(p string) bool {
	if strings.ContainsAny(p, "\\%?#") {
		return false
	}
	for segment := range strings.SplitSeq(p, "/") {
		if segment == "" || segment == "." || segment == ".." || strings.EqualFold(segment, "node_modules") {
			return false
		}
	}
	return true
}

// orderedMatch finds the entry for a key: exact, else the pattern with the
// longest prefix before its "*", then the longest pattern.
func orderedMatch(m *jsOrdered, spec string) (*jsOrdered, string, bool) {
	for i, k := range m.keys {
		if k == spec && !strings.Contains(k, "*") {
			return m.vals[i], "", true
		}
	}
	best, bestLen, star := -1, -1, ""
	for i, k := range m.keys {
		prefix, suffix, wild := strings.Cut(k, "*")
		if !wild || strings.Contains(suffix, "*") || len(spec) <= len(prefix)+len(suffix) ||
			!strings.HasPrefix(spec, prefix) || !strings.HasSuffix(spec, suffix) {
			continue
		}
		if len(prefix) > bestLen || len(prefix) == bestLen && len(k) > len(m.keys[best]) {
			best, bestLen, star = i, len(prefix), spec[len(prefix):len(spec)-len(suffix)]
		}
	}
	if best < 0 {
		return nil, "", false
	}
	return m.vals[best], star, true
}

type jsTargetStatus uint8

const (
	jsTargetAbsent jsTargetStatus = iota
	jsTargetBlocked
	jsTargetInvalid
	jsTargetUnverified
	jsTargetSelected
)

// jsPackageTarget selects a target before checking the filesystem. A missing
// file at a selected path does not cause Node to try a later condition or
// array entry.
func jsPackageTarget(v *jsOrdered, star string, r jsRequest, allowExternal bool) (string, jsTargetStatus) {
	switch v.kind {
	case 's':
		t := *v.str
		if star != "" {
			t = strings.ReplaceAll(t, "*", star)
		}
		if rest, ok := strings.CutPrefix(t, "./"); ok && jsValidPackagePath(rest) {
			return t, jsTargetSelected
		}
		// An imports target may name an installed package. It can be
		// selected, but cannot be resolved here.
		if allowExternal && t != "" && !strings.HasPrefix(t, ".") && !strings.HasPrefix(t, "/") {
			return "", jsTargetUnverified
		}
		return "", jsTargetInvalid
	case 'n':
		return "", jsTargetBlocked
	case '[':
		last := jsTargetBlocked
		for _, item := range v.list {
			p, status := jsPackageTarget(item, star, r, allowExternal)
			switch status {
			case jsTargetSelected, jsTargetUnverified:
				return p, status
			case jsTargetBlocked, jsTargetInvalid:
				last = status
			}
		}
		return "", last
	case '{':
		for _, key := range v.keys {
			if n, err := strconv.ParseUint(key, 10, 32); err == nil && n < (1<<32)-1 && strconv.FormatUint(n, 10) == key {
				return "", jsTargetInvalid
			}
		}
		for i, key := range v.keys {
			if (r.typed && strings.HasPrefix(key, "types@")) ||
				(r.kind == "node" && (key == "node-addons" || key == "module-sync")) {
				return "", jsTargetUnverified
			}
			if r.condition(key) {
				if p, status := jsPackageTarget(v.vals[i], star, r, allowExternal); status != jsTargetAbsent {
					return p, status
				}
			}
		}
		return "", jsTargetAbsent
	}
	return "", jsTargetInvalid
}
