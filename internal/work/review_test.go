package work

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// A window can tell the words of a finding from the other words of a reviewer, so that it
// does not show the same finding twice.
func TestFindingsAreMarked(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	put(t, b.repo, "stray.txt", "hi\n")
	look := func(answer string, order func() <-chan Event) (rest string, found []Finding, clean bool, last Event) {
		b.says(func(folder string, _ EngineChoice) []Event {
			text := strings.ReplaceAll(answer, "FOLDER", folder)
			return []Event{{Kind: TextPiece, Text: text[:9]}, {Kind: TextPiece, Text: text[9:]}, {Kind: Finished}}
		})
		for e := range order() {
			switch {
			case e.Kind == TextPiece && e.Found == nil:
				rest += e.Text
			case e.Kind == TextPiece && len(e.Found) == 0:
				clean = true
			case e.Found != nil && e.Kind != TextPiece:
				t.Errorf("%+v", e)
			}
			found, last = append(found, e.Found...), e
		}
		return rest, found, clean, last
	}
	changes := func() <-chan Event {
		return b.ReviewChanges(ctx, Source{Kind: "folder", Title: "Mine"}, "", EngineChoice{Engine: "script"}, Mode{})
	}
	rest, found, clean, last := look("I looked.\nFinding: high | FOLDER/stray.txt:1 | `hi` is short\nFinding: low | | No test", changes)
	if last.Review == nil || len(found) != 2 || fmt.Sprint(found) != fmt.Sprint(last.Review.Findings) || found[0] != (Finding{"stray.txt:1", "hi is short", "high"}) || rest != "I looked.\n" || clean {
		t.Errorf("%q %+v %v %+v", rest, found, clean, last.Review)
	}
	if rest, found, clean, last = look("No findings.", changes); rest != "" || len(found) != 0 || !clean || last.Review == nil || last.Review.Findings == nil {
		t.Errorf("%q %+v %v %+v", rest, found, clean, last.Review)
	}
	if _, err := b.AddTask(Task{Title: "Alpha", Do: "It"}); err != nil {
		t.Fatal(err)
	}
	rest, found, _, last = look("Finding: low | Alpha | too short", func() <-chan Event { return b.ReviewPlan(ctx, EngineChoice{Engine: "script"}, Mode{}) })
	if rest != "" || len(found) != 1 || last.Review == nil || found[0] != last.Review.Findings[0] {
		t.Errorf("%q %+v %+v", rest, found, last)
	}
}

// A conversation can be opened before the models of its engine are read. Once they are,
// its steps name them.
func TestNamesAreLearnedLater(t *testing.T) {
	w := newTalks(t)
	w.needs.Worker = func(string) EngineChoice { return EngineChoice{"claude", "sonnet", ""} }
	read := false
	w.needs.Titles = func(_, model string) (string, string) {
		if read && model == "sonnet" {
			return "", "Sonnet 5.6"
		}
		return "", ""
	}
	if _, err := w.ToolsFor("marshal", "one"); err != nil {
		t.Fatal(err)
	}
	title := func() string { return w.StepTitle("one", "work_build", []byte(`{"order":"Make made.txt"}`)) }
	if got := title(); !strings.Contains(got, "· sonnet ·") {
		t.Error(got)
	}
	read = true
	w.LearnNames()
	if got := title(); !strings.Contains(got, "· Sonnet 5.6 ·") {
		t.Error(got)
	}
}
