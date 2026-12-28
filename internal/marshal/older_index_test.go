package marshal

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The index of the code can come from an older Marshal, which read the files differently. It is built
// again when Marshal needs it. Neither window nor Logs calls that a failure, the places
// of orders are found as before, and the page does not ask the user to read the code once more.
func TestAnOlderIndexIsBuiltAgainInSilence(t *testing.T) {
	w := keptAsTree(t)
	const order = "The names of all the goods, one below the other"
	before, err := w.r.mapped.FindPlace(t.Context(), order)
	if err != nil || len(before.Matches) == 0 {
		t.Fatalf("%+v %v", before, err)
	}
	for range w.r.mapped.Index(t.Context()) {
	}
	if !w.r.mapped.Indexed() {
		t.Fatal("not indexed")
	}
	place, err := w.r.opened.Place("architecture")
	if err != nil {
		t.Fatal(err)
	}
	lines, err := w.r.opened.LastLines(200)
	if err != nil {
		t.Fatal(err)
	}
	w.r.close()
	db, err := sql.Open("sqlite", filepath.Join(place, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	kept := 0
	if err := db.QueryRow("PRAGMA user_version").Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("version %d %v", kept, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	w.open()
	w.p.until("the page", func(f frame) bool {
		for _, no := range []string{"not indexed", "index it first", "being read for the first time"} {
			if strings.Contains(f.raw, no) {
				t.Errorf("the page says %q", no)
			}
		}
		return true
	})
	after, err := w.r.mapped.FindPlace(t.Context(), order)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Errorf("the place is %+v %v, and was %+v", after, err, before)
	}
	if !w.r.mapped.Indexed() {
		t.Error("the index is not that of this version")
	}
	now, err := w.r.opened.LastLines(200)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range now[min(len(lines), len(now)):] {
		if text := strings.ToLower(lineShown(l)); strings.Contains(text, "index") || strings.Contains(text, "failed") {
			t.Errorf("Logs say %q", text)
		}
	}
}
