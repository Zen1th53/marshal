package architecture

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFiles(t *testing.T) {
	p := open(t, nil)
	write := func(name string) {
		t.Helper()
		name = filepath.Join(p.folder, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("docs/Price list.md")
	write("old/unpriced.txt")
	write("price.env/.env")
	write("node_modules/price.js")
	if err := os.Symlink("docs/Price list.md", filepath.Join(p.folder, "price.md")); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string][]string{
		"PRICE":           {"internal/price/price.go", "docs/Price list.md", "internal/price/price_test.go", "old/unpriced.txt", "internal/price/tax.go"},
		"internal/price/": {"internal/price/tax.go", "internal/price/price.go", "internal/price/price_test.go"},
		" ./price tax ":   {"internal/price/tax.go"},
		"nowhere":         nil,
		".env":            nil,
	} {
		if got, more, err := p.Files(t.Context(), text); err != nil || more || !slices.Equal(got, want) {
			t.Errorf("%q: %q %v %v", text, got, more, err)
		}
	}
	few, _, err := p.Files(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 50 - len(few) {
		write(fmt.Sprintf("many/%02d.txt", i))
	}
	all, more, err := p.Files(t.Context(), "")
	if err != nil || len(all) != 50 || more {
		t.Errorf("%d files, more %v, %v", len(all), more, err)
	}
	write("many/one more.txt")
	if all, more, err = p.Files(t.Context(), ""); err != nil || len(all) != 50 || !more {
		t.Errorf("%d files, more %v, %v", len(all), more, err)
	}
	if left, _ := os.ReadDir(p.keep); len(left) != 0 {
		t.Error("the search made an index")
	}
}

func TestToolTitle(t *testing.T) {
	p := open(t, nil)
	written(t, p.folder, map[string]string{"node.json": `{"address":"","does":"Runs the shop.","children":[]}`})
	if !must(p.Tree()).Held {
		t.Fatal("missing tree")
	}
	var list struct {
		Result struct{ Tools []struct{ Name string } }
	}
	if err := json.Unmarshal([]byte(speak(t, p.Tools("marshal"), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &list); err != nil || len(list.Result.Tools) != 14 {
		t.Fatalf("%+v %v", list, err)
	}
	for _, tool := range list.Result.Tools {
		if ToolTitle(tool.Name, nil) == "" {
			t.Errorf("%s has no title", tool.Name)
		}
	}
	for _, c := range [][3]string{
		{"find_symbol", `{"query":"Basket.\n Total"}`, "Find in the code: Basket. Total"},
		{"code_expand", `{"path":"cmd/main.go","from":3}`, "Read the code: cmd/main.go"},
		{"project_search", `{"query":"half`, "Search the project"},
		{"project_map", `{"part":"p-7"}`, "Look at the map"},
		{"project_map_check", `{"commit":"b54d2d4f9"}`, "Compare the code with the map"},
		{"memory_recall", `{"query":"x"}`, ""},
	} {
		if got := ToolTitle(c[0], []byte(c[1])); got != c[2] {
			t.Errorf("%s %s: %q", c[0], c[1], got)
		}
	}
	if long := ToolTitle("references", []byte(`{"query":"`+strings.Repeat("é", 500)+`"}`)); utf8.RuneCountInString(long) != 120 {
		t.Errorf("%d characters", utf8.RuneCountInString(long))
	}
}
