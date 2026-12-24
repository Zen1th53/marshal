package project

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func headIn(dir string) *Head {
	h := New()
	h.KeepIn(dir)
	return h
}

func TestUserRecords(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tree")
	h := headIn(dir)
	for _, r := range []Record{
		{Kind: "setting", Key: "reports", Bytes: []byte("yes")},
		{Kind: "setting", Key: "gone", Bytes: []byte("x")},
	} {
		if err := h.PutUser(r); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // the second time there is nothing left to delete
		if err := h.DeleteUser("setting", "gone"); err != nil {
			t.Fatal(err)
		}
	}

	again := headIn(dir)
	r, found, err := again.GetUser("setting", "reports")
	if err != nil || !found || string(r.Bytes) != "yes" || r.Time.IsZero() {
		t.Errorf("got %+v, %v, %v", r, found, err)
	}
	if _, found, err := again.GetUser("setting", "gone"); found || err != nil {
		t.Errorf("deleted record: %v, %v", found, err)
	}
	if all, err := again.ListUser("setting"); err != nil || len(all) != 1 || all[0].Key != "reports" {
		t.Errorf("list: %+v, %v", all, err)
	}

	const each = 20
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() {
			h := headIn(dir) // a head of its own: nothing in memory is common
			for n := range each {
				key := fmt.Sprintf("%d-%d", i, n)
				for _, k := range []string{key, "same"} {
					if err := h.PutUser(Record{Kind: "turn", Key: k, Bytes: []byte(key + " " + key)}); err != nil {
						t.Error(err)
					}
				}
			}
		})
	}
	wg.Wait()
	all, err := headIn(dir).ListUser("turn")
	if err != nil || len(all) != 2*each+1 {
		t.Fatalf("%d records, %v", len(all), err)
	}
	shared, _, err := again.GetUser("turn", "same")
	if s := string(shared.Bytes); err != nil || (s != "0-19 0-19" && s != "1-19 1-19") {
		t.Errorf("the record both put: %q, %v", s, err)
	}
	if recent, err := again.Recent(); err != nil || len(recent) != 0 {
		t.Errorf("a project appeared: %+v, %v", recent, err)
	}
}
