package answers

import "testing"

func TestLabels(t *testing.T) {
	two := Labels(Name{"One", "Large"}, Name{"Two", "Swift"})
	if two[0] != [4]string{"with the adviser", "discuss with the adviser", "only Large", "only Swift"} {
		t.Fatalf("%q", two)
	}
	if same := Labels(Name{"One", "Large"}, Name{"One", "Small"}); same[0] != [4]string{"with the adviser", "discuss with the adviser", "only Large", "only Small"} {
		t.Fatalf("%q", same)
	}
	if none := Labels(Name{}, Name{}); none[0] != [4]string{"with the adviser", "discuss with the adviser", "only the lead", "only the second"} {
		t.Fatalf("%q", none)
	}
}

func TestAsks(t *testing.T) {
	for who, want := range map[Who][2]bool{Both: {true, true}, Lead: {true, false}, Second: {false, true}} {
		if lead, second := who.Asks(); [2]bool{lead, second} != want || All[At(who, false)] != (Way{Who: who}) {
			t.Fatalf("%q asks %v %v", who, lead, second)
		}
	}
	// A discussion is one of both; with one of the two alone there is none.
	if At(Both, true) == At(Both, false) || !All[At(Both, true)].Discuss || At(Lead, true) != At(Lead, false) {
		t.Fatal(All)
	}
}
