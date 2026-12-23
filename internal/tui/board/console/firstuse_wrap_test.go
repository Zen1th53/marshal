package console

import (
	"strings"
	"testing"

	"github.com/rivo/uniseg"
)

// A command of several words is broken between its words on a narrow terminal,
// and Copy takes it whole.
func TestFirstUseLongInstallCommandAt40Columns(t *testing.T) {
	const command = "git -c http.version=HTTP/1.1 clone https://example.com/a/b && ./b/install.sh --yes"
	b, v, a := firstUseFixture()
	var c FirstUseCard
	c.Update(b, firstUseSetup(true))
	c.data.Guidance.CopyCommand = command
	copied := ""
	a.Copy = func(s string) (bool, error) { copied = s; return true, nil }
	v.Cols, v.Rows = 40, 40
	var shown []string
	started := false
	for _, line := range c.Render(v, a) {
		if uniseg.StringWidth(line) != v.Cols {
			t.Fatalf("not %d cells: %q", v.Cols, line)
		}
		text := strings.TrimSpace(strings.Trim(strings.TrimSpace(line), "│|"))
		if strings.HasPrefix(text, "$ ") {
			started = true
		}
		if started && len(strings.Join(shown, " ")) < len("$ "+command) {
			shown = append(shown, strings.TrimSpace(strings.TrimSuffix(text, "c copy")))
		}
	}
	if len(shown) < 3 || strings.Join(shown, " ") != "$ "+command {
		t.Fatalf("the command reads %q", shown)
	}
	job, ok := c.Key(v, 'c', a)
	if !ok || job == nil {
		t.Fatal("c does not copy")
	}
	if job(t.Context()); copied != command {
		t.Fatalf("copied %q", copied)
	}
}
