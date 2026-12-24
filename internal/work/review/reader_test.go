package review

import "testing"

func TestReader(t *testing.T) {
	r, got := &Reader{}, ""
	for _, piece := range []string{"I looked.\nFind", "ing: medium | a.txt:1 | A stray", " file.\n- **Finding**: high | | It | breaks", "\nNo findings."} {
		got += r.Read(piece)
	}
	got += r.Rest()
	want := "I looked.\n- a.txt:1: A stray file. (medium)\n- It | breaks (high)\nThe reviewer found nothing wrong."
	if got != want || r.Rest() != "" {
		t.Errorf("%q", got)
	}
}
