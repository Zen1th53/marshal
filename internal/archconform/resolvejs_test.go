package archconform

import "testing"

// jsTargets extracts one file of an in-memory tree and returns each import
// site's spec mapped to what it resolved to.
func jsTargets(t *testing.T, files map[string]string, file string) map[string]string {
	t.Helper()
	snap, err := NewSnapshot(memoryTree(files))
	if err != nil {
		t.Fatal(err)
	}
	facts := snap.ExtractFile(file, files[file], ExtractOptions{})
	out := map[string]string{}
	for _, im := range facts.Imports {
		switch {
		case im.Target != "":
			out[im.Spec] = im.Target
		case im.Unknown != "":
			out[im.Spec] = "?" + im.Unknown
		case im.External:
			out[im.Spec] = "external"
		default:
			out[im.Spec] = "-"
		}
	}
	return out
}

func wantTargets(t *testing.T, got, want map[string]string) {
	t.Helper()
	for spec, w := range want {
		if got[spec] != w {
			t.Errorf("%s -> %q, want %q (all: %v)", spec, got[spec], w, got)
		}
	}
}

// require('..') and require('.') name a directory relative to the file.
func TestJSBareDotSpecifier(t *testing.T) {
	files := map[string]string{
		"index.js":         "module.exports = 1\n",
		"lib/index.js":     "module.exports = 2\n",
		"test/app.js":      "const e = require('..')\n",
		"lib/sub/x.js":     "const a = require('.')\nconst b = require('..')\n",
		"lib/sub/index.js": "",
	}
	wantTargets(t, jsTargets(t, files, "test/app.js"), map[string]string{"..": "index.js"})
	wantTargets(t, jsTargets(t, files, "lib/sub/x.js"), map[string]string{".": "lib/sub/index.js", "..": "lib/index.js"})
}
