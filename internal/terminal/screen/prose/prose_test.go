package prose

import (
	"slices"
	"testing"
)

func TestWords(t *testing.T) {
	for in, want := range map[string]string{
		"Created [hello.txt](/home/me/p/hello.txt) with hi.":            "Created hello.txt with hi.",
		"See [`run.go`](/p/run.go:12), [the start](/p/my dir/main.go)":  "See run.go, line 12, the start (main.go)",
		"[p/price.go](file:///p/price.go#L9-L10), [a.go:7](/p/a.go#L7)": "p/price.go, lines 9 to 10, a.go:7",
		"[the sum](/p/price.go#L4) and [b.md](b.md#why)":                "the sum (price.go, line 4) and b.md",
		"[docs](https://example.org/a_(b)) and [x](<a b.md> \"t\")":     "docs (https://example.org/a_(b)) and x (a b.md)",
		"[example.org](https://example.org/).":                          "example.org.",
		"It is [hello.txt](/home/me":                                    "It is hello.txt",
		"`[a](b)` stays, a[0](x) and [ ] too":                           "[a](b) stays, a0 (x) and [ ] too",
		"**a** **b**, *c*, *.go and __init__.py, 2*3*4":                 "a b, c, *.go and __init__.py, 2*3*4",
		"**see [hello.txt](hello.txt)**":                                "see hello.txt",
	} {
		if got := Words(in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
	lines := Lines("# Title\n\n\n\n```go\n[a](b)\n```\nend")
	if len(lines) != 4 || lines[0].Spans[0] != (Span{Text: "Title", Look: Strong}) || !lines[2].Code || lines[2].Spans[0].Text != "[a](b)" {
		t.Errorf("lines %+v", lines)
	}
}

// A quoted line is told as one, without its mark.
func TestQuotes(t *testing.T) {
	lines := Lines("He said:\n> Make **one** file.\n>\n> - and test it\n\na > b")
	var got []string
	for _, l := range lines {
		row := ""
		for _, s := range l.Spans {
			row += s.Text
		}
		if l.Quote {
			row = "│" + row
		}
		got = append(got, row)
	}
	if want := []string{"He said:", "│Make one file.", "│", "│• and test it", "", "a > b"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestRepeatedRowsKeepTheirContext(t *testing.T) {
	rows := Lines("**one** | two\n```\n**one** | two\n```\n**one** | two\n--- | ---\nA | B\n\n**one** | two")
	if len(rows) != 5 || !rows[1].Code || rows[1].Spans[0].Text != "**one** | two" || rows[2].Table == nil || rows[0].Spans[0].Look != Strong || !slices.Equal(rows[0].Spans, rows[4].Spans) {
		t.Fatalf("%+v", rows)
	}
}
