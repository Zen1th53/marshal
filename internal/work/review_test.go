//go:build external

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
		return b.ReviewChanges(ctx, Source{Kind: "folder", Title: "Mine"}, EngineChoice{Engine: "script"}, Mode{})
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

// A review that the end of Marshal cut off goes on once at the next start, without the
// order to merge after it. A review the user stopped stays stopped.
func TestReviewGoesOnAfterARestart(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	hang, reviews := true, make(chan struct{}, 9)
	b.scripted(func(folder, text string, stop <-chan struct{}) string {
		if !strings.HasPrefix(text, "You review") {
			put(t, folder, "new.txt", "new\n")
			return "Done."
		}
		reviews <- struct{}{}
		if hang {
			<-stop
		}
		return "No findings."
	})
	run := b.build("New")
	review := func(h *Head) {
		events := h.Review(ctx, ReviewOrder{Run: run.ID, Merge: true})
		go b.replay(events)
		<-reviews
	}
	again := func() *Head {
		h := New()
		h.Connect(b.needs)
		return h
	}
	review(b.Head)
	b.StopAll()
	until(t, "the stop", func() bool { return len(b.Jobs()) == 0 })
	if n := b.ResumeReviews(); n != 0 {
		t.Error("a review that the user stopped goes on")
	}
	review(b.Head)
	b.Head.Close()
	second := again()
	if n := second.ResumeReviews(); n != 1 || second.ResumeReviews() != 0 {
		t.Errorf("%d", n)
	}
	<-reviews
	second.Close()
	third := again()
	if third.ResumeReviews() != 0 {
		t.Error("it goes on for ever")
	}
	review(third)
	third.Close()
	hang = false
	last := again()
	defer last.Close()
	last.ResumeReviews()
	until(t, "the review", func() bool { k, _ := last.load(run.ID); return k.Review != nil && !k.Reviewing })
	acceptReady(t, last, run.ID)
	until(t, "the merge", func() bool { k, _ := last.load(run.ID); return k.State == RunAccepted })
}

// The user reads a review as sentences, and Marshal its findings.
func TestReviewIsReadable(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	put(t, b.repo, "stray.txt", "hi\n")
	b.says(func(string, EngineChoice) []Event {
		return []Event{{Kind: TextPiece, Text: "Finding: med"}, {Kind: Progress, Text: "Still there"}, {Kind: TextPiece, Text: "ium | stray.txt:1 | It is a stray file."},
			{Kind: Finished, Facts: Facts{Engine: "Script Engine", Model: "Model One"}}}
	})
	var events []Event
	for e := range b.ReviewChanges(ctx, Source{Kind: "folder", Title: "Mine"}, EngineChoice{Engine: "script"}, Mode{}) {
		events = append(events, e)
	}
	last := events[len(events)-1]
	if r := last.Review; r == nil || len(r.Findings) != 1 || r.Findings[0].Serious != "medium" || r.EngineID != "script" || r.Engine != "Script Engine" {
		t.Errorf("%+v", last)
	}
	text := ""
	for _, e := range events {
		if e.Kind == TextPiece {
			text += e.Text
		}
	}
	if text != "- stray.txt:1: It is a stray file. (medium)" {
		t.Errorf("%q", text)
	}
}
