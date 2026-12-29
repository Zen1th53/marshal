package deliver

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// The card that work brings is the first one in price. The user's branch has two folders with cards
// there, which the worker did not see or did not name.
func TestTheFirstCardOfAFolderNamesWhatIsThere(t *testing.T) {
	const first = `{"address":"price","does":"Prices.","children":["tax"]}`
	cards := func(more ...string) []string {
		return append([]string{"node.json", "price/member/node.json", "price/member/off/node.json", "price/stamp/node.json", "web/node.json"}, more...)
	}
	for name, c := range map[string]struct {
		added, made []string
		text        string
		want        []string // the children in the end, nil when nothing is written
	}{
		"the first card":              {[]string{"price/node.json", "price/tax/node.json", "price/tax/tax.go"}, cards("price/node.json", "price/tax/node.json"), first, []string{"tax", "member", "stamp"}},
		"one that names all":          {[]string{"price/node.json"}, cards("price/node.json"), `{"address":"price","does":"Prices.","children":["stamp","member"]}`, nil},
		"one that the work took away": {[]string{"price/node.json"}, []string{"price/node.json", "price/member/node.json"}, first, []string{"tax", "member"}},
		"no first card":               {[]string{"price/tax.go"}, cards(), "", nil},
		"a card of something else":    {[]string{"price/node.json"}, cards("price/node.json"), `{"address":"price","does":"Prices.","children":[],"port":80}`, nil},
		"nothing below it":            {[]string{"store/node.json"}, cards("store/node.json"), `{"address":"store","does":"Keeps.","children":[]}`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			lines := func(files []string) string { return strings.Join(files, "\x00") + "\x00" }
			listed := func(files []string) string {
				return "100644 blob 0123abcd\t" + strings.Join(files, "\x00100644 blob 0123abcd\t") + "\x00"
			}
			git := func(_ context.Context, _ string, a ...string) (string, string, int) {
				switch last := a[len(a)-1]; a[0] {
				case "diff-tree":
					return lines(c.added), "", 0
				case "ls-tree":
					if last == "ours" {
						return listed(cards()), "", 0
					}
					return listed(c.made), "", 0
				case "show":
					return c.text, "", 0
				case "commit-tree":
					if a[1] != "tree" || a[3] != "made" {
						t.Error(a)
					}
					return "named\n", "", 0
				}
				t.Error(a)
				return "", "", 1
			}
			var written []Text
			put := func(_ context.Context, _, tree string, files []Text) (string, error) {
				if tree != "made" {
					t.Error(tree)
				}
				written = files
				return "tree", nil
			}
			got := NameBranches(t.Context(), git, put, "/shop", "ours", "made", "Cards")
			if c.want == nil {
				if got != "made" || written != nil {
					t.Fatal(got, written)
				}
				return
			}
			if got != "named" || len(written) != 1 || written[0].Path != "price/node.json" {
				t.Fatal(got, written)
			}
			at := -1
			for _, child := range c.want { // each once, and in this order
				next := strings.Index(written[0].Text, `"`+child+`"`)
				if next <= at || strings.Count(written[0].Text, `"`+child+`"`) != 1 {
					t.Errorf("%s: %s", child, written[0].Text)
				}
				at = next
			}
			if slices.Contains(c.want, "stamp") != strings.Contains(written[0].Text, `"stamp"`) || strings.Contains(written[0].Text, `"off"`) {
				t.Error(written[0].Text)
			}
		})
	}
}
