package marshal

import (
	"strings"
	"testing"
)

// The page names the files of a part, and says in plain words which code is on the map without
// lines of its own.
func TestThePageNamesTheFilesOfAPart(t *testing.T) {
	w := plant(t, map[string]string{
		"engine/run.js":   "import '../site/page.vue'\n",
		"engine/build.sh": "echo built\n",
		"site/page.vue":   "<script>\nexport default {}\n</script>\n",
		"site/index.html": "<p>Hello</p>\n",
	})
	t.Setenv("MARSHAL_PLAYED_ENGINE", draws(t, map[string]string{"engine": "engine/", "site": "site/"}))
	w.restart()
	w.onMap("create", nil)
	s := w.sheet("the map", func(s sheet) bool { return s.named() == 2 })
	if lines, _ := s.drawn(); len(lines) != 1 || lines[0] != "engine>site" {
		t.Errorf("the script of a component is read, but the lines are %v", lines)
	}
	if said := w.p.get("/api/architecture"); !strings.Contains(said, "Lines are read from Go, JavaScript, TypeScript, Python, Vue and Svelte; 2 more code files are on the map too, without lines of their own (.html, .sh).") {
		t.Errorf("the page does not say what has no lines: %s", said)
	}
	if said := w.p.get("/api/places/map?what=files&text=site"); !strings.Contains(said, `"files":["site/index.html","site/page.vue"]`) || !strings.Contains(said, `"total":2`) {
		t.Errorf("the files of a part: %s", said)
	}
	if said := w.p.get("/api/places/map?what=files&text=cellar"); strings.Contains(said, `"files"`) || !strings.Contains(said, "no longer on the map") {
		t.Errorf("a part that is not there: %s", said)
	}
}
