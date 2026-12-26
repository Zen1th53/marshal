package memory

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestMemoriesTravelInAFile(t *testing.T) {
	from, to := connected(), connected()
	kept(t, from, "Port <1>", "It is 8080 & no other.")
	kept(t, from, "Deploys", "On Mondays.")
	kept(t, from, "deploys", "on mondays.")
	file := must[[]byte](t)(from.WriteFile())

	kept(t, to, "deploys", "on mondays.")
	found := must[[]InFile](t)(to.LookInFile(file))
	if len(found) != 3 || len(must[[]Memory](t)(to.Search(""))) != 1 {
		t.Fatalf("%+v", found)
	}
	var ids []string
	for _, m := range found {
		if m.Known != (m.Title == "deploys") {
			t.Fatalf("%+v", m)
		}
		ids = append(ids, m.ID)
	}
	if n := must[int](t)(to.TakeFromFile(file, nil)); n != 0 {
		t.Fatal("taken without a choice")
	}
	if n := must[int](t)(to.TakeFromFile(file, ids)); n != 2 || len(must[[]Memory](t)(to.Search("deploys"))) != 2 || len(must[[]Memory](t)(to.Search("no other"))) != 1 {
		t.Fatal("taken:", n)
	}

	altered := bytes.Replace(file, []byte("8080"), []byte("6666"), 1)
	var plain bytes.Buffer
	if err := json.Compact(&plain, file); err != nil {
		t.Fatal(err)
	}
	if _, err := to.LookInFile(altered); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatal("a changed file is taken", err)
	}
	if _, err := to.TakeFromFile(altered, ids); err == nil {
		t.Fatal("a changed file is taken")
	}
	if _, err := to.LookInFile(plain.Bytes()); err != nil {
		t.Fatal("only the white space is another:", err)
	}
	if _, err := to.LookInFile([]byte(`{"a":1}`)); err == nil {
		t.Fatal("any file is taken")
	}
	if _, err := connected().LookInFile(must[[]byte](t)(connected().WriteFile())); err != nil {
		t.Fatal("an empty file:", err)
	}
}
