package chattransport

import "testing"

func TestLastDiagnosticLineOfNode(t *testing.T) {
	for output, want := range map[string]string{
		"a.js:1\nTypeError: no\n    at x\n\nNode.js v22.1.0\n":          "TypeError: no",
		"Error [ERR_MODULE_NOT_FOUND]: no y\n  at z\n\nNode.js v22.1.0": "Error [ERR_MODULE_NOT_FOUND]: no y",
		"something else\nNode.js v22.1.0":                               "Node.js v22.1.0",
		"warning\nit failed\n":                                          "it failed",
	} {
		if got := LastDiagnosticLine(output); got != want {
			t.Errorf("%q: %q", output, got)
		}
	}
}
