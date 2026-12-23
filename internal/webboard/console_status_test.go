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
	// The Board's own frames, one account per provider first, so that the
	// page is checked against the texts and times it really gets.
	var frames []Frame
	for _, several := range []bool{false, true} {
		b := limitsBoard(several)
		b.Top.Workers, b.Lanes.Max = 3, 12
		b.Plan.Done, b.Plan.Total = 2, 4
		b.Marshal.Model, b.Marshal.Effort, b.Marshal.Rate = "one", "high", new(41.6)
		b.Marshal.ContextUsed, b.Marshal.ContextWindow, b.Marshal.ContextPct = 82000, 200000, 41
		frames = append(frames, FromBoard(b))
	}
	cmd := exec.Command(node, "testdata/console-status.cjs")
	cmd.Env = append(cmd.Environ(), "STATUS_FRAMES="+wire(t, frames))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Console status: %v\n%s", err, out)
	}
}
