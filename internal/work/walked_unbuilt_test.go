//go:build unix

package work

import (
	"context"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// The played shop of the walk, before anything was grown in it.
var signShop = map[string]string{
	"go.mod":          giftFee.project["go.mod"],
	"node.json":       giftFee.project["node.json"],
	"main.go":         giftFee.project["main.go"],
	"price/price.go":  giftFee.project["price/price.go"],
	"price/node.json": `{"address":"price","does":"Works out what a customer pays.","children":[]}` + "\n",
	"web/node.json":   giftFee.project["web/node.json"],
	"web/web.go":      giftFee.project["web/web.go"],
}

const (
	signedTotal = "// Package price works out what a customer pays.\npackage price\n\n// Total is the price of n pieces, with 200 cents for each that is signed.\nfunc Total(cents, n, signed int) int { return cents*n + 200*signed }\n"
	signReport  = "Total takes the signed pieces now.\nJoin: web/web.go change the call to price.Total(350, 2, 0)"
	// The real compiler says 7:40; the one that stands for it here counts to the end of the call.
	doesNotBuild = "The project does not build with this work: web/web.go:7:41: not enough arguments in call to price.Total."
)

// ofBranch plays a worker of price that leaves price.go like this, for a project like that.
func ofBranch(t *testing.T, project map[string]string, price string) Run {
	t.Helper()
	h, _ := playedWorker(t, project, "price", "price", nil, signReport)
	play := h.workers.Git
	h.workers.Git = func(ctx context.Context, dir string, a ...string) (string, string, int) {
		if a[0] == "worktree" && a[1] == "add" && slices.Contains(a, "--detach") { // a copy to compile
			files := maps.Clone(project)
			if a[len(a)-1] == "worker" {
				files["price/price.go"] = price
			}
			for name, text := range files {
				write(t, a[len(a)-2], name, text)
			}
			return "", "", 0
		}
		if a[0] == "diff-tree" {
			return "price/price.go\x00", "", 0
		}
		return play(ctx, dir, a...)
	}
	return built(t, h, "price")
}

// A worker gave a function of its branch one more input and asked for the change in web, which
// belongs to another branch. The card had a bright Accept, and main did not build after it.
func TestTheCardSaysThatMainWouldNotBuild(t *testing.T) {
	run := ofBranch(t, signShop, signedTotal)
	if run.State != RunFinished || !strings.HasPrefix(run.Why, doesNotBuild) {
		t.Errorf("%s: %q", run.State, run.Why)
	}
	if run := ofBranch(t, signShop, strings.Replace(signShop["price/price.go"], "cents * n", "n * cents", 1)); strings.Contains(run.Why, "build") {
		t.Error("work that builds: ", run.Why)
	}
	broken := with(signShop, map[string]string{"web/web.go": "package web\n\nfunc Show() { lost() }\n"})
	if run := ofBranch(t, broken, signedTotal); strings.Contains(run.Why, "does not build") {
		t.Error("it did not build before: ", run.Why)
	}
}

// finished is saved work of price, as an earlier Marshal could have left it.
func finished(t *testing.T, price string) (*Head, *history) {
	t.Helper()
	n := shop(t)
	r := newHistory(n.Folder, signShop, map[string]string{"price/price.go": price})
	n.CheckTree = func(context.Context, TreeChange) (string, error) { return "", nil }
	for name, text := range signShop {
		write(t, n.Folder, name, text)
	}
	h := connected(n)
	t.Cleanup(h.Close)
	h.workers.Git = r.git(t)
	k := kept{Run: Run{ID: "run", Task: Task{Title: "A signfee"}, Branch: "topic", Commit: "worker", Base: "base", Into: "main", State: RunFinished, Started: time.Now()},
		Top: n.Folder, Owner: "run", Scope: TreeHead{Head: "price", Folder: "price"}, Choice: EngineChoice{Engine: "played"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	return h, r
}

func TestNothingIsMergedThatWouldBreakMainUnsaid(t *testing.T) {
	accept := func(t *testing.T, h *Head) (Run, error) {
		t.Helper()
		runs, err := h.SavedRuns()
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = h.Decide(t.Context(), "run", runs[0].Decision, true, "", nil)
		runs, _ = h.SavedRuns()
		return runs[0], err
	}
	t.Run("work that nobody compiled", func(t *testing.T) {
		h, r := finished(t, signedTotal)
		run, err := accept(t, h)
		if err == nil || !strings.Contains(err.Error(), strings.TrimSuffix(doesNotBuild, ".")) || r.refs["main"] != "base" {
			t.Fatalf("merged unsaid: %v, main is %s", err, r.refs["main"])
		}
		if run.State != RunFinished || !strings.HasPrefix(run.Why, doesNotBuild) {
			t.Fatalf("%s %q", run.State, run.Why)
		}
		if run, err = accept(t, h); err != nil || run.State != RunAccepted || strings.Contains(run.Why, "does not build") {
			t.Error("the user knows it now and may still accept it: ", err, run.State, run.Why)
		}
	})
	t.Run("the window went away while the compiler ran", func(t *testing.T) {
		h, r := finished(t, signedTotal)
		var told []Happening
		h.needs.Happened = func(n Happening) { told = append(told, n) }
		runs, err := h.SavedRuns()
		if err != nil {
			t.Fatal(err)
		}
		ctx, leave := context.WithCancel(t.Context())
		h.runTests = func(context.Context, string, string, io.Writer) int { leave(); return -1 }
		if _, _, err := h.Decide(ctx, "run", runs[0].Decision, true, "", nil); err == nil || r.refs["main"] != "base" {
			t.Errorf("merged without a verdict: %v, main is %s", err, r.refs["main"])
		}
		if len(told) != 1 || told[0].Title != "A signfee" {
			t.Errorf("%+v", told)
		}
	})
	t.Run("work that builds", func(t *testing.T) {
		h, _ := finished(t, strings.Replace(signShop["price/price.go"], "cents * n", "n * cents", 1))
		if run, err := accept(t, h); err != nil || run.State != RunAccepted {
			t.Error(err, run.State)
		}
	})
	t.Run("a connection, after main has moved", func(t *testing.T) {
		h, r, _, last := moreInputs.connect(t)
		if last.Kind != Finished {
			t.Fatal(last.Text)
		}
		moved := maps.Clone(moreInputs.project)
		moved["web/two.go"] = "package web\n\nimport (\n\t\"example.invalid/shop/price\"\n\t\"example.invalid/shop/store\"\n)\n\n// Two is the price of two.\nfunc Two(p store.Product) int { return price.Total(p, 2) }\n"
		write(t, h.needs.Folder, "go.mod", moved["go.mod"])
		r.files["moved"], r.refs["main"] = moved, "moved"
		run, err := accept(t, h)
		if err == nil || !strings.Contains(err.Error(), "web/two.go:9") || r.refs["main"] != "moved" {
			t.Fatalf("merged unsaid: %v, main is %s", err, r.refs["main"])
		}
		if !strings.Contains(run.Why, "web/two.go:9") {
			t.Fatal(run.Why)
		}
		if run, err = accept(t, h); err != nil || run.State != RunAccepted {
			t.Error(err, run.State)
		}
	})
}

// The worker had broken the callers before the connection was made, and the card said that the
// project had not built before this connection either.
func TestAConnectionSaysWhatTheWorkBroke(t *testing.T) {
	c := giftFee
	c.worker = with(giftFee.worker, map[string]string{"web/web.go": "package web\n\nfunc Show() { lost() }\n"})
	h, _, _, _ := c.after(map[string]string{"price/price.go": strings.NewReplacer("package price\n", "package price\n\nimport \"example.invalid/shop/price/gift\"\n", "return cents * n", "return cents*n + gift.Fee(0)").Replace(c.project["price/price.go"])}).connect(t)
	if runs, err := h.SavedRuns(); err != nil || !strings.Contains(runs[0].Why, "does not build with this connection: web/web.go:3") {
		t.Error(runs[0].Why, err)
	}
}
