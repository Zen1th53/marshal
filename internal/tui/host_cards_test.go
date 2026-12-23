package tui

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	boardmodel "github.com/Zen1th53/marshal/internal/tui/board/model"
)

// cardKinds is every constant decision… of the package: the kinds of cards.
func cardKinds(t *testing.T) map[string]string {
	t.Helper()
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), f.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			consts, ok := decl.(*ast.GenDecl)
			if !ok || consts.Tok != token.CONST {
				continue
			}
			for _, spec := range consts.Specs {
				v := spec.(*ast.ValueSpec)
				for i, name := range v.Names {
					if !strings.HasPrefix(name.Name, "decision") || strings.HasSuffix(name.Name, "Prefix") || i >= len(v.Values) {
						continue
					}
					switch value := v.Values[i].(type) {
					case *ast.BasicLit:
						if value.Kind == token.STRING {
							kinds[name.Name], _ = strconv.Unquote(value.Value)
						}
					case *ast.SelectorExpr: // a kind that another package names
						if name.Name != "decisionCodexAccount" {
							t.Errorf("%s: write the kind as a string, so that this test can read it", name.Name)
						}
						kinds[name.Name] = console.CodexAccountCard
					}
				}
			}
		}
	}
	if len(kinds) < 15 {
		t.Fatalf("found only %d kinds of cards", len(kinds))
	}
	return kinds
}

// cardsWithOwnKeys are the carried cards that are no yes or no. The value says
// how their answer goes to the host.
var cardsWithOwnKeys = map[string]string{
	decisionGuard: pressOwnerCard, decisionNext: pressOwnerCard, decisionChange: pressOwnerCard,
	decisionOldWorkers: pressOldWorkers, decisionLimitLow: pressStateCard, decisionFinished: pressStateCard, decisionAdapter: pressStateCard,
}

func TestEveryCardReachesAnAttachedWindow(t *testing.T) {
	kinds := cardKinds(t)
	kinds["a kind added later"] = "added-later"
	values := map[string]bool{}
	window := &Workspace{executionClient: &ownerClient{}}
	for name, kind := range kinds {
		values[kind] = true
		if cardsWithOwnWay[kind] != "" || cardsOnlyInHost[kind] != "" {
			continue
		}
		sent := v2Decision{kind: kind, key: kind + ":1", listed: true, card: vm.Decision{Kind: kind, Title: name, Actions: fromYouActions("Yes", "No")}}
		if !carriedCard(kind) {
			t.Errorf("%s is not carried: say why in cardsOnlyInHost", name)
			continue
		}
		raw, err := json.Marshal(hostView{Host: "h", Cards: []hostedCard{{Kind: sent.kind, Key: sent.key, Card: sent.card, Listed: sent.listed}}})
		if err != nil {
			t.Fatal(err)
		}
		var view hostView
		if err := json.Unmarshal(raw, &view); err != nil {
			t.Fatal(err)
		}
		window.attached.view = view
		// The window's own card of the kind gives way to the host's.
		shown := window.attached.decisions()
		if !ownerCardKind(kind) {
			shown = window.withHostCards([]v2Decision{{kind: kind, key: "own"}})
		}
		if len(shown) != 1 || shown[0].kind != kind || window.decisionRevision(shown[0]) != window.decisionRevision(sent) {
			t.Errorf("%s does not reach the window: %+v", name, shown)
			continue
		}
		if cardsWithOwnKeys[kind] == "" && !window.answeredInHost(shown[0], false) {
			t.Errorf("the answer to %s does not go to the host", name)
		}
		if name != "a kind added later" && cardsWithOwnKeys[kind] == "" && !shown[0].fromYou() {
			t.Errorf("%s is no yes or no: say in cardsWithOwnKeys how its answer goes to the host", name)
		}
	}
	for _, table := range []map[string]string{cardsWithOwnWay, cardsOnlyInHost, cardsWithOwnKeys} {
		for kind, why := range table {
			if !values[kind] || why == "" {
				t.Errorf("%q is no kind of card, or has no reason", kind)
			}
		}
	}
}

type toolCardClient struct {
	control.Client
	commands []control.SessionCommand
}

func (c *toolCardClient) SessionOperation(_ context.Context, cmd control.SessionCommand) (control.SessionReply, error) {
	c.commands = append(c.commands, cmd)
	return control.SessionReply{State: control.Completed}, nil
}

func TestAttachedToolCardAnswersBoundPermission(t *testing.T) {
	w, _ := receiptTestWorkspace(t, "terminal")
	client := &toolCardClient{}
	w.executionClient = client
	req := permission.Request{Kind: app.MarshalToolPermissionKind, Object: "Write notes.txt", ApprovalBinding: "ask-1"}
	w.attached.tools = []permission.Request{req}
	card := inboxDecision(boardmodel.NewInboxItem(req))
	if _, err := w.decideFromYou(t.Context(), card, true, ""); err != nil {
		t.Fatal(err)
	}
	want := control.AnswerPermission{ID: "ask-1", Allow: true}
	if len(client.commands) != 1 || client.commands[0].Operation != want {
		t.Fatalf("expected one bound answer, got %+v", client.commands)
	}
}

func TestTheHostsQuestionsAreAnsweredInAnAttachedWindow(t *testing.T) {
	pair := attachedWindows(t)
	host := pair.board.workspace
	root := host.runtime.ProjectRoot()
	run := marshal.Run{PlanID: "plan", PlanVersion: 1, Settings: marshal.DefaultSettings(), State: marshal.Closed, Tasks: []marshal.Task{{PlanTaskID: "a"}}}
	if _, err := host.store.SetMarshalRun(t.Context(), host.projectID, "one", run, 0); err != nil {
		t.Fatal(err)
	}
	if err := app.SaveWorkerAttempt(root, app.NativeAgentRecord{AttemptID: "ATTEMPT-one", RunID: "one", TaskID: "a", Role: "task", Outcome: "completed", StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	host.readOldWorkers(t.Context(), host.runtime)
	host.openNextCard(boardmodel.RunHead{ID: "one", Done: 1, Total: 1}, false)
	s := host.v2CardState()
	s.mu.Lock()
	s.oldWorkers.read = true
	s.imported.following, s.imported.waiting = true, 2
	s.mu.Unlock()

	window, client := pair.open(true)
	stranger, _ := pair.open(false)
	card := func(w *Workspace, kind string) (v2Decision, bool) {
		w.readHostView(t.Context(), client)
		found, _ := w.v2Candidates(w.v2OwnerCards(), time.Now(), nil, nil, nil, "")
		i := slices.IndexFunc(found, func(d v2Decision) bool { return d.kind == kind })
		if i < 0 {
			return v2Decision{}, false
		}
		return found[i], true
	}
	waitForCrashReport(t, "the questions", func() bool {
		_, next := card(window, decisionNext)
		_, records := card(window, decisionOldWorkers)
		_, memories := card(window, decisionImportedMemories)
		return next && records && memories
	})

	old, _ := card(stranger, decisionOldWorkers)
	if _, err := stranger.decideOldWorkers(stranger.decisionRevision(old), oldWorkersKeep); err == nil {
		t.Fatal("answered without the owner's credential")
	}
	if _, err := window.decideOldWorkers(window.decisionRevision(old), oldWorkersList); err != nil {
		t.Fatal(err)
	}
	waitForCrashReport(t, "the list", func() bool { d, _ := card(window, decisionOldWorkers); return d.listed && len(d.card.Lines) == 1 })
	if _, err := window.decideOldWorkers(window.decisionRevision(old), oldWorkersRemove); err == nil {
		t.Fatal("an answer to the card as it was before was taken")
	}
	old, _ = card(window, decisionOldWorkers)
	if text, err := window.decideOldWorkers(window.decisionRevision(old), oldWorkersKeep); err != nil || !strings.Contains(text, "Kept the old records of 1 worker") {
		t.Fatalf("%q, %v", text, err)
	}
	memories, _ := card(window, decisionImportedMemories)
	if _, err := window.decideFromYou(t.Context(), memories, false, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := host.oldWorkersNow(); ok {
		t.Error("the host still asks about the records")
	}
	if _, ok := host.importedMemoriesNow(); ok {
		t.Error("the host still asks about the memories")
	}
	waitForCrashReport(t, "the cards to leave", func() bool {
		_, records := card(window, decisionOldWorkers)
		_, waiting := card(window, decisionImportedMemories)
		return !records && !waiting
	})
}
