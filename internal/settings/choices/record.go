package choices

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/settings/choices/each"
)

// The typed readers check values, but encoding/json silently accepts extra,
// repeated and case-insensitive fields. A subsequent save would lose them.
type fields map[string]fields

var beginningFields = fields{"engine": nil, "engineName": nil, "model": nil, "modelName": nil, "effort": nil, "effortName": nil}
var byEngine = fields{"*": {"value": nil, "name": nil, "engine": nil}}
var shapes = map[string]fields{
	Start:   beginningFields,
	Workers: {"engine": nil, "engineName": nil, "of": {"*": beginningFields}},
	Engines: byEngine, WorkersOfEngine: byEngine, Accounts: byEngine,
	Permissions: {"*": {"mode": nil, "modeName": nil, "engineName": nil}},
	Heat:        {"off": nil, "from": nil, "until": nil, "seconds": nil},
	StatusLine:  {"id": nil, "on": nil},
}

func clean(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl) && !strings.ContainsAny(s, "\u2028\u2029")
}

func recognized(id string, data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	shape := shapes[id]
	if shape == nil {
		return true
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if id == StatusLine {
		if t, _ := d.Token(); t != json.Delim('[') {
			return false
		}
		for d.More() {
			if !shape.read(d, false) {
				return false
			}
		}
		return true // the layout reader also checks the complete array
	}
	return shape.read(d, false)
}

func (f fields) read(d *json.Decoder, nullable bool) bool {
	token, err := d.Token()
	if err != nil {
		return false
	}
	if token == nil {
		return nullable
	}
	if f == nil {
		if s, ok := token.(string); ok {
			return clean(s)
		}
		_, nested := token.(json.Delim)
		return !nested
	}
	if token != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || name == "" || !clean(name) || seen[name] {
			return false
		}
		seen[name] = true
		child, anyKey := f["*"]
		if !anyKey {
			child, ok = f[name]
			if !ok {
				return false
			}
		}
		if !child.read(d, !anyKey && name == "of") {
			return false
		}
	}
	end, _ := d.Token()
	if _, named := f["engineName"]; named {
		if _, engine := f["engine"]; engine && !seen["engine"] {
			return false
		}
	}
	return end == json.Delim('}')
}

func validEach(id string, data []byte) bool {
	for _, value := range ReadEach(data) {
		switch id {
		case Engines:
			if value != "off" {
				return false
			}
		case WorkersOfEngine:
			if value == "0" || !slices.ContainsFunc(limitOptions, func(o each.Option) bool { return o.ID == value }) {
				return false
			}
		}
	}
	return true
}
