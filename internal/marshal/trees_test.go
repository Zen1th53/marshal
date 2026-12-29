package marshal

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// Projects that are built as a tree, through the requests of the page. Only the engine is
// played; its script is trees.play.

// tangled is a project whose folders reach into each other.
var tangled = map[string]string{
	"main.js":           "import './screens/shop.js'\n",
	"screens/shop.js":   "import '../lists/goods.js'\n",
	"lists/goods.js":    "import '../screens/shop.js'\n",
	"lists/old/kept.js": "export const kept = 1\n",
}

// grown is one that is a tree already.
var grown = map[string]string{
	"main.js":         "import './screens/shop.js'\nimport './lists/goods.js'\n",
	"screens/shop.js": "export const shop = 1\n",
	"lists/goods.js":  "export const goods = []\n",
}

type wood struct {
	*testing.T
	r             *root
	p             *page
	git           string
	folder, state string
	heard         *listening
}

// plant opens Marshal in a project with these files, all of them in one commit.
func plant(t *testing.T, files map[string]string) *wood {
	t.Helper()
	w := &wood{T: t, git: gitHere(t), folder: t.TempDir(), state: t.TempDir()}
	alone(t)
	onlyGit(t, w.git)
	settingsOfGit(t, hasName)
	script, err := filepath.Abs("trees.play")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MARSHAL_PLAYED_ENGINE", script)
	for name, text := range files {
		w.write(name, text)
	}
	if len(files) > 0 {
		w.says("init", "-q", "-b", "main")
		w.commit()
	}
	w.open()
	t.Cleanup(func() { w.r.close() })
	return w
}

func (w *wood) open() {
	w.Helper()
	w.Setenv(stateVariable, w.state) // the played engine starts the tool servers in this process
	head := engines.New()
	head.StartWith(serveHere)
	w.heard = &listening{engineBranch: head}
	w.r = beginEmpty(w.T, w.heard, w.folder, w.state)
	w.p = visit(w.T, w.r)
	w.p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
}

// restart closes Marshal and opens it again on what it has kept.
func (w *wood) restart() {
	w.Helper()
	w.r.close()
	w.open()
}

func (w *wood) write(name, text string) {
	w.Helper()
	file := filepath.Join(w.folder, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		w.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		w.Fatal(err)
	}
}

func (w *wood) has(name string) bool {
	_, err := os.Stat(filepath.Join(w.folder, name))
	return err == nil
}

func (w *wood) says(args ...string) string {
	w.Helper()
	cmd := exec.Command(w.git, args...)
	cmd.Dir = w.folder
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0") // a status asked meanwhile would keep Marshal from committing
	var warned strings.Builder                             // no part of the answer
	cmd.Stderr = &warned
	out, err := cmd.Output()
	if err != nil {
		w.Fatalf("git %v: %v %s%s", args, err, out, &warned)
	}
	return strings.TrimSpace(string(out))
}

func (w *wood) commit() {
	w.Helper()
	w.says("add", "-A")
	w.says("commit", "-q", "-m", "Mine")
}

// tree waits until the page shows the project so.
func (w *wood) tree(what string, ok func(web.TreeState) bool) (s web.TreeState) {
	w.Helper()
	w.p.shows(what, func(f frame) bool {
		var d struct {
			Places struct{ Tree *web.TreeState }
		}
		if json.Unmarshal([]byte(f.raw), &d) != nil || d.Places.Tree == nil {
			return false
		}
		s = *d.Places.Tree
		return ok(s)
	})
	return s
}

// press is one click on the card of the tree. It returns why it was refused.
func (w *wood) press(s web.TreeState, kind string, more map[string]any) (refused string) {
	w.Helper()
	body := map[string]any{"section": "tree", "action": kind, "version": s.Version}
	for k, v := range more {
		body[k] = v
	}
	got := w.p.ask("/api/do", body)
	if got["status"] == "done" {
		return ""
	}
	refused, _ = got["text"].(string)
	return refused
}

func (w *wood) click(s web.TreeState, kind string, more map[string]any) {
	w.Helper()
	if why := w.press(s, kind, more); why != "" {
		w.Fatalf("%s: %s", kind, why)
	}
}

func (w *wood) say(text string) {
	w.Helper()
	w.p.say(w.p.shows("the card of the message", func(f frame) bool { return f.Act.Tokens["say"] != "" }), text)
}

// run waits for the run with that title until ok.
func (w *wood) run(what, title string, ok func(web.Run) bool) (found web.Run) {
	w.Helper()
	soonTrue(w.T, what, func() bool {
		all, err := w.r.needsOfWeb().Work.Runs()
		if err != nil {
			w.Fatal(err)
		}
		at := slices.IndexFunc(all, func(k web.Run) bool { return strings.Contains(k.Task.Title, title) })
		if at < 0 {
			return false
		}
		if found = all[at]; found.State != web.RunRunning && !ok(found) {
			w.Fatalf("%s: %+v", what, found)
		}
		return ok(found)
	})
	return found
}

// later is run for what comes after a finished state that still shows the old thing.
func (w *wood) later(what, title string, ok func(web.Run) bool) (found web.Run) {
	w.Helper()
	soonTrue(w.T, what, func() bool {
		found = w.run("the work", title, func(web.Run) bool { return true })
		return ok(found)
	})
	return found
}

func finished(k web.Run) bool { return k.State == web.RunFinished }

func (w *wood) accept(k web.Run) (refused string) {
	w.Helper()
	got := w.p.ask("/api/do", map[string]any{"section": "work", "action": "accept", "id": k.ID, "decision": k.Decision})
	if got["status"] == "done" {
		return ""
	}
	refused, _ = got["text"].(string)
	return refused
}

// study presses the offer and waits for the proposal.
func (w *wood) study() web.TreeState {
	w.Helper()
	w.click(w.tree("the offer", func(s web.TreeState) bool { return s.Offer.Study != "" }), "study", nil)
	return w.tree("the proposal", func(s web.TreeState) bool {
		if !s.Running && s.Failure != "" {
			w.Fatalf("not studied: %s", s.Failure)
		}
		return s.Study != nil && !s.Running
	})
}

// An empty folder: the lead asks for the plan of a first tree when something is to be built,
// nothing is written before the click, and then the first work is done in its own branch by a
// worker that is told the protocol.
func TestNewProjectBeginsAsATree(t *testing.T) {
	w := plant(t, nil)
	w.say("Make a small shop")
	s := w.tree("the plan", func(s web.TreeState) bool { return s.Plan != nil })
	if s.Plan.Start != "Start this tree" || s.Plan.Change != "Change the plan" || !strings.Contains(s.Plan.Text, "accounts: Keeps the customers.") || s.Offer.Show {
		t.Fatalf("%+v %+v", s.Plan, s.Offer)
	}
	if all, _ := os.ReadDir(w.folder); len(all) != 0 {
		t.Fatalf("written before the click: %v", all)
	}
	w.p.shows("the end of the reply", ended(1))

	// The plan is changed by the next message, and waits over a restart.
	w.click(s, "change", nil)
	if w.r.lookAtTree(nil); w.r.treeNow().Plan == nil {
		t.Fatal("the user cannot read what is to be changed")
	}
	w.say("Without a cellar")
	w.p.shows("the end of the second reply", ended(2))
	s = w.tree("the plan again", func(s web.TreeState) bool { return s.Plan != nil })
	old := s.Version
	w.restart()
	s = w.tree("the plan after a restart", func(s web.TreeState) bool { return s.Plan != nil })
	if old >= s.Version {
		t.Fatalf("a page of the last start could press: %d %d", old, s.Version)
	}

	w.click(s, "start", nil)
	if s = w.tree("the tree", func(s web.TreeState) bool { return s.CanGrow }); s.Plan != nil {
		t.Fatalf("still asked: %+v", s)
	}
	for _, card := range []string{"src/node.json", "src/accounts/node.json", "src/orders/node.json"} {
		if !w.has(card) {
			t.Errorf("no card %s", card)
		}
	}
	if left := w.says("status", "--porcelain"); left != "" {
		t.Errorf("not in the first commit: %s", left)
	}
	k := w.run("the first work", "Keep customers", finished)
	if files := w.says("diff", "--name-only", k.Branch+"~1", k.Branch); files != "src/accounts/customers.go" {
		t.Errorf("it changed %q", files)
	}
	if order := w.heard.message("Keep customers"); !strings.Contains(order, `Your folder is "src/accounts". Your card is "src/accounts/node.json".`) {
		t.Errorf("the worker was not told the protocol: %s", order)
	}
	all, err := w.r.conversation.Conversations()
	if err != nil || len(all) != 1 {
		t.Fatalf("%+v %v", all, err)
	}
	c, err := w.r.conversation.Open(all[0].ID)
	if err != nil || len(c.Turns) != 3 || c.Turns[2].Text != "Start this tree.\n\nMake a small shop\n\nWithout a cellar" {
		t.Fatalf("the request went out so: %+v %v", c.Turns, err)
	}
	if why := w.accept(k); why != "" || !w.has("src/accounts/customers.go") {
		t.Fatalf("not merged: %s", why)
	}
}

// The first message in an empty folder is answered at once like any other, and nothing is planned.
// Meanwhile another conversation gets its answer too.
func TestWordsInAnEmptyFolder(t *testing.T) {
	w := plant(t, nil)
	w.playing("when: small\n", "when: minutes\n  wait: 3s\n  say: A day has 1440 minutes.\n\nwhen: small\n")
	w.say("How many minutes has a day")
	w.p.until("that it is being answered", func(f frame) bool { return w.heard.message("How many minutes") != "" })
	other := visit(t, w.r)
	other.conversation(other.shows("the page", func(f frame) bool { return f.Conversation.ID != "" }), "new", "")
	first := w.talks()["How many minutes has a day"]
	other.say(other.shows("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 && f.Act.Tokens["say"] != "" }), "And how are you")
	if f := other.until("the reply", ended(1)); !strings.Contains(said(f), "Hello to you too.") {
		t.Fatalf("%+v", f.Thread)
	}
	if c, err := w.r.conversation.Open(first); err != nil || len(c.Turns) != 1 || c.Turns[0].State == conversation.TurnFinished {
		t.Fatalf("the second conversation had to wait: %+v %v", c, err)
	}
	soonTrue(t, "the first reply", func() bool {
		c, err := w.r.conversation.Open(first)
		return err == nil && len(c.Turns[0].Reply) > 0 && strings.Contains(c.Turns[0].Reply[0].Text, "1440 minutes")
	})
	s := w.tree("the click for a plan", func(s web.TreeState) bool { return s.CanPlan })
	if s.Plan != nil || s.Running || s.Failure != "" || w.heard.message("Plan the first folders") != "" {
		t.Fatalf("planned unasked: %+v", s)
	}
}

// The user asks for the plan with one click; nobody has to be told of trees for that.
func TestPlanIsAClick(t *testing.T) {
	w := plant(t, nil)
	if s := w.tree("the page", func(web.TreeState) bool { return true }); s.CanPlan {
		t.Fatal("there is nothing yet that could be planned")
	}
	w.say("Something nice for my neighbours")
	w.p.until("the reply", ended(1))
	w.click(w.tree("the click for a plan", func(s web.TreeState) bool { return s.CanPlan }), "plan", w.lastSaid("Something nice for my neighbours"))
	s := w.tree("the plan", func(s web.TreeState) bool { return s.Plan != nil && !s.Running })
	if all, _ := os.ReadDir(w.folder); len(all) != 0 || !strings.Contains(w.heard.message("Plan the first folders"), "Something nice for my neighbours") {
		t.Fatalf("%v %+v", all, s)
	}
	w.click(s, "start", nil)
	w.tree("the tree", func(s web.TreeState) bool { return s.CanGrow })
	w.run("the first work", "Keep customers", finished)
}

// The lead writes files itself under its permission mode, in a project that is kept as a tree and
// while a plan waits in an empty one.
func TestTheLeadWritesItself(t *testing.T) {
	for name, begin := range map[string]func(*wood){
		"in a tree": func(*wood) {},
		"beside a plan": func(w *wood) {
			w.say("Make a small shop")
			w.p.until("the reply", ended(1))
			w.tree("the plan", func(s web.TreeState) bool { return s.Plan != nil })
		},
	} {
		t.Run(name, func(t *testing.T) {
			turn, w := 1, (*wood)(nil)
			if name == "in a tree" {
				w = keptAsTree(t)
			} else {
				w, turn = plant(t, nil), 2
			}
			begin(w)
			w.say("Write it yourself")
			w.p.until("the reply", ended(turn))
			if !strings.Contains(w.read("lists/own.js"), "own = 1") {
				t.Fatal("not written")
			}
			if all, _ := w.r.work.SavedRuns(); len(all) != 0 {
				t.Fatalf("a worker was hired: %+v", all)
			}
			if name != "in a tree" && w.r.treeNow().Failure != "" {
				t.Fatalf("%+v", w.r.treeNow())
			}
		})
	}
}

// An old project whose folders reach into each other: nothing is read before the click, the
// study can be stopped, and what it finds makes the proposal. New work grows beside the old
// code, and what reaches sideways is the user's to decide.
func TestOldProjectGrowsBesideItself(t *testing.T) {
	w := plant(t, tangled)
	s := w.tree("the offer", func(s web.TreeState) bool { return s.Offer.Show })
	if s.Offer.Study != "Study this project" || s.Offer.Later != "Not now" || s.Study != nil || w.r.mapped.Indexed() {
		t.Fatalf("%+v", s)
	}
	if _, err := w.r.mapped.Map(); err == nil {
		t.Fatal("a map was drawn unasked")
	}
	w.click(s, "study", nil)
	s = w.tree("the progress", func(s web.TreeState) bool { return s.Running && s.Progress != "" })
	w.click(s, "stop", nil)
	s = w.tree("the end", func(s web.TreeState) bool { return !s.Running && s.Progress == "Stopped." })
	if s.Study != nil || s.Offer.Study == "" {
		t.Fatalf("%+v", s)
	}
	w.click(s, "study", nil)
	w.tree("the second study", func(s web.TreeState) bool { return s.Running && s.Progress != "" })
	w.restart() // in the middle of it: nothing half read is kept, and it can be asked for again
	if s = w.tree("the page after a restart", func(web.TreeState) bool { return true }); s.Running || s.Study != nil || s.Offer.Study == "" {
		t.Fatalf("%+v", s)
	}
	w.click(s, "study", nil)
	s = w.tree("the proposal", func(s web.TreeState) bool { return s.Study != nil && !s.Running })
	p := s.Study.Proposal
	if p.Choice != "Grow new features as new branches" || p.Leave != "Leave it as it is" || p.Ask != "Why this way?" ||
		!strings.Contains(p.Why, "screens and lists reach into each other") && !strings.Contains(p.Why, "lists and screens reach into each other") ||
		!slices.ContainsFunc(s.Study.Findings, func(f string) bool { return strings.Contains(f, "screens/shop.js, line 1") }) {
		t.Fatalf("%+v", s.Study)
	}
	w.restart()
	s = w.tree("the proposal after a restart", func(s web.TreeState) bool { return s.Study != nil && !s.Study.Saved && s.Chosen == "" })
	w.click(s, "choose", map[string]any{"choice": p.Choice})
	s = w.tree("the choice", func(s web.TreeState) bool { return s.Chosen == p.Choice && s.CanGrow })
	if left := w.says("status", "--porcelain"); left != "" {
		t.Fatalf("the old project was changed: %s", left)
	}

	w.click(s, "suggest", map[string]any{"words": "basket"})
	w.tree("the suggestion", func(s web.TreeState) bool { return s.Suggestion != nil })
	w.restart()
	s = w.tree("the suggestion after a restart", func(s web.TreeState) bool { return s.Suggestion != nil })
	if s.Suggestion.Question != "Grow basket under the root?" || s.Suggestion.Yes != "Grow this branch" || s.Suggestion.No != "Not now" {
		t.Fatalf("%+v", s.Suggestion)
	}
	w.click(s, "grow", nil)
	w.tree("no question any more", func(s web.TreeState) bool { return s.Suggestion == nil })
	if !w.has("basket/node.json") {
		t.Fatal("the branch has no card")
	}
	k := w.broken()
	if !slices.ContainsFunc(k.Tree.Findings, func(f web.TreeFinding) bool { return f.Existing }) {
		t.Fatalf("what was there before is not shown: %+v", k.Tree)
	}
	if why := w.decides(k, "decline", nil); why != "" || strings.Contains(w.read("basket/index.js"), "lists") {
		t.Fatalf("not put aside: %q", why)
	}

	// The engine of a conversation orders work in a branch that is not there yet.
	w.say("Please refund")
	f := w.p.until("the question", asks)
	if !strings.Contains(f.raw, "Grow the branch refunds for “Give refunds”?") {
		t.Fatalf("%+v", f.Decision)
	}
	w.p.decide(f, "Grow this branch", "")
	k = w.run("the work in the new branch", "Give refunds", finished)
	if why := w.accept(k); why != "" || !w.has("refunds/index.js") {
		t.Fatalf("not merged: %s", why)
	}
}

func (w *wood) read(name string) string {
	data, _ := os.ReadFile(filepath.Join(w.folder, name))
	return string(data)
}

// A project that is a tree already is kept one.
func TestTreeIsKept(t *testing.T) {
	w := plant(t, grown)
	s := w.study()
	if p := s.Study.Proposal; p.Choice != "Keep it a tree" || !strings.Contains(p.Why, "no link that breaks a tree") {
		t.Fatalf("%+v", p)
	}
	w.click(s, "choose", map[string]any{"choice": "Keep it a tree"})
	w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })
	w.restart()
	if s = w.tree("the choice after a restart", func(web.TreeState) bool { return true }); s.Chosen != "Keep it a tree" || !s.CanGrow {
		t.Fatalf("%+v", s)
	}
	w.p.do("work", "build", map[string]any{"text": "Add a greeting to screens/shop.js"})
	k := w.run("the work", "greeting", finished)
	if k.Tree != nil {
		t.Errorf("clean work has findings: %+v", k.Tree)
	}
	if why := w.accept(k); why != "" || !w.has("screens/greeting.js") {
		t.Fatalf("not merged: %s", why)
	}

	// What cannot be followed is said, and the user decides by the usual click.
	w.p.do("work", "build", map[string]any{"text": "Add a puzzle to screens/shop.js"})
	k = w.run("the unclear work", "puzzle", finished)
	if k.Tree == nil || !k.Tree.Unclear || k.Tree.Refused || k.Tree.First == "" {
		t.Fatalf("not told: %+v", k.Tree)
	}
	if why := w.accept(k); why != "" || !w.has("screens/puzzle.js") {
		t.Fatalf("not merged: %s", why)
	}
}

// Not now is remembered, and the study can still be reached.
func TestOfferIsPutOff(t *testing.T) {
	w := plant(t, tangled)
	w.click(w.tree("the offer", func(s web.TreeState) bool { return s.Offer.Show }), "later", nil)
	w.tree("no offer", func(s web.TreeState) bool { return !s.Offer.Show && s.Offer.Study != "" })
	w.restart()
	if s := w.tree("the page", func(web.TreeState) bool { return true }); s.Offer.Show || s.Offer.Study == "" {
		t.Fatalf("%+v", s.Offer)
	}
}

// A project that was never studied, and one that stays as it is, are built as if there were
// no tree at all: the worker is told the same, gets the same tools and changes what it wants.
func TestBuildsAsBefore(t *testing.T) {
	type told struct {
		text, mode string
		tools      []string
		files      string
	}
	build := func(t *testing.T, before func(*wood)) told {
		w := plant(t, tangled)
		before(w)
		w.p.do("work", "build", map[string]any{"text": "Add a greeting"})
		k := w.run("the work", "greeting", finished)
		if k.Tree != nil {
			t.Errorf("it was checked: %+v", k.Tree)
		}
		saved := w.r.runNamed(k.ID)
		if saved.Task.Head != "" || saved.Task.Reference != "" {
			t.Errorf("it has a place: %+v", saved.Task)
		}
		out := told{files: w.says("diff", "--name-only", "main", k.Branch), text: strings.ReplaceAll(w.heard.message("Add a greeting"), k.Branch, "-")}
		order := w.heard.worker(w.folder)
		out.mode = order.Mode
		for _, s := range order.Tools {
			line := s.Name + " " + strings.Join(s.Args, " ")
			for _, own := range []string{w.folder, w.state, order.Folder} {
				line = strings.ReplaceAll(line, own, "-")
			}
			out.tools = append(out.tools, wordsOnly(line))
		}
		if why := w.accept(k); why != "" || !w.has("screens/greeting.js") {
			t.Fatalf("not merged: %s", why)
		}
		return out
	}
	all := map[string]told{}
	for name, before := range map[string]func(*wood){
		"without": func(w *wood) {
			// Marshal cannot open the map, and connects nothing of the tree.
			place, err := w.r.opened.Place("architecture")
			if err != nil {
				w.Fatal(err)
			}
			w.r.close()
			if err := os.RemoveAll(place); err != nil {
				w.Fatal(err)
			}
			if err := os.WriteFile(place, nil, 0o600); err != nil {
				w.Fatal(err)
			}
			w.open()
			if w.r.mapped != nil {
				w.Fatal("the map is there")
			}
		},
		"never studied": func(*wood) {},
		"left as it is": func(w *wood) {
			w.click(w.study(), "choose", map[string]any{"choice": "Leave it as it is"})
			w.tree("the choice", func(s web.TreeState) bool { return s.Chosen == "Leave it as it is" && !s.CanGrow })
			w.restart()
			if s := w.tree("the choice after a restart", func(web.TreeState) bool { return true }); s.Chosen != "Leave it as it is" || s.CanGrow || s.Offer.Show {
				w.Fatalf("%+v", s)
			}
		},
	} {
		t.Run(name, func(t *testing.T) { all[name] = build(t, before) })
	}
	never, left, without := all["never studied"], all["left as it is"], all["without"]
	if !slices.Equal(left.tools, never.tools) {
		t.Errorf("not the same tools:\n%q\n%q", never.tools, left.tools)
	}
	never.tools = slices.DeleteFunc(never.tools, func(s string) bool { return strings.HasPrefix(s, "marshal-lookup") }) // it reads the map
	if !slices.Equal(never.tools, without.tools) || len(without.tools) == 0 {
		t.Errorf("not the same tools:\n%q\n%q", without.tools, never.tools)
	}
	for _, one := range []told{never, left} {
		if one.text != without.text || one.mode != without.mode || one.files != without.files {
			t.Errorf("not the same:\n%+v\n%+v", without, one)
		}
	}
	if strings.Contains(without.text, "tree") || !strings.Contains(without.text, "Add a greeting") || without.files != "screens/greeting.js" {
		t.Errorf("%+v", without)
	}
}

// wordsOnly leaves out names that are made anew each time.
func wordsOnly(line string) string {
	fields := strings.FieldsFunc(line, func(c rune) bool { return c == ' ' || c == '/' })
	return strings.Join(slices.DeleteFunc(fields, func(f string) bool { return strings.ContainsAny(f, "0123456789") }), " ")
}

// listening notes the sessions that are opened, and the messages to them.
type listening struct {
	engineBranch
	mu     sync.Mutex
	orders []engines.Order
	texts  []string
	plays  func(engines.Message) <-chan engines.Event // nil, or for some messages: instead of the engine
	clicks map[string]chan string                     // to the questions of plays
}

func (l *listening) OpenTelling(ctx context.Context, o engines.Order, say func(string)) (engines.Session, *engines.Failure) {
	l.mu.Lock()
	l.orders = append(l.orders, o)
	l.mu.Unlock()
	return l.engineBranch.OpenTelling(ctx, o, say)
}

func (l *listening) Send(ctx context.Context, s engines.Session, m engines.Message) <-chan engines.Event {
	l.mu.Lock()
	l.texts = append(l.texts, m.Text)
	plays := l.plays
	l.mu.Unlock()
	if plays != nil {
		if events := plays(m); events != nil {
			return events
		}
	}
	return l.engineBranch.Send(ctx, s, m)
}

// worker is the last session that was opened outside the user's folder.
func (l *listening) worker(folder string) (last engines.Order) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, o := range l.orders {
		if o.Folder != folder {
			last = o
		}
	}
	return last
}

// message is the last one with these words in it.
func (l *listening) message(words string) (last string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, text := range l.texts {
		if strings.Contains(text, words) {
			last = text
		}
	}
	return last
}

// keptAsTree is a tangled project in which new work is held to its branches.
func keptAsTree(t *testing.T) *wood {
	t.Helper()
	w := plant(t, tangled)
	w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
	w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })
	return w
}

// at is a part of the drawn map as the page sends it.
func (w *wood) at(part string) map[string]any {
	w.Helper()
	m, err := w.r.mapped.Map()
	if err != nil {
		w.Fatal(err)
	}
	return map[string]any{"section": "map", "kind": "part", "id": part, "name": part, "revision": m.Revision, "digest": m.Digest}
}

// point chooses a part on the map while the page shows this run as the one that waits for its place.
func (w *wood) point(part string, shown web.Run) (refused string) {
	w.Helper()
	body := w.at(part)
	body["action"], body["words"] = "point", ""
	if shown.ID != "" {
		body["run"], body["decision"] = shown.ID, shown.Decision
	}
	got := w.p.ask("/api/do", body)
	if got["status"] == "done" {
		return ""
	}
	refused, _ = got["text"].(string)
	return refused
}

// The user changes the chosen files while a worker is at them: the work waits, also over a
// restart, until the place is chosen again, and then it is merged.
func TestChosenPlaceChanged(t *testing.T) {
	w := keptAsTree(t)
	order := w.at("screens")
	order["action"], order["words"] = "order", "Add a greeting"
	if got := w.p.ask("/api/do", order); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	k := w.run("the work", "greeting", finished)
	if saved := w.r.runNamed(k.ID); saved.Task.Reference == "" || saved.Task.Head != "screens" || strings.Contains(saved.Task.Do, saved.Task.Reference) {
		t.Fatalf("the place did not go with the words: %+v", saved.Task)
	}
	w.write("screens/shop.js", "import '../lists/goods.js'\nexport const mine = 1\n")
	w.commit()
	w.restart()
	k = w.run("the work after a restart", "greeting", finished)
	const changed = "This place changed. Choose it again."
	// Going on with the work is refused too, and does not take the question away.
	w.p.buttonsOn(k.ID)
	if got := w.p.ask("/api/do", map[string]any{"section": "work", "action": "goon", "id": k.ID}); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	w.p.until("why it does not go on", rawHas(changed))
	if why := w.accept(k); why != changed || w.has("screens/greeting.js") {
		t.Fatalf("%q", why)
	}
	w.tree("why", func(s web.TreeState) bool { return s.Stale && s.StaleRun == k.ID && s.Failure == changed })
	if why := w.point("screens", web.Run{}); why == "" {
		t.Fatal("chosen by a page that does not show the work")
	}
	if why := w.point("lists", k); why != "" { // the next message is about it, and the work still waits
		t.Fatal(why)
	}
	if w.r.runNamed(k.ID).Decision != k.Decision || w.r.treeNow().StaleRun != k.ID {
		t.Fatalf("another place was taken for the work: %q, %q instead of %q", w.r.treeNow().StaleRun, w.r.runNamed(k.ID).Decision, k.Decision)
	}
	if why := w.point("screens", k); why != "" {
		t.Fatal(why)
	}
	w.tree("the warning is away", func(s web.TreeState) bool { return !s.Stale && s.Failure == "" })
	if why := w.accept(k); why != "" || !w.has("screens/greeting.js") {
		t.Fatalf("not merged: %s", why)
	}
}

// A review ends between the refusal and the choice of the place: a click on what the window showed
// before is refused, and one on the reviewed work counts. Both windows have that way.
func TestPlaceIsChosenUnderAReview(t *testing.T) {
	for _, from := range []string{"page", "terminal"} {
		t.Run(from, func(t *testing.T) {
			w := keptAsTree(t)
			order := w.at("screens")
			order["action"], order["words"] = "order", "Add a greeting"
			w.p.post("/api/do", order)
			old := w.run("the work", "greeting", finished)
			w.write("screens/shop.js", "import '../lists/goods.js'\nexport const mine = 1\n")
			w.commit()
			if why := w.accept(old); why != "This place changed. Choose it again." {
				t.Fatalf("%q", why)
			}
			k := w.reviewed(old)
			choose := func(shown web.Run) (refused string) {
				if from == "terminal" {
					if err := w.r.needsOfTerminal(nil).Tree.ChoosePlace(t.Context(), shown.ID, shown.Decision, "screens"); err != nil {
						return err.Error()
					}
					return ""
				}
				return w.point("screens", shown)
			}
			if why := choose(old); why != errStaleChoice {
				t.Fatalf("a choice from before the review: %q", why)
			}
			if why := choose(k); why != "" {
				t.Fatalf("a choice for the reviewed work: %q", why)
			}
			if why := w.accept(old); why != errStaleChoice || w.has("screens/greeting.js") {
				t.Fatalf("an Accept from before the review: %q", why)
			}
			if why := w.accept(k); why != "" || !w.has("screens/greeting.js") {
				t.Fatalf("not merged: %q", why)
			}
		})
	}
}

// Two orders for one branch: the second waits until the first is merged, and says so.
func TestOneWorkerInABranch(t *testing.T) {
	w := keptAsTree(t)
	for _, words := range []string{"A slow page", "The second order"} {
		order := w.at("screens")
		order["action"], order["words"] = "order", words
		if got := w.p.ask("/api/do", order); got["status"] != "done" {
			t.Fatalf("%v", got)
		}
		w.run("it has begun", strings.Fields(words)[1], func(web.Run) bool { return true })
	}
	w.run("the second waits", "second", func(k web.Run) bool {
		return strings.Contains(k.Waits, "Waits until the work on this branch is accepted")
	})
	first := w.run("the first", "slow", finished)
	if k := w.run("the second still waits", "second", func(web.Run) bool { return true }); k.State != web.RunRunning || k.Waits == "" {
		t.Fatalf("%+v", k)
	}
	if why := w.accept(first); why != "" {
		t.Fatal(why)
	}
	second := w.run("the second", "second", finished)
	if why := w.accept(second); why != "" || !w.has("screens/slow.js") || !w.has("screens/second.js") {
		t.Fatalf("not both: %s", why)
	}
}

// A restart while one works and one waits: both are told as stopped, and each goes on with a click.
func TestTwoInABranchOverARestart(t *testing.T) {
	w := keptAsTree(t)
	for _, words := range []string{"A slow page", "The second order"} {
		order := w.at("screens")
		order["action"], order["words"] = "order", words
		if got := w.p.ask("/api/do", order); got["status"] != "done" {
			t.Fatalf("%v", got)
		}
		w.run("it has begun", strings.Fields(words)[1], func(web.Run) bool { return true })
	}
	w.run("the second waits", "second", func(k web.Run) bool { return k.Waits != "" })
	w.restart()
	stopped := func(k web.Run) bool { return k.State == web.RunStopped && k.CutOff }
	first, second := w.run("the first was cut off", "slow", stopped), w.run("the second was cut off", "second", stopped)
	again := func(k web.Run) web.Run {
		w.p.shows("the stopped work", rawHas(k.ID))
		action := "goon"
		if k.Branch == "" {
			action = "again" // the page offers that for one that never began
		}
		if got := w.p.ask("/api/do", map[string]any{"section": "work", "action": action, "id": k.ID}); got["status"] != "done" {
			t.Fatalf("%v", got)
		}
		var done web.Run
		soonTrue(t, "it is done after all", func() bool {
			all, _ := w.r.needsOfWeb().Work.Runs()
			at := slices.IndexFunc(all, func(o web.Run) bool { return o.ID != k.ID && o.Task.Title == k.Task.Title && finished(o) })
			if at >= 0 {
				done = all[at]
			}
			return at >= 0
		})
		return done
	}
	for _, k := range []web.Run{first, second} {
		if why := w.accept(again(k)); why != "" {
			t.Fatal(why)
		}
	}
	if !w.has("screens/slow.js") || !w.has("screens/second.js") {
		t.Error("not both")
	}
}

// A file that a message names is there after a restart; one that nobody sent is taken away.
func TestAttachedFilesAfterARestart(t *testing.T) {
	w := plant(t, grown)
	f := w.p.shows("the conversation", func(f frame) bool { return f.Conversation.ID != "" })
	attach := func(name string) string {
		id, _ := w.p.ask("/api/conversation/file?conversation="+f.Conversation.ID+"&request="+name+"&name="+name, map[string]any{})["file"].(string)
		if id == "" {
			t.Fatal("not attached: " + name)
		}
		return id
	}
	sent := attach("sent.txt")
	attach("left.txt")
	if got := w.p.ask("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "send", "text": "Hello", "files": []string{sent}}); got["status"] == "refused" {
		t.Fatalf("%v", got)
	}
	w.p.until("the reply", ended(1))
	names := func() (all []string) {
		folder, _, err := w.r.uploads()
		if err != nil {
			t.Fatal(err)
		}
		_ = filepath.WalkDir(folder, func(path string, d os.DirEntry, err error) error {
			if err == nil && strings.HasSuffix(path, ".txt") {
				all = append(all, d.Name())
			}
			return nil
		})
		return all
	}
	if all := names(); len(all) != 2 {
		t.Fatalf("%v", all)
	}
	w.restart()
	soonTrue(t, "only the sent one", func() bool { return slices.Equal(names(), []string{"sent.txt"}) })
}

// The engine that leads is told the rule of a tree, and only in a project that is held to it.
func TestTheLeadKnowsTheRule(t *testing.T) {
	w := plant(t, tangled)
	hears := func(words string, turn int) string {
		w.say(words)
		w.p.until("the reply", ended(turn))
		return w.heard.message(words)
	}
	if text := hears("Hello", 1); strings.Contains(text, "This tree begins in") || !strings.Contains(text, "Hello") {
		t.Fatalf("told unasked: %s", text)
	}
	w.click(w.study(), "choose", map[string]any{"choice": "Grow new features as new branches"})
	w.tree("the choice", func(s web.TreeState) bool { return s.CanGrow })
	if text := hears("Hello again", 2); !strings.Contains(text, "This tree begins in") {
		t.Fatalf("not told: %s", text)
	}
}

// The terminal window has the same cards and the same clicks.
func TestTreeInTheTerminal(t *testing.T) {
	w := plant(t, tangled)
	ctx := t.Context()
	tree := func() terminal.Tree { return w.r.needsOfTerminal(nil).Tree }
	open := func() terminal.TreeState {
		s, err := tree().Open(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := open(); !s.Offer.Show || s.Study != nil {
		t.Fatalf("%+v", s)
	}
	stopped, stop := context.WithCancel(ctx)
	defer stop()
	var last terminal.Event
	for last = range tree().Study(stopped) {
		stop()
	}
	soonTrue(t, "the end of the study", func() bool { return !w.r.treeNow().Running })
	if open().Study != nil {
		t.Fatalf("a stopped study was kept: %+v", last)
	}
	progress := false
	for last = range tree().Study(ctx) {
		progress = progress || last.Kind == terminal.Progress
	}
	if last.Kind != terminal.Finished || last.Text != "The project is studied." || !progress {
		t.Fatalf("%+v", last)
	}
	s := open()
	if s.Study == nil || len(s.Study.Findings) == 0 || s.Choice != "" {
		t.Fatalf("%+v", s)
	}
	if err := tree().Choose(ctx, s.Study.Version-1, s.Study.Choice); err == nil || open().Choice != "" {
		t.Fatal("chosen on a card of before")
	}
	if err := tree().Choose(ctx, s.Study.Version, s.Study.Choice); err != nil || open().Choice != s.Study.Choice {
		t.Fatal(err)
	}
	m, err := tree().Map(ctx, 0)
	if err != nil || !strings.Contains(m.Text, "Screens: Shows the shop.") || len(m.Parts) != 3 {
		t.Fatalf("%+v %v", m, err)
	}
	g, err := tree().Suggest(ctx, "refund", "")
	if err != nil || g.Address != "refund" || g.Yes == "" {
		t.Fatalf("%+v %v", g, err)
	}
	if err := tree().Grow(ctx, g.Address, "basket"); err != nil {
		t.Fatal(err)
	}
	k := w.onGlass(w.run("the work", "basket", finished))
	if k.TreeCheck == nil || !k.TreeCheck.Refused || k.Decision == "" || !strings.Contains(k.TreeCheck.First, "refund") {
		t.Fatalf("%+v %+v", k, k.TreeCheck)
	}
}

// The first tree of a new project in the terminal window.
func TestNewTreeInTheTerminal(t *testing.T) {
	w := plant(t, nil)
	window := w.r.needsOfTerminal(nil)
	send := func(m terminal.Message) (told []terminal.Event) {
		for e := range window.Send(t.Context(), m) {
			told = append(told, e)
		}
		return told
	}
	told := send(terminal.Message{Text: "Make a shop", PlanTree: true})
	last := told[len(told)-1]
	if last.Kind != terminal.Finished || last.TreePlan == nil || last.TreePlan.Start != "Start this tree" ||
		!slices.ContainsFunc(told, func(e terminal.Event) bool { return e.Kind == terminal.Progress && e.TreePlan != nil }) {
		t.Fatalf("%+v", told)
	}
	// While the plan waits, other words are answered as ever.
	told = send(terminal.Message{Conversation: last.Conversation, Text: "How are you"})
	if end := told[len(told)-1]; end.TreePlan != nil || end.Kind != terminal.Finished {
		t.Fatalf("%+v", told)
	}
	w.nextPlay(`"name":"Shop","does":"Runs the shop."`, `"name":"Stall","does":"Runs the stall."`)
	told = send(terminal.Message{Conversation: last.Conversation, Text: "Smaller", ChangePlan: true})
	if end := told[len(told)-1]; end.TreePlan == nil || end.TreePlan.Text == "" {
		t.Fatalf("%+v", told)
	}
	if err := window.Tree.Start(t.Context(), last.TreePlan.Version); err == nil || w.has("src") {
		t.Fatalf("the plan of before was on the card, and the changed one was started: %v", err)
	}
	now := told[len(told)-1].TreePlan.Version
	w.r.lookAtTree(func(s *standing) { s.StaleRun = "another" }) // something else changes
	if err := window.Tree.Start(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	if s, err := window.Tree.Open(t.Context()); err != nil || s.Plan != nil || !w.has("src/orders/node.json") {
		t.Fatalf("%+v %v", s, err)
	}
	w.run("the first work", "Keep customers", finished)
}

// A plan can name a branch that is not there yet; the question stands in its own stream.
func TestPlanAsksForABranch(t *testing.T) {
	w := keptAsTree(t)
	for _, c := range []struct {
		choice string
		grows  bool
	}{{"no", false}, {"grow", true}} {
		var last work.Event
		said := ""
		for e := range w.r.plan(t.Context(), work.PlanOrder{Text: "Let customers pay"}) {
			last = e
			said += e.Text
			if e.Kind == work.Asked {
				if e.Job == "" || !strings.Contains(e.Question.Text, "payments") {
					t.Fatalf("%+v", e)
				}
				if err := w.r.answerJob(e.Job, e.Question.ID, c.choice); err != nil {
					t.Fatal(err)
				}
			}
		}
		all, err := w.r.work.Tasks()
		if err != nil || w.has("payments/node.json") != c.grows || (len(all) == 1 && all[0].Head == "payments") != c.grows || last.Kind != work.Finished || strings.Contains(said, "postponed") == c.grows {
			t.Fatalf("%s: %+v %+v %v", c.choice, last, all, err)
		}
	}
}

// What a study still had to show is not shown after its end, when the project can be closed.
func TestPacedEndsWithItsStudy(t *testing.T) {
	var done atomic.Int32
	call, over := paced(50*time.Millisecond, func() { done.Add(1) })
	call()
	call() // waits
	over()
	call()
	time.Sleep(150 * time.Millisecond)
	if n := done.Load(); n != 1 {
		t.Fatal(n)
	}
}
