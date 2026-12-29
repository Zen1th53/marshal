//go:build external && unix

package work

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/work/git"
)

// The shop of the walk after two branches were accepted in price. These tests start git, and go to
// build the result.
var grownShop = map[string]string{
	"go.mod":                      "module example.invalid/shop\n\ngo 1.22\n",
	"node.json":                   "{\n  \"address\": \"\",\n  \"does\": \"Serves the shop.\",\n  \"children\": [\n    \"price\"\n  ]\n}\n",
	"main.go":                     "// Command shop serves the shop.\npackage main\n\nimport \"example.invalid/shop/price\"\n\nfunc main() { println(price.Tax) }\n",
	"price/price.go":              "// Package price works out what a customer pays.\npackage price\n\nimport (\n\t\"example.invalid/shop/price/discount\"\n\t\"example.invalid/shop/price/gift-wrap\"\n)\n\n// Tax is in percent.\nconst Tax = 12\n\n// Total discounts the taxed price of n pieces, then adds gift wrapping, in cents.\nfunc Total(cents, n, percent, wrapped int) int {\n\treturn discount.Apply(cents*n*(100+Tax)/100, percent) + gift_wrap.Fee(wrapped)\n}\n",
	"price/discount/node.json":    `{"address":"price/discount","does":"Takes a percent off a sum.","children":[]}` + "\n",
	"price/discount/discount.go":  "package discount\n\n// Apply returns the sum after taking percent off.\nfunc Apply(sum, percent int) int { return sum * (100 - percent) / 100 }\n",
	"price/gift-wrap/node.json":   `{"address":"price/gift-wrap","does":"Calculates the gift wrapping fee.","children":[]}` + "\n",
	"price/gift-wrap/giftwrap.go": "package gift_wrap\n\n// Fee returns the charge in cents at 200 cents per wrapped piece.\nfunc Fee(wrapped int) int { return 200 * wrapped }\n",
}

const (
	oldDoes = "Calculates the total in cents including tax, a percentage discount and gift wrapping."
	newDoes = "Calculates the total in cents including tax, a percentage discount, gift wrapping and shipping."

	oneLineCard  = "{\n  \"address\": \"price\",\n  \"does\": \"" + oldDoes + "\",\n  \"children\": [\"discount\", \"gift-wrap\"],\n  \"imports\": []\n}\n"
	manyLineCard = "{\n  \"address\": \"price\",\n  \"does\": \"" + oldDoes + "\",\n  \"children\": [\n    \"discount\",\n    \"gift-wrap\"\n  ],\n  \"imports\": []\n}\n"
	stampedCard  = "{\n  \"address\": \"price\",\n  \"does\": \"" + oldDoes + "\",\n  \"children\": [\n    \"discount\",\n    \"gift-wrap\",\n    \"stamp\"\n  ],\n  \"imports\": []\n}\n"
)

var stampFiles = map[string]string{
	"price/stamp/node.json": "{\n  \"address\": \"price/stamp\",\n  \"does\": \"Says how many bonus stamps a sum gives.\",\n  \"children\": []\n}\n",
	"price/stamp/doc.go":    "// Says how many bonus stamps a sum gives.\n//\n// Address: price/stamp\npackage stamp\n",
}

// shopBench is a bench whose repository holds these files. The check reads the cards of what would be merged.
func shopBench(t *testing.T, files map[string]string) *bench {
	t.Helper()
	cache, err := exec.Command("go", "env", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	b := newBench(t)
	t.Setenv("GOCACHE", strings.TrimSpace(string(cache)))
	b.runTests = func(context.Context, string, string, io.Writer) int { return 0 } // builds says it at the end
	b.needs.CheckTree = func(ctx context.Context, c TreeChange) (string, error) {
		all := map[string]string{}
		for _, name := range strings.Fields(b.git("ls-tree", "-r", "--name-only", c.Result)) {
			all[name] = b.git("show", c.Result+":"+name)
		}
		if found := cardBreaks(all); len(found) > 0 {
			return "", found
		}
		return "", nil
	}
	for name, text := range files {
		write(t, b.repo, name, text)
	}
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "A small shop")
	return b
}

// works lets a worker write these files in a branch, and returns its finished work.
func (b *bench) works(head, title string, files map[string]string) Run {
	b.t.Helper()
	b.play.write = func(folder string) {
		for name, text := range files {
			write(b.t, folder, name, text)
		}
	}
	last := b.read(b.Build(context.Background(), BuildOrder{Task: Task{Head: head, Title: title}, Engine: EngineChoice{Engine: "played"}}))
	if last.Kind != Finished {
		b.t.Fatalf("%s ended with %+v", title, last)
	}
	return b.run(last.Job)
}

func (b *bench) shipping(card string) Run {
	b.t.Helper()
	return b.works("price", "price/price.go: Total must take the shipping cents", map[string]string{
		"price/price.go":  strings.NewReplacer("wrapped int)", "wrapped, shipping int)", "Fee(wrapped)", "Fee(wrapped) + shipping").Replace(grownShop["price/price.go"]),
		"price/node.json": strings.Replace(card, oldDoes, newDoes, 1),
	})
}

// growStamp is what the user's order for a second branch does: Marshal makes its folder and names it above.
func (b *bench) growStamp(card string) {
	b.t.Helper()
	for name, text := range stampFiles {
		write(b.t, b.repo, name, text)
	}
	write(b.t, b.repo, "price/node.json", card)
	if err := b.CommitTree(b.t.Context(), []string{"price/stamp/doc.go", "price/stamp/node.json"}, []string{"price/node.json"}); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) press(id string, accept bool, own OwnWay) error {
	b.t.Helper()
	r := b.run(id)
	_, _, err := b.Decide(b.t.Context(), id, r.Decision, accept, own, r.InTheWay)
	return err
}

// holds compares the card of price in the last commit and in the folder, and builds what is there.
func (b *bench) holds(does string, children ...string) {
	b.t.Helper()
	for where, text := range map[string]string{"the commit": b.git("show", "HEAD:price/node.json"), "the folder": read(b.repo, "price/node.json")} {
		var card struct {
			Does     string
			Children []string
		}
		if err := json.Unmarshal([]byte(text), &card); err != nil || card.Does != does || !slices.Equal(card.Children, children) {
			b.t.Errorf("the card of price in %s: %v\n%s", where, err, text)
		}
	}
	if s := b.git("status", "--porcelain"); s != "" {
		b.t.Errorf("left in the folder: %s", s)
	}
	b.builds()
}

func (b *bench) builds() {
	b.t.Helper()
	cmd := exec.Command("go", "vet", "-asmdecl", "./...")
	cmd.Dir = b.repo
	if out, err := cmd.CombinedOutput(); err != nil {
		b.t.Errorf("the project does not build: %s", out)
	}
}

// A worker changed what the card of price says. Meanwhile the user ordered a second branch, and Marshal
// named it in the next line of that card. The first work could not be accepted any more.
func TestASecondBranchDoesNotBlockTheFirstWork(t *testing.T) {
	for name, card := range map[string]string{"a list on one line": oneLineCard, "a list on many lines": manyLineCard} {
		t.Run(name, func(t *testing.T) {
			b := shopBench(t, with(grownShop, map[string]string{"price/node.json": card}))
			first := b.shipping(card)
			b.growStamp(stampedCard)
			if err := b.press(first.ID, true, ""); err != nil {
				t.Fatal("the first work is refused: ", err)
			}
			b.holds(newDoes, "discount", "gift-wrap", "stamp")
			second := b.works("price/stamp", "Grow the branch price/stamp", map[string]string{"price/stamp/stamp.go": "package stamp\n\n// Count gives one stamp for each 1000 cents.\nfunc Count(cents int) int { return cents / 1000 }\n"})
			if err := b.press(second.ID, true, ""); err != nil {
				t.Fatal("the second work is refused: ", err)
			}
			b.holds(newDoes, "discount", "gift-wrap", "stamp")
			for _, id := range []string{first.ID, second.ID} {
				if r := b.run(id); r.State != RunAccepted {
					t.Errorf("%+v", r)
				}
			}
			if _, err := os.Stat(filepath.Join(b.repo, "price", "stamp", "stamp.go")); err != nil {
				t.Error(err)
			}
			if out, _, code := git.Run(t.Context(), b.repo, "fsck", "--strict"); code != 0 {
				t.Error(out)
			}
		})
	}
}

// A worker gave price its first card with the branches that it saw. Meanwhile the user ordered another
// one there, and no card above could name it.
func TestTheFirstCardNamesABranchOrderedMeanwhile(t *testing.T) {
	b := shopBench(t, grownShop)
	first := b.shipping(oneLineCard)
	for name, text := range stampFiles {
		write(t, b.repo, name, text)
	}
	if err := b.CommitTree(t.Context(), []string{"price/stamp/doc.go", "price/stamp/node.json"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.press(first.ID, true, ""); err != nil {
		t.Fatal("not merged by one Accept: ", err)
	}
	b.holds(newDoes, "discount", "gift-wrap", "stamp")
	if r := b.run(first.ID); r.State != RunAccepted || len(r.Breaks) > 0 {
		t.Errorf("%+v", r)
	}
}

// The other ways in which the two can meet in that card.
func TestWhatTheTwoWroteInACardIsKept(t *testing.T) {
	oneLine := with(grownShop, map[string]string{"price/node.json": oneLineCard})
	t.Run("both on one line", func(t *testing.T) {
		b := shopBench(t, oneLine)
		first := b.shipping(oneLineCard)
		b.growStamp(strings.Replace(oneLineCard, `"gift-wrap"]`, `"gift-wrap", "stamp"]`, 1))
		if err := b.press(first.ID, true, ""); err != nil {
			t.Fatal(err)
		}
		b.holds(newDoes, "discount", "gift-wrap", "stamp")
	})
	t.Run("a child from each, on many lines", func(t *testing.T) {
		b := shopBench(t, with(grownShop, map[string]string{"price/node.json": manyLineCard}))
		first := b.works("price", "Add shipping under price", map[string]string{
			"price/node.json":            strings.NewReplacer(oldDoes, newDoes, "\"gift-wrap\"\n", "\"gift-wrap\",\n    \"shipping\"\n").Replace(manyLineCard),
			"price/shipping/node.json":   `{"address":"price/shipping","does":"Gives the shipping cents.","children":[]}` + "\n",
			"price/shipping/shipping.go": "package shipping\n",
		})
		b.growStamp(stampedCard)
		if err := b.press(first.ID, true, ""); err != nil {
			t.Fatal(err)
		}
		b.holds(newDoes, "discount", "gift-wrap", "stamp", "shipping")
	})
	t.Run("a file of the user in the way", func(t *testing.T) {
		b := shopBench(t, oneLine)
		first := b.shipping(oneLineCard)
		b.growStamp(stampedCard)
		write(t, b.repo, "price/price.go", strings.Replace(grownShop["price/price.go"], "// Tax is in percent.", "// Tax is what the state takes, in percent.", 1))
		if way := b.run(first.ID).InTheWay; !slices.Equal(way, []string{"price/price.go"}) {
			t.Fatalf("no button for the change of the user: %q", way)
		}
		if err := b.press(first.ID, true, OwnCommit); err != nil {
			t.Fatal(err)
		}
		b.holds(newDoes, "discount", "gift-wrap", "stamp")
		if text := read(b.repo, "price/price.go"); !strings.Contains(text, "what the state takes") || !strings.Contains(text, "shipping int") {
			t.Error(text)
		}
	})
	refused := func(name string, mine map[string]string, files string) {
		t.Run(name, func(t *testing.T) {
			b := shopBench(t, oneLine)
			first := b.shipping(oneLineCard)
			b.growStamp(stampedCard)
			for name, text := range mine {
				write(t, b.repo, name, text)
			}
			b.git("commit", "-q", "-a", "-m", "Mine")
			before := b.git("rev-parse", "HEAD")
			err := b.press(first.ID, true, "")
			if err == nil || !strings.HasSuffix(err.Error(), " in "+files+".") || b.git("rev-parse", "HEAD") != before || b.git("status", "--porcelain") != "" {
				t.Errorf("a real conflict: %v", err)
			}
		})
	}
	refused("but not two sentences", map[string]string{"price/node.json": strings.Replace(stampedCard, oldDoes, "Works out prices.", 1)}, "price/node.json")
	refused("and no other file", map[string]string{"price/price.go": strings.Replace(grownShop["price/price.go"], "wrapped int)", "wrapped, stamps int)", 1)}, "price/node.json, price/price.go")
}

// dropsBranch does with the folder and the card above it what the head of the map does.
func (b *bench) dropsBranch(card string) {
	b.needs.DropBranch = func(_ context.Context, at TreeHead) (gone, changed []string, err error) {
		if err := os.RemoveAll(filepath.Join(b.repo, at.Folder)); err != nil {
			return nil, nil, err
		}
		if card != "" {
			write(b.t, b.repo, "price/node.json", card)
			changed = []string{"price/node.json"}
		}
		return []string{at.Folder + "/doc.go", at.Folder + "/node.json"}, changed, nil
	}
}

const stampWork = "package stamp\n\n// Count gives one stamp for each 1000 cents.\nfunc Count(cents int) int { return cents / 1000 }\n"

// Decline of the work in a new branch, where git itself takes the folder out of the user's branch.
func TestDeclineOfANewBranchInARealRepository(t *testing.T) {
	stamp := func(b *bench) string { return b.git("ls-tree", "-r", "--name-only", "HEAD", "--", "price/stamp") }
	t.Run("the folder above has a card", func(t *testing.T) {
		b := shopBench(t, with(grownShop, map[string]string{"price/node.json": oneLineCard}))
		b.growStamp(stampedCard)
		b.dropsBranch(manyLineCard)
		run := b.works("price/stamp", "Grow the branch price/stamp", map[string]string{"price/stamp/stamp.go": stampWork})
		if err := b.press(run.ID, false, ""); err != nil || stamp(b) != "" {
			t.Fatal(stamp(b), err)
		}
		b.holds(oldDoes, "discount", "gift-wrap")
	})
	t.Run("the folder above never had a card", func(t *testing.T) {
		b := shopBench(t, grownShop)
		for name, text := range stampFiles {
			write(t, b.repo, name, text)
		}
		if err := b.CommitTree(t.Context(), []string{"price/stamp/doc.go", "price/stamp/node.json"}, nil); err != nil {
			t.Fatal(err)
		}
		b.dropsBranch("")
		run := b.works("price/stamp", "Grow the branch price/stamp", map[string]string{"price/stamp/stamp.go": stampWork})
		if err := b.press(run.ID, false, ""); err != nil {
			t.Fatal(err)
		}
		if why := b.run(run.ID).Folder; !strings.Contains(why, "is gone from your branch") {
			t.Errorf("the card says %q", why)
		}
		if _, err := os.Stat(filepath.Join(b.repo, "price", "stamp")); err == nil || stamp(b) != "" || b.git("status", "--porcelain") != "" {
			t.Error("something of it is left: ", stamp(b), b.git("status", "--porcelain"))
		}
		b.builds()
	})
	t.Run("work was accepted in it before", func(t *testing.T) {
		b := shopBench(t, with(grownShop, map[string]string{"price/node.json": oneLineCard}))
		b.growStamp(stampedCard)
		b.needs.DropBranch = func(context.Context, TreeHead) ([]string, []string, error) {
			t.Error("asked to take a folder away in which there is accepted work")
			return nil, nil, nil
		}
		first := b.works("price/stamp", "Grow the branch price/stamp", map[string]string{"price/stamp/stamp.go": stampWork})
		if err := b.press(first.ID, true, ""); err != nil {
			t.Fatal(err)
		}
		second := b.works("price/stamp", "Add half stamps", map[string]string{"price/stamp/half.go": "package stamp\n"})
		if err := b.press(second.ID, false, ""); err != nil {
			t.Fatal(err)
		}
		if got := stamp(b); got != "price/stamp/doc.go\nprice/stamp/node.json\nprice/stamp/stamp.go" {
			t.Errorf("in the branch now: %q", got)
		}
		b.holds(oldDoes, "discount", "gift-wrap", "stamp")
	})
}
