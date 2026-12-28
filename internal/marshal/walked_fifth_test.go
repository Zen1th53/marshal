package marshal

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// What users met in the walks after those of walked_fourth_test.go. Only the engine is played.

// smallShop is a new project just after "Start this tree", with the plan that a real engine drew.
// Then the lead wrote the code itself, so the map was not drawn again.
func smallShop(t *testing.T) *wood {
	t.Helper()
	w := plant(t, nil)
	w.playing(`    | {"name":"Shop","does":"Runs the shop.","language":"go","branches":[
    | {"name":"accounts","does":"Keeps the customers.","imports":[]},
    | {"name":"orders","does":"Takes orders.","imports":[]}]}`, `    | {"name":"Shop","does":"Runs a small shop with goods, a basket and orders.","language":"go","branches":[
    | {"name":"goods","does":"Keeps the list of goods with their prices.","imports":[]},
    | {"name":"basket","does":"Holds what a customer has picked and counts the total.","imports":[]},
    | {"name":"orders","does":"Takes an order and keeps it.","imports":[]}]}`,
		"when: start\n  call: marshal-work work_build\n    head: accounts\n    order: Keep customers by their name\n  say: A worker keeps the customers now.\n", "when: start\n  say: I begin.\n")
	w.say("Make a small shop: a list of goods, a basket, an order")
	w.click(w.tree("the plan", waitsForClick), "start", nil)
	w.tree("the tree", func(s web.TreeState) bool { return s.CanGrow && s.Plan == nil })
	w.p.shows("the reply to the start", ended(2))
	w.write("src/goods/goods.go", "package goods\n\ntype Good struct {\n\tID, Name string\n\tPrice int\n}\n\ntype Catalog struct{ Goods []Good }\n")
	w.write("src/basket/basket.go", "package basket\n\ntype Item struct {\n\tName string\n\tPrice, Count int\n}\n\ntype Basket struct{ Items []Item }\n\nfunc (b *Basket) Total() int { return 0 }\n")
	w.write("src/orders/orders.go", "package orders\n\ntype Order struct{ Total int }\n\nfunc Take(total int) Order { return Order{total} }\n")
	w.commit()
	return w
}

// An order that names the file to change is not asked where it belongs, also when it speaks of the
// folder beside it.
func TestANamedFileIsNotAskedAbout(t *testing.T) {
	w := smallShop(t)
	for _, c := range []struct{ order, head string }{
		{"In src/orders/orders.go add a function CountFromBasket that takes a *basket.Basket and counts its pieces; it imports the neighbour src/basket directly.", "orders"},
		{"In src/basket/basket.go add a function AddFromCatalog that takes a *goods.Catalog and an id and puts that good into the basket; it imports the neighbour src/goods directly.", "basket"},
	} {
		if asked, head := w.ordersIn(c.order); len(asked) != 0 || head != c.head {
			t.Errorf("%s\nasked %q, begun in %q", c.order, asked, head)
		}
	}
}

// The user closes the offer of a new branch with "Not now" on the page. The order is left for later
// there, and Activity and Logs do not call it a failed build.
func TestNotNowLeavesTheOrderForLater(t *testing.T) {
	w := keptAsTree(t)
	w.p.do("work", "build", map[string]any{"text": "screens/gift-wrap: a function that gives 200 cents for each wrapped piece."})
	job, question, text := w.p.card()
	if !strings.HasPrefix(text, "Grow the branch screens/gift-wrap for") {
		t.Fatalf("asked %q", text)
	}
	w.p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": "no"})
	said := ""
	soonTrue(t, "the end of the order in the log", func() bool {
		lines, err := w.r.needsOfWeb().Logs.LastLines(50)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range lines {
			if strings.HasPrefix(l.Text, "Build of") && !strings.HasSuffix(l.Text, "” started.") {
				said = l.Text
			}
		}
		return said != ""
	})
	if strings.Contains(said, "failed") || !strings.HasSuffix(said, "was left for later.") {
		t.Errorf("the log says %s", said)
	}
	w.p.until("the order on the page", rawHas("nothing was started"))
}

// The engine that connects a branch asks for leave to change one more file, does not wait for the
// answer and ends its turn. The question stays on the page until the user has pressed, the engine
// hears the answer, and the branch is connected.
func TestAQuestionWhileConnectingWaitsForTheUser(t *testing.T) {
	const allow = "Allow lists/goods.js"
	w := keptAsTree(t)
	w.playing("  say: Refunds are there.\n", asksForRefunds, "when it begins: Connect the branch at", "when it begins: You asked the user\n"+
		writes("main.js", shopLine+refundsLines)+"  wait: 200ms\n"+writes("node.json", `{"does":"Runs the shop.","children":["refunds"]}`)+"  wait: 200ms\n"+
		writes("lists/goods.js", "export const goods = ['refund']")+"  say: The start calls the refunds now.\n\nwhen it begins: Connect the branch at")
	w.ordersRefunds()
	w.heard.mu.Lock()
	w.heard.plays = func(m engines.Message) <-chan engines.Event {
		if !strings.HasPrefix(m.Text, "Connect the branch at") {
			return nil
		}
		out := make(chan engines.Event, 3)
		out <- engines.Event{Kind: engines.KindQuestion, Question: engines.Question{ID: "q1", Text: "May I also edit lists/goods.js? Your file limit excludes it.",
			Choices: []engines.Choice{{ID: "0", Label: allow}, {ID: "1", Label: "Keep the two-file limit"}, {ID: "2", Label: "Skip", No: true}}}}
		out <- engines.Event{Kind: engines.KindQuestion, Question: engines.Question{ID: "q1", Withdrawn: true}}
		out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: "Played"}}
		close(out)
		return out
	}
	w.heard.mu.Unlock()
	w.connect("Give refunds")
	soonTrue(t, "the end of the engine's turn", func() bool {
		return slices.ContainsFunc(w.r.work.Jobs(), func(j work.Job) bool { return j.Question != nil && j.Question.ID != "q1" }) || len(w.r.work.Jobs()) == 0
	})
	if len(w.r.work.Jobs()) == 0 {
		t.Fatalf("the question was gone before the user could press: %s", w.r.runNamed(w.run("the work", "Give refunds", finished).ID).Why)
	}
	job, question, text := w.p.card()
	if !strings.Contains(text, "May I also edit lists/goods.js?") {
		t.Fatalf("asked %q", text)
	}
	w.p.do("work", "answer", map[string]any{"id": job, "question": question, "choice": "0"})
	k := w.isConnected("Give refunds")
	if told := w.heard.message("You asked the user"); !strings.Contains(told, allow) || !strings.Contains(k.Why, "As you allowed, it also changes lists/goods.js") {
		t.Errorf("the engine heard %q, the card says %q", told, k.Why)
	}
}

// Work changes a function that another folder calls, and its worker only asks for the change there.
// The page says before Accept that the project would not build, and so does the terminal. The
// compiler is played.
func TestWorkThatBreaksTheBuildIsToldBeforeAccept(t *testing.T) {
	const broken = "web/web.go:7:40: not enough arguments in call to price.Total"
	w := plant(t, map[string]string{
		"go.mod":          "module example.invalid/shop\n\ngo 1.22\n",
		"price/price.go":  "package price\n\nfunc Total(cents, n int) int { return cents * n }\n",
		"web/web.go":      "package web\n\nimport \"example.invalid/shop/price\"\n\nfunc Show() { println(price.Total(350, 2)) }\n",
		"main.go":         "package main\n\nimport \"example.invalid/shop/web\"\n\nfunc main() { web.Show() }\n",
		"node.json":       `{"address":"","does":"Runs the shop.","children":["price","web"]}` + "\n",
		"price/node.json": `{"address":"price","does":"Works out what a customer pays.","children":[]}` + "\n",
		"web/node.json":   `{"address":"web","does":"Shows prices.","children":[]}` + "\n",
	})
	compiler := "#!/bin/sh\nwhile read -r line; do case \"$line\" in *'signed bool'*) echo '" + broken + "'; exit 1;; esac; done < price/price.go\n"
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "go"), []byte(compiler), 0o700); err != nil {
		t.Fatal(err)
	}
	w.playing("when: customers\n", "when: signfee\n"+writes("price/price.go", "package price\n\nfunc Total(cents, n int, signed bool) int { return cents * n }")+
		"  say\n    | Total takes the fee.\n    |\n    | Join: web/web.go pass false to Total\n\nwhen: customers\n")
	if asked, head := w.ordersIn("A signfee inside the total of price/price.go"); len(asked) != 0 || head != "price" {
		t.Fatalf("asked %q, begun in %q", asked, head)
	}
	k := w.run("the work", "A signfee", finished)
	if !k.Unbuilt {
		t.Error("the page is not told that Accept breaks the build")
	}
	for window, why := range map[string]string{"page": k.Why, "terminal": w.onGlass(k).Why} {
		if !strings.Contains(why, "The project does not build with this work: "+broken) || !strings.Contains(why, "or the project does not build with this work") || strings.Contains(why, "may do nothing") {
			t.Errorf("the %s says %q", window, why)
		}
	}
}

// A worker is told to run the tree check only where there is an accepted map to compare with. Before
// that every report said that the tree could not be checked.
func TestAWorkerIsToldToCheckOnlyAgainstAnAcceptedMap(t *testing.T) {
	const check = "Run the tree check"
	w := keptAsTree(t)
	order := func(words, title string) string {
		t.Helper()
		body := w.at("screens")
		body["action"], body["words"] = "order", words
		if got := w.p.ask("/api/do", body); got["status"] != "done" {
			t.Fatalf("%v", got)
		}
		w.run("the work", title, finished)
		return w.heard.message(words)
	}
	if told := order("Add a greeting", "greeting"); told == "" || strings.Contains(told, check) {
		t.Errorf("nobody has accepted a map, and the worker is told: %s", told)
	}
	if why := w.accept(w.run("the work", "greeting", finished)); why != "" {
		t.Fatal(why)
	}
	m, err := w.r.mapped.Map()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.r.mapped.Accept(m.Revision, m.Digest); err != nil {
		t.Fatal(err)
	}
	if told := order("Add the second one", "second"); !strings.Contains(told, check) {
		t.Errorf("there is an accepted map, and the worker is told: %s", told)
	}
}

// Work was compiled when it ended, and then the user's branch moved on so that it would break there.
// Accept compiles again, for as long as that takes, and merges nothing the first time; the other
// parts of the window go on meanwhile. The next Accept merges. The compiler is played.
func TestAcceptCompilesAgainAfterTheBranchMoved(t *testing.T) {
	const broken = "web/web.go:5:35: not enough arguments in call to price.Total"
	for _, window := range []string{"page", "terminal"} {
		t.Run("in the "+window, func(t *testing.T) {
			w := plant(t, map[string]string{
				"go.mod":          "module example.invalid/shop\n\ngo 1.22\n",
				"price/price.go":  "package price\n\nfunc Total(cents, n int) int { return cents * n }\n",
				"web/web.go":      "package web\n\nfunc Show() {}\n",
				"main.go":         "package main\n\nimport \"example.invalid/shop/web\"\n\nfunc main() { web.Show() }\n",
				"node.json":       `{"address":"","does":"Runs the shop.","children":["price","web"]}` + "\n",
				"price/node.json": `{"address":"price","does":"Works out what a customer pays.","children":[]}` + "\n",
				"web/node.json":   `{"address":"web","does":"Shows prices.","children":[]}` + "\n",
			})
			marks := t.TempDir() // the compiler says that it has begun, and ends when it may
			compiler := "#!/bin/sh\nhas() { while read -r line; do case \"$line\" in *\"$1\"*) return 0;; esac; done; return 1; }\n" +
				"if has 'signed bool' < price/price.go && has 'price.Total' < web/web.go; then : > '" + marks + "/begun'; n=0; while [ ! -e '" + marks + "/on' ] && [ $n -lt 600 ]; do n=$((n+1)); /bin/sleep 0.1; done; echo '" + broken + "'; exit 1; fi\nexit 0\n"
			if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "go"), []byte(compiler), 0o700); err != nil {
				t.Fatal(err)
			}
			w.playing("when: customers\n", "when: signfee\n"+writes("price/price.go", "package price\n\nfunc Total(cents, n int, signed bool) int { return cents * n }")+"  say: Total takes the fee.\n\nwhen: customers\n")
			if asked, head := w.ordersIn("A signfee inside the total of price/price.go"); len(asked) != 0 || head != "price" {
				t.Fatalf("asked %q, begun in %q", asked, head)
			}
			k := w.run("the work", "A signfee", finished)
			if k.Unbuilt || strings.Contains(k.Why, "does not build") {
				t.Fatalf("it builds, and the card says %q", k.Why)
			}
			w.write("web/web.go", "package web\n\nimport \"example.invalid/shop/price\"\n\nfunc Show() { println(price.Total(350, 2)) }\n")
			w.commit()
			accept := func(k web.Run) string {
				if window == "page" {
					return w.accept(k)
				}
				if _, err := w.r.needsOfTerminal(nil).Work.Accept(t.Context(), k.ID, w.onGlass(k).Decision, ""); err != nil {
					return err.Error()
				}
				return ""
			}
			refused := make(chan string, 1)
			go func() { refused <- accept(k) }()
			soonTrue(t, "the compiler", func() bool { _, err := os.Stat(filepath.Join(marks, "begun")); return err == nil })
			began := time.Now()
			if _, err := w.r.needsOfWeb().Work.Runs(); err != nil || time.Since(began) > 30*time.Second {
				t.Errorf("the list of work waits for the compiler: %v %v", time.Since(began), err)
			}
			if err := os.WriteFile(filepath.Join(marks, "on"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if why := next(t, refused); !strings.HasPrefix(why, "Nothing was merged yet. ") || !strings.Contains(why, broken) || strings.Contains(w.read("price/price.go"), "signed") {
				t.Fatalf("the first Accept says %q", why)
			}
			if k = w.run("the work", "A signfee", finished); !k.Unbuilt || !strings.HasPrefix(k.Why, "The project does not build with this work: "+broken) {
				t.Errorf("the card says %q", k.Why)
			}
			if why := accept(k); why != "" || !strings.Contains(w.read("price/price.go"), "signed") {
				t.Errorf("not merged by the second Accept: %q", why)
			}
		})
	}
}

// Marshal is closed while an Accept waits for the compiler. It does not wait minutes for that, and
// nothing is merged.
func TestClosingDoesNotWaitForTheCompiler(t *testing.T) {
	for _, window := range []string{"page", "terminal"} {
		t.Run("Accept in the "+window, func(t *testing.T) {
			w := plant(t, map[string]string{
				"go.mod":          "module example.invalid/shop\n\ngo 1.22\n",
				"main.go":         "package main\n\nfunc main() {}\n",
				"price/price.go":  "package price\n\nfunc Total(cents, n int) int { return cents * n }\n",
				"node.json":       `{"address":"","does":"Runs the shop.","children":["price"]}` + "\n",
				"price/node.json": `{"address":"price","does":"Works out what a customer pays.","children":[]}` + "\n",
			})
			marks := t.TempDir()
			compiler := "#!/bin/sh\n[ -e '" + marks + "/slow' ] || exit 0\n: > '" + marks + "/begun'\nexec /bin/sleep 25\n"
			if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "go"), []byte(compiler), 0o700); err != nil {
				t.Fatal(err)
			}
			w.playing("when: customers\n", "when: signfee\n"+writes("price/price.go", "package price\n\nfunc Total(cents, n int, signed bool) int { return cents * n }")+"  say: Total takes the fee.\n\nwhen: customers\n")
			w.ordersIn("A signfee inside the total of price/price.go")
			k := w.run("the work", "A signfee", finished)
			w.write("notes.md", "Mine.\n")
			w.commit()
			if err := os.WriteFile(filepath.Join(marks, "slow"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				if window == "page" {
					body := fmt.Sprintf(`{"section":"work","action":"accept","id":%q,"decision":%q}`, k.ID, k.Decision)
					q, _ := http.NewRequest("POST", w.p.base+"/api/do", strings.NewReader(body))
					q.Header.Set("Authorization", "Bearer "+w.p.bearer)
					q.Header.Set("Origin", w.p.base)
					q.Header.Set("Content-Type", "application/json")
					if reply, err := w.p.client().Do(q); err == nil { // the window may be gone before it answers
						reply.Body.Close()
					}
				} else {
					w.r.needsOfTerminal(nil).Work.Accept(w.r.life, k.ID, w.onGlass(k).Decision, "")
				}
			}()
			soonTrue(t, "the compiler", func() bool { _, err := os.Stat(filepath.Join(marks, "begun")); return err == nil })
			began := time.Now()
			w.r.close()
			if took := time.Since(began); took > 12*time.Second {
				t.Errorf("closing took %v", took)
			}
			<-done
			if strings.Contains(w.read("price/price.go"), "signed") {
				t.Error("merged after all")
			}
		})
	}
}
