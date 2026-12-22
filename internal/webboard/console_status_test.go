package webboard

import (
	"os/exec"
	"strings"
	"testing"
)

func TestConsoleStatus(t *testing.T) {
	for path, mime := range map[string]string{
		"/console-status.js":  "text/javascript; charset=utf-8",
		"/console-status.css": "text/css; charset=utf-8",
	} {
		asset := static[path]
		data, err := pageFS.ReadFile(asset.name)
		if err != nil || asset.contentType != mime || asset.name != "page"+path {
			t.Fatalf("status asset %s: %+v, %v", path, asset, err)
		}
		for _, bad := range []string{"@import", "url(", "innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function", "localStorage", "fetch("} {
			if strings.Contains(string(data), bad) {
				t.Errorf("%s contains %q", path, bad)
			}
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-status.cjs").CombinedOutput(); err != nil {
		t.Fatalf("Console status: %v\n%s", err, out)
	}
}
