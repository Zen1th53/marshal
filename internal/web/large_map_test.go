package web_test

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// largeMap is a map as large as that of a real project: 43 parts, 12 of them on top, in 5 areas, and
// 328 lines. Its levels come as Marshal gives them: a line ends at the parts of the level in which
// its ends lie, so many lines join the same two parts there.
func largeMap(t *testing.T, accepted bool) func(web.MapLook) (web.Drawing, error) {
	t.Helper()
	text, err := os.ReadFile("testdata/maps/large.json")
	if err != nil {
		t.Fatal(err)
	}
	var whole struct {
		Parts []struct {
			ID, Name, Parent string
			Files            int
		}
		Lines [][2]string
		Areas []struct {
			Name  string
			Parts []string
		}
	}
	if err := json.Unmarshal(text, &whole); err != nil {
		t.Fatal(err)
	}
	parent := map[string]string{}
	for _, p := range whole.Parts {
		parent[p.ID] = p.Parent
	}
	return func(l web.MapLook) (web.Drawing, error) {
		d := web.Drawing{Revision: 1, Digest: "large", Accepted: accepted}
		on := func(id string) string {
			for ; id != "" && parent[id] != l.Inside; id = parent[id] {
			}
			return id
		}
		for _, p := range whole.Parts {
			if p.Parent != l.Inside {
				continue
			}
			box := web.MapBox{ID: p.ID, Name: p.Name, Files: p.Files, Does: "What " + p.Name + " is for, in one sentence."}
			for _, in := range whole.Parts {
				if in.Parent == p.ID {
					box.Files += in.Files
					box.Inner++
				}
			}
			d.Parts = append(d.Parts, box)
		}
		for _, x := range whole.Lines {
			if from, to := on(x[0]), on(x[1]); from != "" && to != "" && from != to {
				d.Lines = append(d.Lines, web.MapLine{ID: x[0] + ">" + x[1], From: from, To: to, Label: "uses " + x[1] + ".Open, " + x[1] + ".Read"})
			}
		}
		for _, a := range whole.Areas {
			one := web.MapArea{ID: a.Name, Name: a.Name}
			for _, id := range a.Parts {
				if parent[id] == l.Inside && slices.ContainsFunc(d.Parts, func(b web.MapBox) bool { return b.ID == id }) {
					one.Parts = append(one.Parts, id)
				}
			}
			if len(one.Parts) > 0 {
				d.Areas = append(d.Areas, one)
			}
		}
		return d, nil
	}
}
