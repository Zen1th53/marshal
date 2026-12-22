//go:build !governed

package driver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestCodexWorkerRulesForbidRoot(t *testing.T) {
	home, session := t.TempDir(), t.TempDir()
	if err := writeCodexWorkerTestRules(home, session, []string{"mytests", "--fast"}, home); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(session, "rules", "marshal-test-*.rules"))
	if len(files) != 1 {
		t.Fatalf("rule files %q", files)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, `prefix_rule(pattern = ["mytests","--fast"], decision = "allow")`) ||
		!strings.Contains(text, `prefix_rule(pattern = [["sudo","doas","/usr/bin/sudo",`) ||
		!strings.Contains(text, `decision = "forbidden", justification = "`+marshal.RootCommandRefusal+`")`) {
		t.Fatalf("rules:\n%s", text)
	}
}
