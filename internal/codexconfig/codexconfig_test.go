package codexconfig

import (
	"reflect"
	"testing"
)

// Every way to write the settings that Marshal looks for, and that the same words
// in a comment, in a text or in another table are not taken for them.
func TestParse(t *testing.T) {
	got, err := Parse(`# sandbox_mode = "danger-full-access"
"sandbox_mode" = 'read-only' # not "workspace-write"
n = 1_000.5
notes = """
sandbox_mode = "danger-full-access" \
  \u0041"""
approval_policy = { granular = { rules = true }, }
sandbox_workspace_write.network_access = true
[ sandbox_workspace_write ]
writable_roots = [
  "/a]b", # one
  'C:\x',
]
[projects."/a.b \"c"]
trust_level = "trusted"
[[hooks.x]]
sandbox_mode = "a"
[[hooks.x]]
sandbox_mode = "b"
[hooks.x.y]
z = false
`)
	want := map[string]any{
		"sandbox_mode": "read-only", "n": Bare("1_000.5"), "notes": "sandbox_mode = \"danger-full-access\" A",
		"approval_policy":         map[string]any{"granular": map[string]any{"rules": true}},
		"sandbox_workspace_write": map[string]any{"network_access": true, "writable_roots": []any{"/a]b", `C:\x`}},
		"projects":                map[string]any{`/a.b "c`: map[string]any{"trust_level": "trusted"}},
		"hooks":                   map[string]any{"x": []any{map[string]any{"sandbox_mode": "a"}, map[string]any{"sandbox_mode": "b", "y": map[string]any{"z": false}}}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v\n%#v\nwant\n%#v", err, got, want)
	}
	again, err := Parse("v=" + Format(want))
	if err != nil || !reflect.DeepEqual(again["v"], any(want)) {
		t.Errorf("written and read again: %v %#v", err, again)
	}
	for _, text := range []string{"a", "a=", "a=b", "a=1 b=2", "a=1\na=2", "a=[1", "a={b=1", `a="b`, `a="\q"`, "[a", "a=1\n[a]", "=1", "a=\"\xff\""} {
		if got, err := Parse(text); err == nil {
			t.Errorf("%q was read as %v", text, got)
		}
	}
}
