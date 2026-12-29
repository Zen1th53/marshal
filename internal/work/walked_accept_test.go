//go:build unix

package work

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// waits is finished work that nobody has decided on. found is what the check says of a snapshot.
func (c attempt) waits(t *testing.T, breaks TreeFindings, found func(files map[string]string) TreeFindings) (*Head, *history) {
	t.Helper()
	n := shop(t)
	r := newHistory(n.Folder, c.project, c.worker)
	n.CheckTree = func(_ context.Context, change TreeChange) (string, error) {
		if all := found(r.files[change.Result]); len(all) > 0 {
			return "", all
		}
		return "", nil
	}
	h := connected(n)
	t.Cleanup(h.Close)
	h.workers.Git = r.git(t)
	k := kept{Run: Run{ID: "run", Task: Task{Title: c.order}, Branch: "topic", Commit: "worker", Base: "base", Into: "main", State: RunFinished, Join: c.join, Breaks: breaks},
		Top: n.Folder, Owner: "run", Scope: TreeHead{Head: c.folder, Folder: c.folder, Revision: 1, Digest: "digest", Reference: "place"}, Choice: EngineChoice{Engine: "played"}}
	if err := h.save(k); err != nil {
		t.Fatal(err)
	}
	return h, r
}

// card is the only work of a head as a window shows it.
func card(t *testing.T, h *Head) Run {
	t.Helper()
	runs, err := h.SavedRuns()
	if err != nil || len(runs) != 1 {
		t.Fatal(runs, err)
	}
	return runs[0]
}

// The card of the basket had a finding and a bright Accept. The press merged nothing, the card asked
// something else, and the finding was gone from it.
func TestAcceptSaysWhatItStillNeeds(t *testing.T) {
	const fix = "Only the root may use goods. Write what basket needs in basket."
	sideways := TreeFindings{{File: "src/basket/cart.go", Line: 10, Rule: "points sideways to goods.", Fix: fix}, {File: "src/basket/cart_test.go", Line: 7, Rule: "points sideways to goods.", Fix: fix}}
	h, r := cartShop(ordersConnected).waits(t, sideways, func(map[string]string) TreeFindings { return sideways })
	_, _, err := h.Decide(t.Context(), "run", card(t, h).Decision, true, "", nil)
	if err == nil || r.refs["main"] != "base" {
		t.Fatal("merged without the choice: ", err)
	}
	shown := card(t, h)
	for where, text := range map[string]string{"the answer to the press": err.Error(), "the card": shown.Why} {
		for _, want := range []string{"Nothing was merged yet", "Connect the branch", "Keep separate", "Accept"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not say %q: %q", where, want, text)
			}
		}
	}
	for _, b := range sideways {
		if !strings.Contains(shown.Why, b.String()) {
			t.Errorf("the finding is gone from the card: %q", shown.Why)
		}
	}
	if shown.Connection == nil {
		t.Fatal("nothing to choose")
	}
	if err := h.AnswerJoin("run", shown.Decision, false); err != nil {
		t.Fatal(err)
	}
	if shown = card(t, h); shown.Repair == nil || !slices.Equal(shown.Breaks, sideways) || strings.Contains(shown.Why, "Keep separate") {
		t.Errorf("%+v", shown)
	}
	if _, _, err := h.Decide(t.Context(), "run", shown.Decision, true, "", nil); err != nil || card(t, h).State != RunAccepted {
		t.Error("not merged after the choice: ", err)
	}
}

// priceGrew is finished work that gave price its first card, while a branch was ordered in price. The
// card has a field that Marshal does not know, so Marshal does not write it anew to name that branch.
func priceGrew(t *testing.T) (*Head, *history) {
	t.Helper()
	five := attempt{folder: "price", order: "10 percent off when somebody buys five or more pieces of one good.", project: oldShop,
		worker: map[string]string{"price/price.go": strings.Replace(oldShop["price/price.go"], "return p.Cents * n *", "if n >= 5 {\n\t\treturn p.Cents * n * (100 + Tax) / 100 * 90 / 100\n\t}\n\treturn p.Cents * n *", 1),
			"price/node.json": `{"address":"price","does":"Works out what a customer pays.","children":[],"owner":"the shop"}`}}
	h, r := five.waits(t, nil, cardBreaks)
	grown := maps.Clone(five.project)
	grown["price/gift-wrap/node.json"] = `{"address":"price/gift-wrap","does":"Gives the fee for wrapped pieces.","children":[]}`
	r.files["grown"], r.refs["main"] = grown, "grown"
	return h, r
}

// Finished work gave price its first card. Meanwhile a branch was ordered in price, so main had a
// folder that this card does not name. The window said that the work had changed, and Fix again
// could not help, because the worker did not see that folder.
func TestAcceptSaysWhatChanged(t *testing.T) {
	h, r := priceGrew(t)
	_, _, err := h.Decide(t.Context(), "run", card(t, h).Decision, true, "", nil)
	if err == nil || r.refs["main"] != "grown" {
		t.Fatal("a finding that nobody saw is merged: ", err)
	}
	if text := err.Error(); strings.Contains(text, "The work changed") || !strings.Contains(text, "Your branch main has changed") || !strings.Contains(text, "does not name its child gift-wrap") || !strings.Contains(text, "Nothing was merged yet") {
		t.Errorf("not what happened: %q", text)
	}
	if shown := card(t, h); shown.Repair == nil || len(shown.Breaks) != 1 {
		t.Fatalf("%+v", shown)
	}
	if _, _, err := h.Decide(t.Context(), "run", card(t, h).Decision, true, "", nil); err != nil {
		t.Error("the user knows it now and may accept it: ", err)
	}
}

// brings plays the git of a worker's folder over the snapshots, with the merge of the user's branch into it.
func (r *history) brings(t *testing.T) func(context.Context, string, ...string) (string, string, int) {
	plain, open, met, both := r.git(t), map[string]string{}, map[string]string{}, map[string]string{}
	return func(ctx context.Context, dir string, a ...string) (string, string, int) {
		branch, last := open[dir], a[len(a)-1]
		switch a[0] {
		case "worktree":
			if a[1] == "add" && a[2] == "-b" {
				open[a[len(a)-2]], r.refs[a[3]] = a[3], last
			}
		case "show-ref":
			return "", "", 1
		case "merge-base":
			if slices.Contains(a, "--is-ancestor") {
				if r.parent[last] == a[len(a)-2] || r.parent[r.parent[last]] == a[len(a)-2] {
					return "", "", 0
				}
				return "", "", 1
			}
			return "base", "", 0
		case "symbolic-ref":
			if branch != "" {
				return "refs/heads/" + branch, "", 0
			}
		case "rev-parse":
			if branch != "" && last == "MERGE_HEAD" {
				if met[dir] == "" {
					return "", "", 1
				}
				return met[dir], "", 0
			}
			if branch != "" && last == "HEAD^{commit}" {
				return r.refs[branch], "", 0
			}
		case "merge":
			met[dir] = last
			for name, text := range r.files[last] {
				was, mine := r.files["base"][name], r.files[r.refs[branch]][name]
				switch {
				case was == text:
				case was != mine && mine != text:
					write(t, dir, name, "<<<<<<< HEAD\n"+mine+"=======\n"+text+">>>>>>> "+last+"\n")
					both[dir] += name + "\x00"
				default:
					write(t, dir, name, text)
				}
			}
			return "", "", min(1, len(both[dir]))
		case "diff":
			if slices.Contains(a, "--diff-filter=U") {
				return both[dir], "", 0
			}
			if slices.Contains(a, "--cached") {
				return "", "", 1
			}
		case "commit":
			id := newID()
			r.files[id], r.parent[id] = r.index[dir], r.refs[branch]
			if met[dir] != "" {
				r.parent[id], met[dir] = met[dir], ""
			}
			r.refs[branch] = id
			return "", "", 0
		}
		return plain(ctx, dir, a...)
	}
}

// Fix again after that press: the worker gets the folder that the finding is about, names it in the
// card, and the work can be merged.
func TestFixAgainSeesWhatChanged(t *testing.T) {
	h, r := priceGrew(t)
	h.workers.Git = r.brings(t)
	if _, _, err := h.Decide(t.Context(), "run", card(t, h).Decision, true, "", nil); err == nil {
		t.Fatal("merged with a finding that nobody saw")
	}
	saw, told := false, ""
	h.needs.Resolve = func(context.Context, Task) (TreeHead, error) {
		return TreeHead{Head: "price", Folder: "price", Revision: 1, Digest: "digest", Reference: "place"}, nil
	}
	h.needs.OpenWorker = func(_ context.Context, o Opening, _ TreeHead) (Session, error) { return o.Folder, nil }
	h.needs.Engine.Close = func(Session) {}
	h.needs.Engine.Send = func(_ context.Context, s Session, m Message) <-chan Event {
		folder := s.(string)
		told = m.Text
		if _, err := os.Stat(filepath.Join(folder, "price", "gift-wrap", "node.json")); err == nil {
			saw = true
			write(t, folder, "price/node.json", `{"address":"price","does":"Works out what a customer pays.","children":["gift-wrap"]}`)
		}
		ch := make(chan Event, 2)
		ch <- Event{Kind: TextPiece, Text: "Named the new branch."}
		ch <- Event{Kind: Finished}
		close(ch)
		return ch
	}
	var last Event
	for last = range h.FixAgain(t.Context(), "run", card(t, h).Decision, "") {
	}
	if last.Kind != Finished || !saw || !strings.Contains(told, "have been brought into this folder") {
		t.Fatalf("the worker did not see the new folder: %+v\n%s", last, told)
	}
	runs, err := h.SavedRuns()
	if err != nil {
		t.Fatal(err)
	}
	for _, next := range runs {
		if next.ID == last.Job {
			if len(next.Breaks) > 0 {
				t.Fatalf("Fix again could not help: %+v", next.Breaks)
			}
			if _, _, err := h.Decide(t.Context(), next.ID, next.Decision, true, "", nil); err != nil {
				t.Error("not merged: ", err)
			}
			return
		}
	}
	t.Fatal("no new work")
}
