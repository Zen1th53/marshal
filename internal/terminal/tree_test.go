package terminal

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func (s *seat) treeClick(label string) {
	s.t.Helper()
	s.pass(time.Second)
	s.click(label)
}

func (s *seat) treeScreen(name, once, absent string) {
	s.t.Helper()
	s.sees(once)
	text := s.glass.text()
	if strings.Count(text, once) != 1 || absent != "" && strings.Contains(text, absent) || strings.Contains(text, "private-key") {
		s.t.Fatalf("unexpected %s card:\n%s", name, text)
	}
	s.show("terminal-" + name)
}

func TestTreeOffer(t *testing.T) {
	_, n := newWorld("shop")
	offer := StudyOffer{"I can study this project: how its folders use each other, and how new work fits in best.", "Study this project", "Not now", true}
	var deferred atomic.Int32
	n.Tree.Open = func(context.Context) (TreeState, error) { return TreeState{Offer: offer}, nil }
	n.Tree.DeferStudy = func(context.Context) error { deferred.Add(1); return nil }
	s := sit(t, n)
	s.treeScreen("offer", offer.Study, "Why this way?")
	s.treeClick("Not now")
	s.until("defer once", func() bool { return deferred.Load() == 1 && !strings.Contains(s.glass.text(), offer.Text) })
	s.menu("Architecture")
	s.treeScreen("later", offer.Study, "Not now")
}

func TestTreeStudy(t *testing.T) {
	_, n := newWorld("shop")
	var studied atomic.Bool
	proposal := Study{Version: 12, Summary: "This project is nearly a tree. I will hold new work to its branches and leave the old links alone.", Choice: "Keep it a tree", Leave: "Leave it as it is", Ask: "Why this way?", Why: "I found 2 main folders, and only 1 link between folders outside a tree. Nobody points sideways in a tree, so a branch can be changed, rebuilt or given to one worker without touching the others. What two branches need is written in each.", Findings: []string{"orders/cart.ts, line 1: orders points sideways to accounts."}, Limits: []string{"Could not check what these kinds of files use: .rb."}}
	n.Tree.Open = func(context.Context) (TreeState, error) {
		if studied.Load() {
			return TreeState{Study: &proposal}, nil
		}
		return TreeState{Offer: StudyOffer{"Old project", "Study this project", "Not now", true}}, nil
	}
	stream := make(chan Event, 5)
	stopped := make(chan context.Context, 2)
	n.Tree.Study = func(ctx context.Context) <-chan Event { stopped <- ctx; return stream }
	n.Tree.Answer = func(_ context.Context, q, c string) error {
		if q != "private-key" || c != "ok" {
			t.Error("wrong answer")
		}
		studied.Store(true)
		stream <- Event{Kind: Finished, Text: "The project is studied."}
		close(stream)
		return nil
	}
	choices := make(chan string, 3)
	n.Tree.Map = func(context.Context, int) (TreeMap, error) { return TreeMap{}, nil }
	n.Tree.Grow = func(context.Context, string, string) error { return nil }
	n.Tree.Suggest = func(context.Context, string, string) (TreeSuggestion, error) { return TreeSuggestion{}, nil }
	n.Tree.Choose = func(_ context.Context, version int, c string) error {
		if version != 12 {
			t.Errorf("study version %d", version)
		}
		choices <- c
		return nil
	}
	s := sit(t, n)
	s.treeClick("Study this project")
	stream <- Event{Kind: Progress, Text: "Checking how the folders use each other."}
	s.treeScreen("study", "Checking how", "Study this project")
	s.treeClick("[ Stop ]")
	s.treeScreen("stopped", "Stopped.", "[ Stop ]")
	if (<-stopped).Err() == nil {
		t.Fatal("still running")
	}
	s.treeClick("Study this project")
	stream <- Event{Kind: Failed, Text: "the project's files changed while it was studied; study it again"}
	s.treeScreen("study-failure", "study it again", "Stopped.")
	<-stopped
	s.treeClick("Study this project")
	stream <- Event{Kind: Progress, Text: "Reading the project's files."}
	stream <- Event{Kind: Question, QuestionID: "private-key", Text: "Read the source?", Choices: []QuestionChoice{{ID: "ok", Label: "Allow once"}}}
	s.treeScreen("question", "Allow once", "Stopped.")
	s.treeClick("Allow once")
	s.treeScreen("proposal", proposal.Ask, "I found")
	s.treeClick(proposal.Ask)
	s.treeScreen("why", "I found", "cart.ts")
	s.treeClick("Show tree breaks")
	s.treeScreen("breaks", "cart.ts", "private-key")
	s.treeClick(proposal.Choice)
	s.treeScreen("chosen", "✓ "+proposal.Choice, proposal.Leave)
	s.menu("Architecture")
	s.treeScreen("architecture", "Study again", "I found")
	s.treeClick(proposal.Leave)
	s.treeScreen("changed", "✓ "+proposal.Leave, "✓ "+proposal.Choice)
	if <-choices != proposal.Choice || <-choices != proposal.Leave || len(choices) != 0 {
		t.Fatal("wrong choices")
	}
}

func TestTreePlan(t *testing.T) {
	_, n := newWorld("shop")
	plan := TreePlan{"Shop (typescript): Runs the shop.\naccounts: Keeps the customers.\norders: Takes orders.", "Start this tree", "Change the plan", 0}
	next := make(chan Event, 3)
	revision := make(chan Event, 1)
	n.Send = func(_ context.Context, m Message) <-chan Event {
		if m.ChangePlan {
			if m.Text != "Add a cart" {
				t.Error("wrong wish")
			}
			revision <- Event{Kind: Progress, Text: "Revising the branches.", TreePlan: &TreePlan{}}
			return revision
		}
		return next
	}
	var starts atomic.Int32
	n.Tree.Start = func(_ context.Context, version int) error {
		if version != 9 {
			t.Errorf("plan version %d", version)
		}
		if starts.Add(1) == 1 {
			return errors.New("There is a folder src already.")
		}
		return nil
	}
	s := sit(t, n)
	s.sees("Ready")
	s.press("Make a shop")
	s.sees("Make a shop")
	s.treeClick("[ Send ]")
	next <- Event{Kind: Progress, Text: "Engine One / Large plans the first branches.", TreePlan: &TreePlan{}}
	s.treeScreen("planning", "plans the first branches", plan.Start)
	next <- Event{Kind: Finished, TreePlan: &plan, Text: "The first tree is planned."}
	close(next)
	s.treeScreen("plan", plan.Change, "cart:")
	s.treeClick(plan.Change)
	s.sees("accounts: Keeps the customers.")
	s.sees("What should change? Use the message box below to revise the plan.")
	s.press("Add a cart")
	s.sees("Add a cart")
	s.treeClick("[ Send ]")
	s.sees("Revising the branches.")
	s.sees("accounts: Keeps the customers.")
	revised := plan
	revised.Version = 9
	revised.Text += "\ncart: Holds items."
	revision <- Event{Kind: Finished, TreePlan: &revised, Text: "The first tree is planned."}
	close(revision)
	s.treeScreen("revision", "cart: Holds items.", "✓ "+plan.Change)
	s.treeClick(plan.Start)
	s.treeScreen("failure", "There is a folder src already.", "✓ "+plan.Start)
	s.treeClick(plan.Start)
	s.treeScreen("started", "✓ "+plan.Start, plan.Change)
	if starts.Load() != 2 {
		t.Fatal("wrong number of starts")
	}
}

func TestTreeGrowth(t *testing.T) {
	_, n := newWorld("shop")
	n.Tree.Open = func(context.Context) (TreeState, error) { return TreeState{}, nil }
	n.Tree.Map = func(_ context.Context, r int) (TreeMap, error) {
		if r != 0 {
			return TreeMap{Text: "Earlier shop"}, nil
		}
		return TreeMap{Text: "Shop", Parts: []QuestionChoice{{ID: "private-key", Label: "Orders"}}, Earlier: []TreeRevision{{1, "Drawn from the cards of the tree"}}}, nil
	}
	n.Tree.Suggest = func(_ context.Context, f, p string) (TreeSuggestion, error) {
		if f != "Add codes" {
			t.Error("wrong feature")
		}
		if p == "private-key" {
			return TreeSuggestion{Question: "Where does this belong?", Choices: []QuestionChoice{{ID: "o", Label: "Orders"}, {ID: "a", Label: "Accounts"}}}, nil
		}
		if p != "o" {
			t.Error("wrong place")
		}
		return TreeSuggestion{"orders/code", "Grow orders/code under orders?", "Grow this branch", "Not now", "chosen by the user", nil}, nil
	}
	n.Tree.Grow = func(_ context.Context, a, f string) error {
		if a != "orders/code" || f != "Add codes" {
			t.Error("wrong branch")
		}
		return nil
	}
	n.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "private-key", Task: Task{Title: "Cart"}, State: RunFailed, Why: stalePlace}}, nil
	}
	s := sit(t, n)
	s.treeScreen("stale", stalePlace, "Earlier shop")
	s.treeClick("Open the map")
	s.treeScreen("map", "Drawn from the cards of the tree", "Earlier shop")
	s.treeClick("Drawn from the cards of the tree")
	s.treeScreen("earlier", "Earlier shop", "Drawn from")
	s.treeClick("Open the map")
	s.treeClick("[ Grow a branch ]")
	s.sees("What would you like")
	s.press("Add codes")
	s.sees("Add codes")
	s.treeClick("[ Send ]")
	s.treeScreen("father", "Where does this belong?", "chosen by")
	s.treeClick("[ Orders ]")
	s.treeScreen("growth", "Grow orders/code", "chosen by")
	s.treeClick("Why this way?")
	s.treeScreen("reason", "chosen by the user", "private-key")
	s.treeClick("Grow this branch")
	s.treeScreen("grown", "✓ Grow this branch", "Where does")
}

func TestTreeWork(t *testing.T) {
	for _, connect := range []bool{true, false} {
		_, n := newWorld("shop")
		first := "src/orders/otp/code.ts, line 1: orders/otp points sideways to accounts/otp. Only accounts may use accounts/otp. Write what orders/otp needs in orders/otp."
		check := TreeCheck{Refused: true, First: first, Findings: []TreeFinding{{Text: first}, {Text: "cart.ts: Could not check what is loaded here.", Unknown: true}, {Text: "old.ts: This name cannot be an address.", Existing: true}}, Limits: []string{"Could not check what these kinds of files use: .rb."}}
		var joined atomic.Int32
		n.Work.Runs = func() ([]Run, error) {
			if joined.Load() != 0 {
				return nil, nil
			}
			return []Run{{ID: "private-key", Task: Task{Title: "Orders"}, TreeCheck: &check, State: RunFailed}, {ID: "cart", Decision: "displayed", Task: Task{Title: "Cart"}, Connections: []TreeJoin{{"private-key", "main.js — Import the new cart."}}, State: RunFinished}}, nil
		}
		n.Tree.Join = func(_ context.Context, r, decision, id string, yes bool) error {
			if decision != "displayed" || r != "cart" || id != "private-key" || yes != connect {
				t.Error("wrong connection")
			}
			joined.Add(1)
			return nil
		}
		s := sit(t, n)
		s.treeScreen("refused", "Only accounts", "old.ts")
		s.treeClick("Show all")
		s.treeScreen("findings", "They were there before", "Show all")
		s.sees("Not checked")
		if connect {
			s.treeClick("Connect the branch")
		} else {
			s.treeClick("Keep separate")
		}
		s.until("answer once", func() bool { return joined.Load() == 1 && !strings.Contains(s.glass.text(), "main.js") })
	}
}

func TestTreeUnclear(t *testing.T) {
	c := TreeCheck{Unclear: true, First: "app.js, line 2: Could not check what is loaded here."}
	if c.Lines(false) != "Not checked\n"+c.First {
		t.Fatal(c.Lines(false))
	}
	for id, title := range map[string]string{"tree_find": "Find the place in the tree", "tree_card": "Read the node card", "tree_branch": "Look through the branch", "tree_grow": "Find where to grow a branch"} {
		if stepWords(id) != title {
			t.Error(id)
		}
	}
}

func TestChooseAgainOrClose(t *testing.T) {
	_, n := newWorld("shop")
	var stage atomic.Int32
	n.Work.Runs = func() ([]Run, error) {
		r := Run{ID: "cart", Task: Task{Title: "Cart"}, State: RunFinished, Connections: []TreeJoin{{"link", "Import cart."}}}
		switch stage.Load() {
		case 0:
			r.Decision = "first"
		case 1:
			r.Decision = "second"
			r.CanUndoJoin = true
		case 2:
			r.Decision = "third"
		}
		return []Run{r}, nil
	}
	n.Tree.Join = func(_ context.Context, run, decision, link string, connect bool) error {
		if run != "cart" || link != "link" || connect || decision != "first" || !stage.CompareAndSwap(0, 1) {
			t.Error("wrong choice")
		}
		return nil
	}
	n.Tree.UndoJoin = func(_ context.Context, run, decision string) error {
		if run != "cart" || decision != "second" || !stage.CompareAndSwap(1, 2) {
			t.Error("wrong undo")
		}
		return nil
	}
	s := sit(t, n)
	s.treeClick("Keep separate")
	s.treeScreen("chosen", "Choose again", "Keep separate")
	s.sees("[ Close ]")
	s.treeClick("Choose again")
	s.treeScreen("reopened", "Connect the branch", "Choose again")
	stage.Store(1)
	s.post((*window).lookAround)
	s.sees("Choose again")
	s.treeClick("[ Close ]")
	s.loses("Import cart.")
	s.post((*window).lookAround)
	s.loses("Choose again")
}

func TestStaleConnectionRefusal(t *testing.T) {
	_, n := newWorld("shop")
	var gone atomic.Bool
	n.Work.Runs = func() ([]Run, error) {
		if gone.Load() {
			return nil, nil
		}
		return []Run{{ID: "cart", State: RunFinished, Task: Task{Title: "Cart"}, Decision: "private-key", Connections: []TreeJoin{{"link", "Import cart."}}}}, nil
	}
	n.Tree.Join = func(context.Context, string, string, string, bool) error {
		gone.Store(true)
		return errors.New("This choice has changed.")
	}
	s := sit(t, n)
	s.treeClick("Connect the branch")
	s.loses("Import cart.")
	s.treeScreen("refusal", "This choice has changed.", "Keep separate")
}

func TestConnectionInWork(t *testing.T) {
	_, n := joined()
	var connecting atomic.Bool
	n.Work.Runs = func() ([]Run, error) {
		r := Run{ID: "counter", Task: Task{Title: "Screens: counter"}, Branch: "worker", State: RunFinished,
			Decision: "first", Connections: []TreeJoin{{"link", "main.js calls the counter"}}}
		if connecting.Load() {
			r.Decision, r.CanUndoJoin, r.Joining = "second", true, true
		}
		return []Run{r}, nil
	}
	n.Work.Accept = func(context.Context, string, string, string) (Delivery, error) {
		t.Error("merged before the connection was ready")
		return Delivery{}, nil
	}
	n.Tree.Join = func(_ context.Context, run, decision, link string, connect bool) error {
		if run != "counter" || decision != "first" || link != "link" || !connect || connecting.Swap(true) {
			t.Error("wrong connection")
		}
		return nil
	}
	n.Tree.UndoJoin = func(_ context.Context, run, decision string) error {
		if run != "counter" || decision != "second" || !connecting.Swap(false) {
			t.Error("wrong undo")
		}
		return nil
	}
	s := sit(t, n)
	s.tap("A result waits for you")
	s.sees("[ Back ]")
	s.sees("Screens: counter")
	s.gone("Merge it into")
	s.sees("[ Keep separate ]")
	s.tap("[ Connect the branch ]")
	s.sees("Connecting the branch")
	s.gone("Merge it into")
	s.tap("[ Choose again ]")
	s.sees("[ Keep separate ]")
}

func TestStopStudyAgain(t *testing.T) {
	_, n := newWorld("shop")
	n.Tree.Open = func(context.Context) (TreeState, error) {
		return TreeState{Study: &Study{Summary: "Earlier study", Choice: "Keep it a tree", Ask: "Why this way?"}, Choice: "Keep it a tree"}, nil
	}
	var starts atomic.Int32
	n.Tree.Study = func(context.Context) <-chan Event {
		ch := make(chan Event, 1)
		if starts.Add(1) == 1 {
			ch <- Event{Kind: Progress, Text: "Checking folders"}
		} else {
			ch <- Event{Kind: Progress, Text: "Checking again"}
		}
		return ch
	}
	s := sit(t, n)
	s.menu("Architecture")
	s.tap("Study again")
	s.sees("Checking folders")
	s.tap("[ Stop ]")
	s.sees("Stopped.")
	s.tap("[ Study again ]")
	s.sees("Checking again")
}

func TestTreeBreakWithConnection(t *testing.T) {
	_, n := joined()
	const reason = "src/basket/basket.go, line 8: basket points sideways to catalog."
	n.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "basket", Decision: "shown", InTheWay: []string{"local.go"}, State: RunFailed, Branch: "worker", Task: Task{Title: "Basket"},
			TreeCheck: &TreeCheck{Refused: true, First: reason}, Connections: []TreeJoin{{"link", "Import basket."}}}}, nil
	}
	n.Tree.Join = func(context.Context, string, string, string, bool) error { return nil }
	n.Work.Accept = func(context.Context, string, string, string) (Delivery, error) { return Delivery{}, nil }
	var committed atomic.Bool
	n.Work.AcceptPast = func(_ context.Context, id, decision, chat string, files []string, aside bool) (Delivery, string, error) {
		committed.Store(id == "basket" && decision == "shown" && len(files) == 1 && files[0] == "local.go" && !aside)
		return Delivery{Into: "main"}, "", nil
	}
	n.Work.FixAgain = func(context.Context, string, string, string) error { return nil }
	n.Work.Decline = func(context.Context, string, string) (Delivery, error) { return Delivery{}, nil }
	s := sit(t, n)
	s.treeScreen("sideways", reason, "Connect the branch")
	s.sees("local.go")
	s.gone("Show all")
	s.treeClick("A result waits for you")
	s.sees("[ Back ]")
	s.sees(reason)
	s.gone("Merge it into")
	s.gone("Keep separate")
	s.sees("[ Accept ]")
	s.sees("[ Fix again ]")
	s.sees("[ Decline ]")
	s.sees("local.go")
	s.sees("Put my changes aside, then merge")
	s.treeClick("Commit my changes, then merge")
	s.until("commit only the files shown", committed.Load)
}

func TestTreeRepairStop(t *testing.T) {
	_, n := joined()
	const finding = "basket/index.js, line 1 points sideways to lists."
	n.Work.Runs = func() ([]Run, error) {
		return []Run{
			{ID: "original", State: RunFinished, Branch: "work", Task: Task{Title: "Earlier attempt"}, TreeCheck: &TreeCheck{Refused: true, First: finding}},
			{ID: "private-key", From: "original", State: RunRunning, Task: Task{Title: "Basket"}, TreeCheck: &TreeCheck{Refused: true, First: finding}},
		}, nil
	}
	var stopped atomic.Bool
	n.Work.StopJob = func(id string) { stopped.Store(id == "private-key") }
	s := sit(t, n)
	s.treeScreen("repair", "Sent back to be fixed: "+finding, "Show all")
	s.gone("Earlier attempt")
	s.treeClick("[ Stop ]")
	s.until("stop the repair", stopped.Load)
}

func TestTreeBreakChoices(t *testing.T) {
	const first = "basket/a.js, line 1 points sideways to lists."
	const second = "basket/b.js, line 4 points sideways to lists."
	for _, label := range []string{"Accept", "Decline"} {
		_, n := joined()
		var picked atomic.Bool
		n.Work.Runs = func() ([]Run, error) {
			if picked.Load() {
				return nil, nil
			}
			return []Run{{ID: "private-key", Decision: "shown", Conversation: "order", State: RunFinished, Branch: "worker", Task: Task{Title: "Basket"}, TreeCheck: &TreeCheck{Refused: true, First: first, Findings: []TreeFinding{{Text: first}, {Text: second}}}}}, nil
		}
		n.Work.Accept = func(_ context.Context, id, version, chat string) (Delivery, error) {
			picked.Store(label == "Accept" && id == "private-key" && version == "shown" && chat == "order")
			return Delivery{Into: "main"}, nil
		}
		n.Work.Decline = func(_ context.Context, id, version string) (Delivery, error) {
			picked.Store(label == "Decline" && id == "private-key" && version == "shown")
			return Delivery{}, nil
		}
		s := sit(t, n)
		s.treeScreen("break", first, "Connect the branch")
		s.sees(second)
		if picked.Load() {
			t.Fatal("decided before a click")
		}
		s.treeClick("[ " + label + " ]")
		s.until("decide on the displayed result", picked.Load)
		s.gone(first)
	}
}

func TestTreeFixAgain(t *testing.T) {
	for _, words := range []string{"", "Keep the cart local"} {
		_, n := joined()
		var fixed atomic.Bool
		n.Work.Runs = func() ([]Run, error) {
			if fixed.Load() {
				return nil, nil
			}
			return []Run{{ID: "basket", Decision: "shown", Branch: "work", State: RunFailed, Task: Task{Title: "Cart"}, TreeCheck: &TreeCheck{Refused: true, First: "cart.js, line 2 points sideways."}}}, nil
		}
		n.Work.FixAgain = func(_ context.Context, id, decision, extra string) error {
			fixed.Store(id == "basket" && decision == "shown" && extra == words)
			return nil
		}
		s := sit(t, n)
		s.sees("[ Fix again ]")
		if words != "" {
			s.treeClick("Add instructions")
			s.sees("Optional instructions")
			s.press(words)
			s.sees(words)
		}
		s.treeClick("[ Fix again ]")
		s.until("send this version for one more repair", fixed.Load)
		s.gone("cart.js")
	}
}

func TestTreePlanOnRequest(t *testing.T) {
	for _, plan := range []bool{false, true} {
		world, n := joined()
		n.Tree.Start = func(_ context.Context, version int) error { return nil }
		n.Tree.Open = func(context.Context) (TreeState, error) { return TreeState{CanPlan: true}, nil }
		s := sit(t, n)
		s.sees("Ready")
		s.press("Build a cart")
		s.sees("Plan this as a tree")
		s.gone("Start this tree")
		if plan {
			s.treeClick("Plan this as a tree")
		} else {
			s.treeClick("[ Send ]")
		}
		m := <-world.sent
		<-world.turn
		if m.Text != "Build a cart" || m.PlanTree != plan || m.ChangePlan {
			t.Fatal(m)
		}
		if plan {
			world.stream <- Event{Kind: Finished, TreePlan: &TreePlan{"Cart handles orders.", "Start this tree", "Change the plan", 0}}
			close(world.stream)
			s.sees("Start this tree")
			s.treeClick("Start this tree")
			s.sees("✓ Start this tree")
			s.press("Make checkout work")
			s.sees("Make checkout work")
			s.gone("Plan this as a tree")
		} else {
			world.stream <- Event{Kind: TextPiece, Text: "The cart is ready."}
			world.stream <- Event{Kind: Finished}
			close(world.stream)
			s.sees("The cart is ready.")
			s.gone("Start this tree")
		}
	}
}

func TestTreePlaceRecovery(t *testing.T) {
	world, n := joined()
	var pressed atomic.Bool
	b := Button{Title: "Review changes", Does: "changes"}
	n.Press = func(_ context.Context, chosen Button) string { pressed.Store(chosen == b); return "" }
	s := sit(t, n)
	s.say(world, "Work on the cart")
	world.stream <- Event{Kind: Failed, Text: uncommittedPlace, Button: &b}
	close(world.stream)
	s.treeClick(b.Title)
	s.until("open the recovery action", pressed.Load)
}

func TestNoConnectionNeeded(t *testing.T) {
	_, n := joined()
	n.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "cart", State: RunFinished, Branch: "work", Task: Task{Title: "Cart"}, Connections: []TreeJoin{{"note", "None needed."}}}}, nil
	}
	n.Tree.Join = func(context.Context, string, string, string, bool) error { return nil }
	n.Work.Accept = func(context.Context, string, string, string) (Delivery, error) { return Delivery{}, nil }
	s := sit(t, n)
	s.sees("A result waits for you")
	s.gone("Connect the branch")
	s.treeClick("A result waits for you")
	s.sees("Merge it into")
	s.gone("Keep separate")
}

func TestTreeFailedBeforeWork(t *testing.T) {
	_, n := joined()
	n.Work.Runs = func() ([]Run, error) {
		return []Run{{ID: "cart", Decision: "shown", State: RunFailed, Task: Task{Title: "Cart"}, Why: uncommittedPlace}}, nil
	}
	var declined atomic.Bool
	n.Work.Decline = func(_ context.Context, id, decision string) (Delivery, error) {
		declined.Store(id == "cart" && decision == "shown")
		return Delivery{}, nil
	}
	n.Work.Build = func(context.Context, Task, Choice) <-chan Event { return nil }
	s := sit(t, n)
	s.treeClick("Show the work")
	s.sees("Build it now")
	s.treeClick("Put it aside")
	s.until("put aside failed work", declined.Load)
}

func TestTreeDecisionAfterFixReturns(t *testing.T) {
	_, n := joined()
	var returned, refreshed, declined atomic.Bool
	n.Work.Runs = func() ([]Run, error) {
		if returned.Load() {
			refreshed.Store(true)
		}
		return []Run{{ID: "basket", Decision: "shown", Branch: "work", State: RunFailed, Task: Task{Title: "Basket"}, TreeCheck: &TreeCheck{Refused: true, First: "cart.js, line 2 points sideways."}}}, nil
	}
	n.Work.FixAgain = func(context.Context, string, string, string) error { returned.Store(true); return nil }
	n.Work.Decline = func(context.Context, string, string) (Delivery, error) { declined.Store(true); return Delivery{}, nil }
	s := sit(t, n)
	s.treeClick("[ Fix again ]")
	s.until("repair request returned", refreshed.Load)
	s.treeClick("[ Decline ]")
	s.until("decline unchanged result", declined.Load)
}
