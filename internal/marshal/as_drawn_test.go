package marshal

import (
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// The answers of a real engine about the parts of a project were nearly right: it named lines
// that the code does not have, forgot files, and put a part inside another one. All the same a
// map is drawn, with each file in it and with exactly the links of the code; and the study of the
// tree comes to its end in the same way.
func TestMapFromAnAnswerWithMistakes(t *testing.T) {
	w := plant(t, map[string]string{
		"cli/main.js":              "import '../runner/run.js'\n",
		"runner/run.js":            "import './scheduler/plan.js'\n",
		"runner/scheduler/plan.js": "export const plan = []\n",
		"tests/run.test.js":        "import '../runner/run.js'\n",
		"packaging/pack.js":        "export const pack = 1\n",
		"tools/clean.js":           "import '../cli/main.js'\n", // these two are forgotten
		"setup.js":                 "export const setup = 1\n",
	})
	t.Setenv("MARSHAL_PLAYED_ENGINE", draws(t, map[string]string{
		"cli": "cli/", "runner": "runner/", "scheduler": "runner/scheduler/", "tests": "tests/", "packaging": "packaging/",
	}, `{"from":"tests","to":"cli","label":"runs the commands"}`, `{"from":"packaging","to":"cli","label":"packs it"}`,
		`{"from":"runner","to":"packaging","label":"starts it"}`))
	w.restart()
	right := func(s sheet) {
		t.Helper()
		files := 0
		for _, p := range s.Parts {
			files += p.File_count
		}
		lines, stated := s.drawn()
		var known []string
		for _, l := range lines {
			if slices.Contains([]string{"cli>runner", "runner>scheduler", "tests>runner"}, l) {
				known = append(known, l)
			}
		}
		if files != 7 || len(stated) != 0 || len(known) != 3 || len(lines) != 4 {
			t.Fatalf("%d files, by the code %v, only named %v: %+v", files, lines, stated, s.Parts)
		}
	}
	w.onMap("create", nil)
	right(w.sheet("the map", func(s sheet) bool { return len(s.Parts) >= 5 }))
	s := w.study()
	if s.Study.Proposal.Summary == "" || s.Study.Proposal.Choice == "" {
		t.Fatalf("nothing is proposed: %+v", s.Study)
	}
	w.click(s, "choose", map[string]any{"choice": s.Study.Proposal.Choice})
	w.tree("the choice", func(s web.TreeState) bool { return s.Chosen != "" })
	right(w.sheet("the map after the study", func(s sheet) bool { return len(s.Parts) >= 5 }))
}

// A project that was studied before can be studied again, and when the user stops that, the
// conversation offers it once more. What was chosen is said with the proposal at once.
func TestStudyIsStoppedAgain(t *testing.T) {
	w := plant(t, tangled)
	s := w.study()
	before := s.Study.Proposal.Summary
	w.click(s, "choose", map[string]any{"choice": s.Study.Proposal.Leave})
	s = w.tree("the choice", func(s web.TreeState) bool { return s.Chosen != "" && !s.Offer.Show })
	if s.Study.Proposal.Summary == before {
		t.Fatalf("the choice changed nothing of %q", before)
	}
	w.click(s, "study", nil)
	w.click(w.tree("the second study", func(s web.TreeState) bool { return s.Running && s.Progress != "" }), "stop", nil)
	s = w.tree("the offer to study again", func(s web.TreeState) bool { return !s.Running && s.Offer.Show })
	if s.Offer.Study != "Study again" || s.Offer.Later == "" || s.Study == nil {
		t.Fatalf("%+v", s)
	}
	w.click(s, "study", nil)
	w.tree("the third study", func(s web.TreeState) bool { return !s.Running && !s.Offer.Show && s.Study != nil })
}
