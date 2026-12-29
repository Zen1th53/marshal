package deliver

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

// A file of a snapshot. The mode is 100644 when it is empty.
type entry struct{ mode, text string }

// accepts plays git over two snapshots, the user's branch and the merge into it, and returns the
// files of the merge as NameBranches leaves them, with how many commits it made.
func accepts(t *testing.T, ours, made map[string]entry) (after map[string]entry, commits int) {
	t.Helper()
	all := map[string]map[string]entry{"ours": ours, "made": made}
	git := func(_ context.Context, _ string, a ...string) (string, string, int) {
		var out strings.Builder
		switch last := a[len(a)-1]; a[0] {
		case "diff-tree":
			for _, name := range slices.Sorted(maps.Keys(all[last])) {
				if _, there := all[a[len(a)-2]][name]; !there {
					out.WriteString(name + "\x00")
				}
			}
		case "ls-tree":
			for _, name := range slices.Sorted(maps.Keys(all[last])) {
				if !slices.Contains(a, "--name-only") {
					out.WriteString(modeOf(all[last][name]) + " blob 0123abcd\t")
				}
				out.WriteString(name + "\x00")
			}
		case "show":
			commit, name, _ := strings.Cut(last, ":")
			file, there := all[commit][name]
			if !there {
				return "", "", 128
			}
			return file.text, "", 0
		case "commit-tree":
			commits++
			all["named"] = all[a[1]]
			return "named\n", "", 0
		default:
			t.Error(a)
		}
		return out.String(), "", 0
	}
	put := func(_ context.Context, _, tree string, files []Text) (string, error) {
		all["tree"] = maps.Clone(all[tree])
		for _, f := range files {
			all["tree"][f.Path] = entry{f.Mode, f.Text}
		}
		return "tree", nil
	}
	return all[NameBranches(t.Context(), git, put, "/shop", "ours", "made", "Cards")], commits
}

func modeOf(e entry) string {
	if e.mode == "" {
		return "100644"
	}
	return e.mode
}

func files(card string, names ...string) map[string]entry {
	all := map[string]entry{}
	for _, name := range names {
		all[name] = entry{text: card}
	}
	return all
}

func with(all map[string]entry, name string, e entry) map[string]entry {
	all = maps.Clone(all)
	all[name] = e
	return all
}

func childrenOf(t *testing.T, e entry) []string {
	t.Helper()
	var c struct{ Children []string }
	if err := json.Unmarshal([]byte(e.text), &c); err != nil {
		t.Fatal(err, e.text)
	}
	return c.Children
}

const emptyPrice = `{"address":"price","does":"Prices.","children":[]}`

// The check of the tree does not look into these folders, or cannot take such a name for a child.
// A card that names one is refused, and with it the whole Accept.
func TestTheFirstCardDoesNotNameWhatIsNoBranch(t *testing.T) {
	for _, folder := range []string{"testdata", ".cache", "vendor", "node_modules", "Vendor", "__pycache__", "a:b", `a\b`, " a", "a "} {
		t.Run(folder, func(t *testing.T) {
			ours := files("{}", "price/"+folder+"/node.json", "price/member/node.json")
			after, _ := accepts(t, ours, with(ours, "price/node.json", entry{text: emptyPrice}))
			if got := childrenOf(t, after["price/node.json"]); !slices.Equal(got, []string{"member"}) {
				t.Errorf("%q", got)
			}
		})
	}
}

// Data for a test, and the packages of others, can hold cards. They stay as they are.
func TestACardInTestDataStaysAsItIs(t *testing.T) {
	for _, folder := range []string{"price/testdata/shop", "vendor/shop", "price/.kept"} {
		ours := files("{}", folder+"/tax/node.json")
		after, commits := accepts(t, ours, with(ours, folder+"/node.json", entry{text: emptyPrice}))
		if after[folder+"/node.json"].text != emptyPrice || commits != 0 {
			t.Errorf("%s: %+v", folder, after[folder+"/node.json"])
		}
	}
}

// The check of the tree takes null for an empty list, so a worker is not asked to repair it.
func TestAFirstCardWithNullForItsChildren(t *testing.T) {
	ours := files("{}", "price/member/node.json")
	after, _ := accepts(t, ours, with(ours, "price/node.json", entry{text: `{"address":"price","does":"Prices.","children":null}`}))
	if got := childrenOf(t, after["price/node.json"]); !slices.Equal(got, []string{"member"}) {
		t.Errorf("%q", got)
	}
}

// Writing one of these anew would lose something of it, or hide what the check says of it.
func TestAFirstCardThatCannotBeWrittenAgainWhole(t *testing.T) {
	ours := files("{}", "price/member/node.json")
	for name, text := range map[string]string{
		"a list twice":     `{"address":"price","does":"Prices.","children":["tax"],"children":[]}`,
		"another spelling": `{"address":"price","does":"Prices.","Children":[]}`,
		"no list":          `{"address":"price","does":"Prices."}`,
		"other bytes":      "{\"address\":\"price\",\"does\":\"Pr\xe9cis.\",\"children\":[]}",
		"no text":          `{"address":"price","does":null,"children":[]}`,
	} {
		if after, commits := accepts(t, ours, with(ours, "price/node.json", entry{text: text})); after["price/node.json"].text != text || commits != 0 {
			t.Errorf("%s: %s", name, after["price/node.json"].text)
		}
	}
}

func TestTheFirstCardKeepsItsMode(t *testing.T) {
	ours := files("{}", "price/member/node.json")
	after, _ := accepts(t, ours, with(ours, "price/node.json", entry{"100755", emptyPrice}))
	if card := after["price/node.json"]; card.mode != "100755" || !slices.Equal(childrenOf(t, card), []string{"member"}) {
		t.Errorf("%+v", card)
	}
}

// Two first cards, of which one is that of a whole project in a folder of the repository.
func TestTwoFirstCardsInOneWork(t *testing.T) {
	ours := files("{}", "shop/price/member/node.json", "shop/web/node.json", "other/node.json")
	made := with(ours, "shop/price/node.json", entry{text: emptyPrice})
	made = with(made, "shop/node.json", entry{text: `{"address":"","does":"Serves a & b.","children":["price"]}`})
	after, commits := accepts(t, ours, made)
	if got := childrenOf(t, after["shop/price/node.json"]); !slices.Equal(got, []string{"member"}) {
		t.Errorf("price: %q", got)
	}
	if got := childrenOf(t, after["shop/node.json"]); !slices.Equal(got, []string{"price", "web"}) || !strings.Contains(after["shop/node.json"].text, "a & b") {
		t.Errorf("the shop: %q", got)
	}
	if commits != 1 || len(after) != len(made) {
		t.Error(commits, after)
	}
}

// The first card of the project itself, at the top of the repository.
func TestTheFirstCardOfTheProject(t *testing.T) {
	ours := files("{}", "price/node.json", "price/member/node.json", "web/node.json")
	after, _ := accepts(t, ours, with(ours, "node.json", entry{text: `{"address":"","does":"Serves.","children":[]}`}))
	if got := childrenOf(t, after["node.json"]); !slices.Equal(got, []string{"price", "web"}) {
		t.Errorf("%q", got)
	}
}
