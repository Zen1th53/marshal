package answers

import "testing"

func TestLabels(t *testing.T) {
	two := Labels(Name{"One", "Large"}, Name{"Two", "Swift"})
	if two[0] != [3]string{"Both", "Only One Large", "Only Two Swift"} || two[1] != [3]string{"Both", "Only One", "Only Two"} {
		t.Fatalf("%q", two)
	}
	if same := Labels(Name{"One", "Large"}, Name{"One", "Small"}); same[1] != [3]string{"Both", "Only Large", "Only Small"} {
		t.Fatalf("%q", same)
	}
	if none := Labels(Name{}, Name{}); none[0] != [3]string{"Both", "Only the lead", "Only the second"} {
		t.Fatalf("%q", none)
	}
}

func TestAsks(t *testing.T) {
	for who, want := range map[Who][2]bool{Both: {true, true}, Lead: {true, false}, Second: {false, true}} {
		if lead, second := who.Asks(); [2]bool{lead, second} != want || All[who.At()] != who {
			t.Fatalf("%q asks %v %v", who, lead, second)
		}
	}
}
