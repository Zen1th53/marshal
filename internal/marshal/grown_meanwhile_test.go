package marshal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecture"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/web"
)

// Finished work gave price its first card. Before Accept a branch was ordered in price, so the
// project has a folder that this card does not name. Its own connection names it, and Accept
// refused the work for it.
func TestABranchOrderedMeanwhileIsNotOfTheWork(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"price/gift-wrap", "web/cart"} {
		if err := os.MkdirAll(filepath.Join(folder, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(folder, "web", "node.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &root{opened: &project.Project{}}
	r.opened.Folder = folder
	for _, c := range []struct {
		file, says string
		ofTheWork  bool
	}{
		{"price/node.json", "The card of price does not name its child gift-wrap.", false},
		{"price/node.json", "The card of price does not name its child tax.", true}, // the worker made it
		{"web/node.json", "The card of web does not name its child cart.", true},    // the card was there
	} {
		found := r.notOfWork(architecture.TreeCheck{Findings: []architecture.TreeFinding{{File: c.file, Line: 1, Text: c.says}}}, "price")
		if found.NeedsRepair() != c.ofTheWork {
			t.Errorf("%s: %+v", c.says, found.Findings)
		}
	}
	// The branch that the work is about has to be named.
	found := r.notOfWork(architecture.TreeCheck{Findings: []architecture.TreeFinding{{File: "price/node.json", Line: 1, Text: "The card of price does not name its child gift-wrap."}}}, "price/gift-wrap")
	if !found.NeedsRepair() {
		t.Error("work that its own father does not name")
	}
}

// Work gave price its first card and did not name the branch that was there, nor the one that was
// ordered meanwhile. What Accept merges names both, and one whose work is declined goes out again.
func TestTheFirstCardNamesWhatGrewMeanwhile(t *testing.T) {
	w := plant(t, map[string]string{
		"go.mod":         "module example.invalid/shop\n\ngo 1.22\n",
		"price/price.go": "package price\n\nfunc Total(cents, n int) int { return cents * n }\n",
		"web/web.go":     "package web\n\nimport \"example.invalid/shop/price\"\n\nfunc Show() { println(price.Total(350, 2)) }\n",
		"main.go":        "package main\n\nimport \"example.invalid/shop/web\"\n\nfunc main() { web.Show() }\n",
		"store/store.go": "package store\n\nimport \"example.invalid/shop/web\"\n\nvar Show = web.Show\n",
	})
	w.playing(`"files":["main.js"]`, `"files":["main.go","go.mod","store/"]`, `"files":["screens/"]`, `"files":["web/"]`, `"files":["lists/"]`, `"files":["price/"]`,
		"when: customers\n", "when: percent\n"+writes("price/price.go", "package price\n\nfunc Total(cents, n int) int { return cents * n * 9 / 10 }")+"  wait: 200ms\n"+
			writes("price/node.json", `{"address":"price","does":"Works out what a customer pays.","children":[]}`)+"  say: It costs less.\n\n"+
			"when: member\n"+writes("price/member/member.go", "package member\n\nfunc Off(n int) int { return n / 20 }")+"  say: Members pay less.\n\n"+
			"when: stamps\n"+writes("price/stamp/stamp.go", "package stamp\n\nfunc Count(cents int) int { return cents / 1000 }")+"  say: The stamps are there.\n\nwhen: customers\n")
	w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
	w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })
	named := func(when string, want ...string) {
		t.Helper()
		var c struct{ Children []string }
		if err := json.Unmarshal([]byte(w.says("show", "HEAD:price/node.json")), &c); err != nil {
			t.Fatal(err)
		}
		slices.Sort(c.Children)
		if !slices.Equal(c.Children, want) {
			t.Errorf("%s the card of price names %q, not %q", when, c.Children, want)
		}
		if left := w.says("status", "--porcelain"); left != "" {
			t.Errorf("%s something is in no commit: %s", when, left)
		}
	}

	if asked, head := w.ordersIn("Grow the branch price/member: a Go function Off for each member."); len(asked) != 1 || head != "price/member" {
		t.Fatalf("asked %q, begun in %q", asked, head)
	}
	if why := w.accept(w.run("the first branch", "member", finished)); why != "" {
		t.Fatal(why)
	}
	if asked, head := w.ordersIn("10 percent off in price/price.go for everybody."); len(asked) != 0 || head != "price" {
		t.Fatalf("asked %q, begun in %q", asked, head)
	}
	// This branch is made at once, and its worker waits until price is free.
	w.p.do("work", "build", map[string]any{"text": "Grow the branch price/stamp: a Go function Count that gives stamps."})
	job, question, _ := w.p.card()
	w.p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": "grow"})
	soonTrue(t, "the new branch in the project", func() bool {
		return strings.Contains(w.says("ls-files", "price"), "stamp/node.json") && w.says("status", "--porcelain") == ""
	})
	if w.has("price/node.json") {
		t.Fatal("price has a card already, so this is not the case")
	}
	if why := w.accept(w.run("the discount", "10 percent", finished)); why != "" {
		t.Fatalf("not merged by one Accept: %q", why)
	}
	named("after the Accept", "member", "stamp")
	k := w.run("the stamps", "stamp", finished)
	if why := w.decides(k, "decline", nil); why != "" {
		t.Fatal(why)
	}
	soonTrue(t, "the folder is gone", func() bool { return !w.has("price/stamp") && w.says("status", "--porcelain") == "" })
	named("after the Decline", "member")
}

// The first card can also be written by the engine that connects a branch. The branch that grew
// meanwhile is named in it too, and is still connected afterwards, where its name stands already.
func TestTheFirstCardOfAConnectionNamesWhatGrewMeanwhile(t *testing.T) {
	const (
		begins = "package price\n\n"
		member = `"example.invalid/shop/price/member"`
		stamp  = `"example.invalid/shop/price/stamp"`
		total  = "func Total(cents, n int) int { return cents*n - member.Off(cents*n) }\n"
	)
	asks := func(says, join string) string {
		return "  say\n    | " + says + "\n    |\n    | Join: price/price.go " + join + "\n"
	}
	w := plant(t, map[string]string{
		"go.mod":         "module example.invalid/shop\n\ngo 1.22\n",
		"price/price.go": "package price\n\nfunc Total(cents, n int) int { return cents * n }\n",
		"web/web.go":     "package web\n\nimport \"example.invalid/shop/price\"\n\nfunc Show() { println(price.Total(350, 2)) }\n",
		"main.go":        "package main\n\nimport \"example.invalid/shop/web\"\n\nfunc main() { web.Show() }\n",
		"store/store.go": "package store\n\nimport \"example.invalid/shop/web\"\n\nvar Show = web.Show\n",
	})
	w.playing(`"files":["main.js"]`, `"files":["main.go","go.mod","store/"]`, `"files":["screens/"]`, `"files":["web/"]`, `"files":["lists/"]`, `"files":["price/"]`,
		"when it begins: Connect the branch at",
		"when it begins: Connect the branch at price/member\n"+writes("price/price.go", begins+"import "+member+"\n\n"+total)+"  wait: 200ms\n"+ // else the played engine can find the folder busy
			writes("price/node.json", `{"address":"price","does":"Works out what a customer pays.","children":["member"]}`)+"  say: The price calls it.\n\n"+
			"when it begins: Connect the branch at price/stamp\n"+writes("price/price.go", begins+"import (\n\t"+member+"\n\t"+stamp+"\n)\n\n"+total+"\nfunc Stamps(cents int) int { return stamp.Count(cents) }\n")+
			"  say: The price calls it.\n\nwhen it begins: Connect the branch at",
		"when: customers\n",
		"when: member\n"+writes("price/member/member.go", "package member\n\nfunc Off(n int) int { return n / 20 }")+asks("Members pay less.", "calls Off in Total")+"\n"+
			"when: stamps\n"+writes("price/stamp/stamp.go", "package stamp\n\nfunc Count(cents int) int { return cents / 1000 }")+asks("The stamps are there.", "calls Count")+"\nwhen: customers\n")
	w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
	w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })
	names := func(when string) {
		t.Helper()
		var c struct{ Children []string }
		if err := json.Unmarshal([]byte(w.says("show", "HEAD:price/node.json")), &c); err != nil {
			t.Fatal(err)
		}
		slices.Sort(c.Children)
		if want := []string{"member", "stamp"}; !slices.Equal(c.Children, want) {
			t.Errorf("%s the card of price names %q, not %q", when, c.Children, want)
		}
	}

	w.ordersIn("Grow the branch price/member: a Go function Off for each member.")
	w.connect("member")
	k := w.isConnected("member") // the engine did not see the next branch
	w.ordersIn("Grow the branch price/stamp: a Go function Count that gives stamps.")
	if w.has("price/node.json") {
		t.Fatal("price has a card already, so this is not the case")
	}
	if why := w.accept(k); why != "" {
		t.Logf("the first Accept: %q", why)
		if why = w.accept(w.isConnected("member")); why != "" {
			t.Fatal(why)
		}
	}
	names("after the first connection")
	w.connect("stamp")
	if why := w.accept(w.isConnected("stamp")); why != "" {
		t.Fatal(why)
	}
	names("after the second connection")
	if text := w.read("price/price.go"); !strings.Contains(text, "stamp.Count(cents)") {
		t.Errorf("not connected: %s", text)
	}
	if left := w.says("status", "--porcelain"); left != "" {
		t.Errorf("something is in no commit: %s", left)
	}
}
