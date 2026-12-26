package architecture

import "testing"

func TestEarlierRevisions(t *testing.T) {
	p := open(t, nil)
	first := handMap(t, p)
	if err := p.Accept(first.Revision, first.Digest); err != nil {
		t.Fatal(err)
	}
	next := sample(t)
	next.Title = "Another shop"
	save(t, p, next, 1, "renamed")
	if d, err := p.ShowAt(1, Look{}); err != nil || d.Title != "Shop" || !d.Accepted || d.Revision != 1 || len(d.Parts) != 3 {
		t.Errorf("%+v %v", d, err)
	}
	if err := p.Restore(1); err != nil {
		t.Fatal(err)
	}
	m, err := p.Map()
	if err != nil || m.Revision != 3 || m.Accepted || m.Digest != first.Digest || must(p.History())[0].Why != "Returned to revision 1" {
		t.Errorf("%+v %v", m, err)
	}
	if _, err := p.ShowAt(9, Look{}); err == nil || err.Error() != "there is no revision 9 of the map" {
		t.Error(err)
	}
}
