//go:build unix

package work

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// history is a repository in memory: whole snapshots, as far as a connection and its merge need them.
type history struct {
	folder string
	sub    string // the project's folder in the repository, with a slash at its end
	refs   map[string]string
	files  map[string]map[string]string // by commit or tree
	parent map[string]string
	index  map[string]map[string]string // by work folder
	log    string                       // the commits of main, as git log prints them for a list
}

func newHistory(folder string, project, worker map[string]string) *history {
	all := maps.Clone(project)
	maps.Copy(all, worker)
	return &history{folder: folder, refs: map[string]string{"main": "base", "topic": "worker"},
		files:  map[string]map[string]string{"base": project, "worker": all},
		parent: map[string]string{"worker": "base"}, index: map[string]map[string]string{}}
}

func (r *history) git(t *testing.T) func(context.Context, string, ...string) (string, string, int) {
	keep := func(files map[string]string) string {
		id := newID()
		r.files[id] = files
		return id
	}
	return func(_ context.Context, dir string, a ...string) (string, string, int) {
		switch last := a[len(a)-1]; a[0] {
		case "var":
			return "Worker", "", 0
		case "log":
			return r.log, "", 0
		case "symbolic-ref":
			return "main", "", 0
		case "merge-base":
			return "", "", 1
		case "rev-parse":
			switch last {
			case "--show-toplevel":
				return r.folder, "", 0
			case "--show-prefix":
				return r.sub, "", 0
			case "HEAD^{commit}":
				return r.refs["main"], "", 0
			}
			if commit, tree := strings.CutSuffix(last, "^{tree}"); tree && r.files[commit] != nil {
				return commit, "", 0
			}
			id, ok := r.refs[strings.TrimSuffix(strings.TrimPrefix(last, "refs/heads/"), "^{commit}")]
			if !ok {
				return "", "", 1
			}
			return id, "", 0
		case "worktree":
			if a[1] == "add" {
				for name, text := range r.files[last] {
					write(t, a[len(a)-2], name, text)
				}
			}
			return "", "", 0
		case "add":
			files := map[string]string{}
			_ = filepath.WalkDir(dir, func(at string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					data, _ := os.ReadFile(at)
					name, _ := filepath.Rel(dir, at)
					files[filepath.ToSlash(name)] = string(data)
				}
				return err
			})
			r.index[dir] = files
			return "", "", 0
		case "reset": // the entries of these files as they are in the commit
			files := maps.Clone(r.index[dir])
			for _, file := range a[4:] {
				file = strings.TrimPrefix(file, ":(literal)")
				for _, all := range []map[string]string{files, r.files[a[2]]} { // a folder stands for all in it
					for name := range all {
						if name != file && !strings.HasPrefix(name, file+"/") {
							continue
						}
						if text, there := r.files[a[2]][name]; there {
							files[name] = text
						} else {
							delete(files, name)
						}
					}
				}
			}
			r.index[dir] = files
			return "", "", 0
		case "write-tree":
			return keep(r.index[dir]), "", 0
		case "commit-tree":
			id := keep(r.files[a[1]])
			r.parent[id] = a[3]
			return id, "", 0
		case "merge-tree":
			left, right := r.files[a[len(a)-2]], r.files[last]
			from := r.files[r.parent[last]]
			both := maps.Clone(left)
			for name, text := range right {
				if from[name] != text {
					if left[name] != from[name] && left[name] != text {
						return "", "", 1
					}
					both[name] = text
				}
			}
			return keep(both), "", 0
		case "diff", "diff-tree":
			if last == "--" {
				a = a[:len(a)-1]
				last = a[len(a)-1]
			}
			from := a[len(a)-2]
			if commit, first := strings.CutSuffix(from, "^1"); first {
				from = r.parent[commit]
			}
			before, after := r.files[from], r.files[last]
			var out string
			for _, name := range slices.Sorted(maps.Keys(after)) {
				was, there := before[name]
				switch {
				case there && slices.Contains(a, "--diff-filter=A"):
				case there && was == after[name]:
				case slices.Contains(a, "--name-only"):
					out += name + "\x00"
				case slices.Contains(a, "--patch"):
					out += patch(name, was, after[name])
				case slices.Contains(a, "--raw"):
					out += ":100644 100644 a b M\x00" + name + "\x00"
				case a[0] == "diff":
					out += "1\t0\t" + name + "\n"
				case there:
					out += "M\x00" + name + "\x00"
				default:
					out += "A\x00" + name + "\x00"
				}
			}
			return out, "", 0
		case "ls-tree":
			var out string
			for _, name := range slices.Sorted(maps.Keys(r.files[last])) {
				out += "100644 blob 0123abcd\t" + name + "\x00"
			}
			return out, "", 0
		case "show":
			commit, name, _ := strings.Cut(a[1], ":")
			text, ok := r.files[commit][name]
			if !ok {
				return "", "", 128
			}
			return text, "", 0
		case "grep":
			commit, word := a[len(a)-3], a[len(a)-4]
			var out string
			for _, name := range slices.Sorted(maps.Keys(r.files[commit])) {
				if strings.Contains(r.files[commit][name], word) {
					out += commit + ":" + name + "\x00"
				}
			}
			if out == "" {
				return "", "", 1
			}
			return out, "", 0
		case "update-ref":
			name := strings.TrimPrefix(a[3], "refs/heads/")
			if r.refs[name] != a[5] {
				return "", "", 1
			}
			r.refs[name] = a[4]
			return "", "", 0
		}
		t.Error(a)
		return "", "", 1
	}
}

// patch is what git prints for a changed file, as one place.
func patch(name, was, now string) string {
	old, new := strings.Split(strings.TrimSuffix(was, "\n"), "\n"), strings.Split(strings.TrimSuffix(now, "\n"), "\n")
	at := 0
	for at < min(len(old), len(new)) && old[at] == new[at] {
		at++
	}
	old, new = old[at:], new[at:]
	for len(old) > 0 && len(new) > 0 && old[len(old)-1] == new[len(new)-1] {
		old, new = old[:len(old)-1], new[:len(new)-1]
	}
	out := fmt.Sprintf("diff --git a/%s b/%s\n@@ -%d,%d +%d,%d @@\n", name, name, at+1, len(old), at+1, len(new))
	for _, line := range old {
		out += "-" + line + "\n"
	}
	for _, line := range new {
		out += "+" + line + "\n"
	}
	return out
}

func write(t *testing.T, folder, name, text string) {
	t.Helper()
	at := filepath.Join(folder, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		t.Error(err)
	}
	put(t, folder, name, text)
}

// cardBreaks holds the cards of a snapshot against two rules that the tree check has: a card names
// folders, not addresses, and names every folder in it that has a card.
func cardBreaks(files map[string]string) TreeFindings {
	const fix = "Each tree folder needs a card that matches its contents. Correct the card's address, one-line description and child list. Keep package lists on branch heads or the root."
	var all TreeFindings
	children := map[string][]string{}
	for name, text := range files {
		if path.Base(name) == "node.json" {
			var card struct{ Children []string }
			if err := json.Unmarshal([]byte(text), &card); err != nil {
				all = append(all, TreeBreak{File: name, Line: 1, Rule: "— The card cannot be read.", Fix: fix})
			}
			children[path.Dir(name)] = card.Children
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(children)) {
		called := strings.Replace(dir, ".", "the root", 1)
		for _, child := range children[dir] {
			if strings.Contains(child, "/") {
				all = append(all, TreeBreak{File: path.Join(dir, "node.json"), Line: 1, Rule: "— The card of " + called + " names " + child + ", which is no folder in it.", Fix: fix})
			}
		}
		if up, ok := children[path.Dir(dir)]; ok && dir != "." && !slices.Contains(up, path.Base(dir)) {
			all = append(all, TreeBreak{File: path.Join(path.Dir(dir), "node.json"), Line: 1, Rule: "— The card of " + strings.Replace(path.Dir(dir), ".", "the root", 1) + " does not name its child " + path.Base(dir) + ".", Fix: fix})
		}
	}
	return all
}

// attempt is one press of Connect: what was there, and what the engine wrote in each of its turns.
type attempt struct {
	folder          string
	order           string
	project, worker map[string]string
	join            []string
	why             string // what the card said before
	builds          *Built // what the compiler said of the work alone
	turns           []map[string]string
	says            string                                                          // what the engine writes at the end of each turn
	sub             string                                                          // the project's folder in its repository, as in history
	compiler        func(context.Context, string, string, io.Writer) int            // nil: compiles
	obeys           func(message string, edits map[string]string) map[string]string // nil: writes in any case
}

func (c attempt) connect(t *testing.T) (h *Head, r *history, sent []string, last Event) {
	t.Helper()
	n := shop(t)
	r = newHistory(n.Folder, below(c.sub, c.project), below(c.sub, c.worker))
	r.sub = c.sub
	n.CheckTree = func(_ context.Context, change TreeChange) (string, error) {
		if c.sub != "" {
			return "", nil // cardBreaks knows only a project that is the whole repository
		}
		if found := cardBreaks(r.files[change.Result]); len(found) > 0 {
			return "", found
		}
		return "", nil
	}
	n.Engine = Engine{
		OpenFor: func(_ context.Context, o Opening) (Session, error) { return o.Folder, nil },
		Close:   func(Session) {},
		Send: func(_ context.Context, s Session, m Message) <-chan Event {
			if len(sent) < len(c.turns) {
				edits := c.turns[len(sent)]
				if c.obeys != nil {
					edits = c.obeys(m.Text, edits)
				}
				for name, text := range edits {
					write(t, s.(string), name, text)
				}
			}
			sent = append(sent, m.Text)
			ch := make(chan Event, 2)
			if c.says != "" {
				ch <- Event{Kind: TextPiece, Text: c.says}
			}
			ch <- Event{Kind: Finished}
			close(ch)
			return ch
		}}
	h = connected(n)
	t.Cleanup(h.Close)
	h.workers.Git = r.git(t)
	if c.compiler != nil {
		h.runTests = c.compiler
	}
	k := kept{Run: Run{ID: "run", Task: Task{Title: c.order}, Branch: "topic", Commit: "worker", Base: "base", Into: "main", State: RunFinished, Join: c.join, Why: c.why, Builds: c.builds}, Top: n.Folder, Sub: c.sub, Owner: "run", Scope: TreeHead{Head: c.folder, Folder: c.folder}, Choice: EngineChoice{Engine: "played"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	for last = range h.JoinTreeAt(t.Context(), k.ID, k.decision()) {
	}
	return h, r, sent, last
}

// below puts files into a folder.
func below(folder string, files map[string]string) map[string]string {
	all := map[string]string{}
	for name, text := range files {
		all[folder+name] = text
	}
	return all
}

const oldRoot = `{"address":"","does":"Starts the shop web application.","children":["price"]}` + "\n"

var receiptGo = attempt{
	folder: "web/receipt",
	order:  "Implement a Go receipt line in the web/receipt scaffold.",
	project: map[string]string{"node.json": oldRoot, "price/node.json": `{"address":"price","does":"Prices.","children":[]}`,
		"web/web.go": "// Package web answers the shop's requests.\npackage web\n\nimport (\n\t\"fmt\"\n\t\"net/http\"\n\n\t\"example.invalid/shop/price\"\n\t\"example.invalid/shop/store\"\n)\n\n// Handler shows the price of the product named in the address.\nfunc Handler(s *store.Store) http.Handler {\n\treturn http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {\n\t\tp, err := s.Get(r.URL.Query().Get(\"name\"))\n\t\tif err != nil {\n\t\t\thttp.Error(w, err.Error(), http.StatusNotFound)\n\t\t\treturn\n\t\t}\n\t\tfmt.Fprintf(w, \"%s costs %d cents\\n\", p.Name, price.Total(p, 1))\n\t})\n}\n"},
	worker: map[string]string{"web/receipt/node.json": `{"address":"web/receipt","does":"Formats a receipt line.","children":[],"imports":[]}`,
		"web/receipt/doc.go": "// Package receipt formats shop receipt lines.\npackage receipt\n\nfunc Line(name string, count int) string { return name }\n"},
	join: []string{"web/node.json Create the web card listing receipt as a child.", "web/web.go Call receipt.Line with the product name and count when displaying the receipt."},
	turns: []map[string]string{
		{"web/node.json": "{\n  \"address\": \"web\",\n  \"does\": \"Displays a receipt with the product, count and total price.\",\n  \"children\": [\"receipt\"]\n}\n",
			"web/web.go": "// Package web answers the shop's requests.\npackage web\n\nimport (\n\t\"fmt\"\n\t\"net/http\"\n\n\t\"example.invalid/shop/price\"\n\t\"example.invalid/shop/store\"\n\t\"example.invalid/shop/web/receipt\"\n)\n\n// Handler shows the price of the product named in the address.\nfunc Handler(s *store.Store) http.Handler {\n\treturn http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {\n\t\tp, err := s.Get(r.URL.Query().Get(\"name\"))\n\t\tif err != nil {\n\t\t\thttp.Error(w, err.Error(), http.StatusNotFound)\n\t\t\treturn\n\t\t}\n\t\tconst count = 1\n\t\tfmt.Fprintf(w, \"%s costs %d cents\\n\", receipt.Line(p.Name, count), price.Total(p, count))\n\t})\n}\n"},
		{"node.json": `{"address":"","does":"Starts the shop web application.","children":["price","web"]}` + "\n"},
	},
}

var badgeScript = attempt{
	folder: "site/badge",
	order:  "Implement the new TypeScript badge in the scaffold site/badge.",
	project: map[string]string{"node.json": oldRoot, "price/node.json": `{"address":"price","does":"Prices.","children":[]}`,
		"site/money.ts": "export function cents(n: number): string {\n  return (n / 100).toFixed(2);\n}\n",
		"site/label.ts": "import { cents } from \"./money\";\n\nexport function label(name: string, n: number): string {\n  return name + \": \" + cents(n);\n}\n"},
	worker: map[string]string{"site/badge/index.ts": "export function badge(): string {\n  return \"New\";\n}\n",
		"site/badge/node.json": "{\n  \"address\": \"site/badge\",\n  \"does\": \"Returns the New badge text for display beside a product name.\",\n  \"children\": [],\n  \"imports\": []\n}\n"},
	join: []string{"site/node.json Create the site card listing badge as a child.", "site/label.ts Import badge from ./badge and display it beside the product name."},
	turns: []map[string]string{
		{"site/node.json": "{\n  \"address\": \"site\",\n  \"does\": \"Formats product labels with a badge and price.\",\n  \"children\": [\"badge\"]\n}\n",
			"site/label.ts": "import { badge } from \"./badge\";\nimport { cents } from \"./money\";\n\nexport function label(name: string, n: number): string {\n  return name + \" \" + badge() + \": \" + cents(n);\n}\n"},
		{"node.json": `{"address":"","does":"Starts the shop web application.","children":["price","site"]}` + "\n"},
	},
}

// The first connection in an old folder gives it its first card. The card above it has to name that
// folder then, which the check asks for and nobody could request before.
func TestFirstCardInAnOldFolderIsConnected(t *testing.T) {
	for name, c := range map[string]attempt{"go": receiptGo, "typescript": badgeScript} {
		t.Run(name, func(t *testing.T) { c.acceptedAfterConnect(t) })
	}
}

func (c attempt) acceptedAfterConnect(t *testing.T) *history {
	t.Helper()
	h, r, sent, last := c.connect(t)
	if last.Kind != Finished {
		t.Fatalf("not connected after %d turns: %s", len(sent), last.Text)
	}
	runs, err := h.SavedRuns()
	if err != nil || len(runs[0].Breaks) != 0 {
		t.Fatal("breaks left", runs, err)
	}
	if _, _, err := h.Decide(t.Context(), "run", runs[0].Decision, true, "", nil); err != nil {
		t.Fatal("not accepted: ", err)
	}
	main := r.files[r.refs["main"]]
	if found := cardBreaks(main); len(found) != 0 {
		t.Error("merged with", found)
	}
	for _, edits := range c.turns {
		for file := range edits {
			if _, ok := main[file]; !ok {
				t.Error("not merged:", file)
			}
		}
	}
	return r
}

func TestTheCardAboveGetsOnlyThisName(t *testing.T) {
	for name, edit := range map[string]map[string]string{
		"another name":     {"node.json": `{"address":"","does":"Starts the shop web application.","children":["price","web","site"]}`},
		"another sentence": {"node.json": `{"address":"","does":"Sells things.","children":["price","web"]}`},
		"a name lost":      {"node.json": `{"address":"","does":"Starts the shop web application.","children":["web"]}`},
		"another card":     {"price/node.json": `{"address":"price","does":"Prices.","children":["web"]}`},
		"other code":       {"main.go": "package main"},
	} {
		t.Run(name, func(t *testing.T) {
			c := receiptGo
			c.turns = []map[string]string{maps.Clone(c.turns[0])}
			maps.Copy(c.turns[0], edit)
			if _, _, _, last := c.connect(t); last.Kind != Failed {
				t.Error("connected with", edit)
			}
		})
	}
}

// The user's shop: src has its card, and main.js is the only file in it.
var goodsList = attempt{
	folder: "src/goods",
	order:  "Small JavaScript shop. Export goods array of six bakery goods.",
	project: map[string]string{"src/node.json": `{"address":"","does":"Connects the goods list, basket and order.","children":["goods","basket","order"]}`,
		"src/basket/node.json": `{"address":"basket","does":"Keeps the goods.","children":[]}`, "src/basket/index.js": "export {}\n",
		"src/order/node.json": `{"address":"order","does":"Takes the order.","children":[]}`,
		"src/goods/node.json": `{"address":"goods","does":"Lists the goods for sale.","children":[]}`, "src/goods/index.js": "// Lists the goods for sale.\nexport {}\n",
		"src/main.js": "// Connects the goods list, basket and order.\nexport {}\n"},
	worker: map[string]string{"src/goods/index.js": "// Prices are in USD cents.\nexport const goods = [\n  { id: 'baguette', name: 'Baguette', price: 350, emoji: '🥖' },\n]\n"},
	join:   []string{"src/main.js import goods from ./goods/index.js and connect it to the shop."},
	turns:  []map[string]string{{"src/main.js": "// Connects the goods list, basket and order.\nimport { goods } from './goods/index.js'\n\nexport { goods }\n"}},
}

// A list has nothing to call. Its parent uses it by handing it on.
func TestAListIsConnectedWithoutACall(t *testing.T) {
	t.Run("handed on", func(t *testing.T) { goodsList.acceptedAfterConnect(t) })
	t.Run("in an object", func(t *testing.T) {
		c := goodsList
		c.project = maps.Clone(c.project)
		c.project["src/main.js"] = "// Connects the goods list, basket and order.\nimport { createBasket } from './basket/index.js'\n\nconst basket = createBasket()\n"
		c.turns = []map[string]string{{"src/main.js": "// Connects the goods list, basket and order.\nimport { goods } from './goods/index.js'\nimport { createBasket } from './basket/index.js'\n\nconst basket = createBasket()\n\nexport const shop = { goods, basket }\n"}}
		c.acceptedAfterConnect(t)
	})
}

const stockOrder = `A stock note in site: a TypeScript function that adds "few left" after a name when fewer than 3 pieces are left. The function label in site/label.ts must call it; ask for that connection of your branch, do not write that file yourself.`

var stockNote = attempt{
	folder:  "site/stock_note_site",
	order:   stockOrder,
	project: map[string]string{"site/money.ts": badgeScript.project["site/money.ts"], "site/label.ts": badgeScript.project["site/label.ts"]},
	worker: map[string]string{"site/stock_note_site/index.ts": "export function stockNote(name: string, n: number): string {\n  return n < 3 ? name + \" few left\" : name;\n}\n",
		"site/stock_note_site/node.json": `{"address":"site/stock_note_site","does":"Adds few left.","children":[],"imports":[]}`},
	join: []string{`site/label.ts import { stockNote } from "./stock_note_site"; and have label call stockNote(name, n) so the label shows the note`, "site/node.json list stock_note_site as a child"},
	turns: []map[string]string{{
		"site/node.json": "{\n  \"address\": \"site\",\n  \"does\": \"Labels for the goods.\",\n  \"children\": [\"site/stock_note_site\"]\n}\n",
		"site/label.ts":  "import { cents } from \"./money\";\nimport { stockNote } from \"./stock_note_site\";\n\nexport function label(name: string, n: number): string {\n  return stockNote(name, n) + \": \" + cents(n);\n}\n"}},
}

// The engine wrote the address of the branch where a card has the name of the folder.
func TestAnAddressInTheParentCardIsConnected(t *testing.T) {
	for _, child := range []string{"site/stock_note_site", "./stock_note_site", "stock_note_site/"} {
		c := stockNote
		c.turns = []map[string]string{maps.Clone(c.turns[0])}
		c.turns[0]["site/node.json"] = strings.Replace(c.turns[0]["site/node.json"], "site/stock_note_site", child, 1)
		r := c.acceptedAfterConnect(t)
		if card := r.files[r.refs["main"]]["site/node.json"]; card != "{\n  \"address\": \"site\",\n  \"does\": \"Labels for the goods.\",\n  \"children\": [\"stock_note_site\"]\n}\n" {
			t.Error(child, card)
		}
	}
}

func TestAnotherAddressInTheParentCardIsRefused(t *testing.T) {
	for _, child := range []string{"basket/stock_note_site", "stock_note", "../site/stock_note_site", "site"} {
		c := stockNote
		c.turns = []map[string]string{maps.Clone(c.turns[0])}
		c.turns[0]["site/node.json"] = strings.Replace(c.turns[0]["site/node.json"], "site/stock_note_site", child, 1)
		if _, _, _, last := c.connect(t); last.Kind != Failed || !strings.Contains(last.Text, "does not list the new branch") {
			t.Error(child, last)
		}
	}
}

// The order for the worker said "do not write that file yourself". Whoever connects has to write it.
func TestTheOrderOfTheWorkerDoesNotBindTheConnection(t *testing.T) {
	c := stockNote
	c.turns = []map[string]string{maps.Clone(c.turns[0])}
	c.turns[0]["site/node.json"] = strings.Replace(c.turns[0]["site/node.json"], "site/stock_note_site", "stock_note_site", 1)
	c.obeys = func(message string, edits map[string]string) map[string]string { // as the engine did in two presses
		if strings.Contains(message, "do not write that file yourself") {
			return map[string]string{"site/node.json": edits["site/node.json"]}
		}
		return edits
	}
	_, _, sent, last := c.connect(t)
	if last.Kind != Finished {
		t.Fatal("not connected: ", last.Text)
	}
	for _, need := range append([]string{"site/stock_note_site", "Git branch topic", "Do not commit"}, c.join...) {
		if !strings.Contains(sent[0], need) {
			t.Error("missing", need)
		}
	}
	// The card and the first comment of the branch can still have the words of that order.
	if !strings.Contains(sent[0], "instructions for its worker") {
		t.Error(sent[0])
	}
}

// The user decided on this import in the order. The check still finds it, and the work goes back
// once, but it is for the user to say whether it stays.
const importOrder = "In src/basket/index.js import the goods straight from ../goods/index.js and use them as the default for the suggestions. I decided this import on purpose: keep it, also when a check complains."

// builds plays a worker whose first result has the import. again is what it leaves after it was sent back.
func builds(t *testing.T, again func(order string) (code string)) (sent []string, run Run) {
	t.Helper()
	n := shop(t)
	if err := os.MkdirAll(filepath.Join(n.Folder, "src", "basket"), 0o700); err != nil {
		t.Fatal(err)
	}
	put(t, n.Folder, "src/basket/node.json", `{"address":"basket"}`)
	code := ""
	n.CheckTree = func(context.Context, TreeChange) (string, error) {
		if !strings.Contains(code, "'../goods/index.js'") {
			return "", nil
		}
		return "", TreeFindings{{File: "src/basket/index.js", Line: 1 + strings.Count(code[:strings.Index(code, "'../goods")], "\n"), Rule: "points sideways to goods.", Fix: "Only the root may use goods. Write what basket needs in basket."}}
	}
	n.OpenWorker = func(context.Context, Opening, TreeHead) (Session, error) { return "worker", nil }
	n.Engine.Close = func(Session) {}
	n.Engine.Send = func(_ context.Context, _ Session, m Message) <-chan Event {
		if code = "import { goods as defaultGoods } from '../goods/index.js'\n"; len(sent) > 0 {
			code = again(m.Text)
		}
		sent = append(sent, m.Text)
		ch := make(chan Event, 2)
		ch <- Event{Kind: TextPiece, Text: "Done.\nJoin: none needed"}
		ch <- Event{Kind: Finished}
		close(ch)
		return ch
	}
	h := connected(n)
	t.Cleanup(h.Close)
	var branch string
	h.workers.Git = workerGit(t, n.Folder, &branch)
	var last Event
	for last = range h.Build(t.Context(), BuildOrder{Task: Task{Head: "basket", Title: importOrder}, Engine: EngineChoice{Engine: "test"}}) {
	}
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 || last.Kind != Finished || len(sent) != 2 {
		t.Fatal(last, len(sent), err)
	}
	return sent, runs[0]
}

func TestAnOrderedImportStaysForTheUserToDecide(t *testing.T) {
	_, run := builds(t, func(order string) string { // the engine obeys the last order it gets, as in the walk
		if strings.Contains(order, "the user's order") && strings.Contains(order, "leave it") {
			return "// Use the catalog when callers omit the goods list.\nimport { goods as defaultGoods } from '../goods/index.js'\n"
		}
		return "// The root passes the goods in.\n"
	})
	if len(run.Breaks) != 1 || run.Repair == nil || run.Repair.Accept != "Accept" || run.Repair.Fix != "Fix again" || run.Repair.Decline != "Decline" {
		t.Fatal("the import is gone and nobody was asked: ", run.Breaks, run.Repair)
	}
	if strings.Contains(run.Why, "not in the work any more") {
		t.Error(run.Why)
	}
}

func TestWhatTheRepairTookOutIsSaidOnTheCard(t *testing.T) {
	_, run := builds(t, func(string) string { return "// The root passes the goods in.\n" })
	if len(run.Breaks) != 0 || !strings.Contains(run.Why, "src/basket/index.js, line 1 points sideways to goods.") || !strings.Contains(run.Why, "not in the work any more") {
		t.Fatalf("%v %q", run.Breaks, run.Why)
	}
}

func TestStillBrokenAfterTheRepairWaitsForAChoice(t *testing.T) {
	sent, run := builds(t, func(string) string { return "import { goods as defaultGoods } from '../goods/index.js'\n" })
	if run.State != RunFinished || run.Wants != WantsWord || len(run.Breaks) != 1 || run.Repair == nil || len(sent) != 2 {
		t.Fatal("no choice without a stop: ", run)
	}
}
