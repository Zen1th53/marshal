package review

import (
	"slices"
	"testing"
)

func TestReader(t *testing.T) {
	r, got := &Reader{}, ""
	var found []Finding
	none := 0
	take := func(p Part) {
		got += p.Text
		found = append(found, p.Found...)
		if p.Found != nil && len(p.Found) == 0 {
			none++
		}
		if p.Found == nil && p.Text != "" && p.Text != "I looked.\nTwice.\n" {
			t.Errorf("not marked: %q", p.Text)
		}
	}
	for _, piece := range []string{"I looked.\nTwice.\nFind", "ing: medium | a.txt:1 | A stray", " file.\n- **Finding**: high | | It | breaks", "\nNo findings."} {
		for _, p := range r.Read(piece) {
			take(p)
		}
	}
	take(r.Rest())
	want := "I looked.\nTwice.\n- a.txt:1: A stray file. (medium)\n- It | breaks (high)\nThe reviewer found nothing wrong."
	if got != want || r.Rest().Text != "" {
		t.Errorf("%q", got)
	}
	if !slices.Equal(found, []Finding{{"a.txt:1", "A stray file.", "medium"}, {"", "It | breaks", "high"}}) || none != 1 {
		t.Errorf("%+v %d", found, none)
	}
}

func TestCorrectionAfterCleanLine(t *testing.T) {
	if len(Read("No findings.\nCorrection: saving deletes the draft.")) == 0 || len(Read(" No findings.\n")) != 0 {
		t.Fatal("Only the complete verdict can clear the review")
	}
}

func TestVerdictAfterProgress(t *testing.T) {
	const progress = "I’ll check the catalog against the project conventions and run the tests without editing any files."
	for _, separator := range []string{"\n", " "} {
		if got := Read(progress + separator + "No findings."); len(got) != 0 {
			t.Error(got)
		}
	}
	for _, text := range []string{"Finding: low | main.go:1 | missing import\nNo findings.", "Tests failed.\nNo findings."} {
		if len(Read(text)) == 0 {
			t.Error("lost warning", text)
		}
	}
}
