package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// handledCommands is every command that Handle takes, from its own switch.
func handledCommands(t *testing.T) (names []string) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "commands.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Handle" {
			continue
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			if tag, ok := sw.Tag.(*ast.Ident); !ok || tag.Name != "cmd" {
				return true
			}
			for _, c := range sw.Body.List {
				for _, label := range c.(*ast.CaseClause).List {
					if lit, ok := label.(*ast.BasicLit); ok {
						name, _ := strconv.Unquote(lit.Value)
						names = append(names, name)
					}
				}
			}
			return true
		})
	}
	if len(names) < 50 {
		t.Fatalf("found only %d commands", len(names))
	}
	return names
}

func TestEveryCommandHasAPlaceInAnAttachedWindow(t *testing.T) {
	w, _ := realControlWorkspace(t, "SESSION-places", false)
	names := append(handledCommands(t), w.commandNames...)
	for _, k := range boardKeymap {
		if strings.HasPrefix(k.Command, "/") {
			names = append(names, k.Command)
		}
	}
	for _, c := range shippedPaletteCommands {
		names = append(names, c.Command)
	}
	for _, sub := range marshalSubcommands {
		names = append(names, "/marshal "+sub)
	}
	for _, name := range names {
		if _, place, known := commandPlaceOf(name); !known || place == 0 {
			t.Errorf("%s has no place: say in commandPlaces where it runs", name)
		}
	}
	handled := handledCommands(t)
	for name := range commandPlaces {
		first, _, _ := strings.Cut(name, " ")
		if !slices.Contains(handled, "/"+first) {
			t.Errorf("%s has a place, but is no command", name)
		}
	}
}

// attachedButtons says how a press of each Board key reaches the host. Keys that
// only open or move something here need no way there.
var attachedButtons = map[string]string{
	"workers.stop": "/stop", "task.retry": "pause or manual step", "home.quit": "asks here",
	"home.workmode": "the project's setting", "memory.decide": "/memory allow", "providers.verify": "/harness verify",
	"providers.route": "/marshal reassign", "interrupt": "withdraws the command",
}

func TestEveryBoardKeyThatChangesSomethingReachesTheHost(t *testing.T) {
	for _, k := range boardKeymap {
		if k.ID == "" || k.Class == KeyOpen || k.Class == KeyMove || k.Command != "" {
			continue
		}
		if attachedButtons[k.ID] == "" {
			t.Errorf("%s changes something: say how it reaches the host", k.ID)
		}
	}
}

// ownerClient is an attached window's connection, with the owner's credential or
// without it.
type ownerClient struct {
	*app.ExecutionHost
	local *app.LocalControl
	plain atomic.Bool  // the project is held by a window that takes no commands
	lose  atomic.Int32 // answers to lose after the host has carried the command out
	calls atomic.Int32
}

func (c *ownerClient) SessionOperation(ctx context.Context, op control.SessionCommand) (control.SessionReply, error) {
	if c.local != nil {
		ctx = c.local.Context(ctx)
	}
	if _, ok := op.Operation.(control.OwnerCommand); ok {
		c.calls.Add(1)
	}
	if c.plain.Load() && c.lose.Load() <= 0 {
		return control.SessionReply{}, control.ErrNoSessionOperations
	}
	reply, err := c.ExecutionHost.SessionOperation(ctx, op)
	if _, ok := op.Operation.(control.OwnerCommand); ok && err == nil && c.lose.Add(-1) >= 0 {
		return control.SessionReply{}, context.DeadlineExceeded
	}
	return reply, err
}

type attachedPair struct {
	board *HostBoard
	host  *app.ExecutionHost
	local *app.LocalControl
	open  func(owner bool) (*Workspace, *ownerClient)
}

func attachedWindows(t *testing.T) attachedPair {
	t.Helper()
	w, rt := receiptTestWorkspace(t, "terminal")
	enableManualPlanningForTest(t, w)
	host, err := app.NewExecutionHost(rt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Shutdown(context.Background()) })
	board, err := StartHostBoard(t.Context(), rt, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(board.Close)
	local, err := rt.OpenLocalControl(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	observer, err := app.Open(t.Context(), rt.ProjectRoot())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = observer.Close() })
	return attachedPair{board: board, host: host, local: local, open: func(owner bool) (*Workspace, *ownerClient) {
		window := NewWorkspace(observer.Store(), observer.ProjectID(), "default-session")
		window.AttachRuntime(observer, projectid.ID(observer.ProjectIdentity()))
		client := &ownerClient{ExecutionHost: host}
		if owner {
			client.local = local
		}
		window.executionClient = client
		t.Cleanup(window.Close)
		return window, client
	}}
}

func typed(t *testing.T, w *Workspace, line string) string {
	t.Helper()
	answer, err := w.cmd.Handle(t.Context(), line)
	if err != nil {
		t.Fatalf("%s: %v", line, err)
	}
	return answer
}

func TestAttachedWindowsShareTheGoalButNotTheQuestion(t *testing.T) {
	pair := attachedWindows(t)
	a, _ := pair.open(true)
	b, client := pair.open(true)

	client.lose.Store(1)
	if got := typed(t, b, "/goal create Describe the interface"); !strings.Contains(got, "Goal saved.") {
		t.Fatal(got)
	}
	if client.calls.Load() < 2 {
		t.Fatal("the lost answer was not asked for again")
	}
	goal, err := pair.board.workspace.manualGoal(t.Context())
	if err != nil || goal.Revision != 1 {
		t.Fatalf("a lost answer changed the goal twice: %+v, %v", goal, err)
	}

	if got := typed(t, a, "/goal cancel change direction"); !strings.Contains(got, "confirm") {
		t.Fatal(got)
	}
	if got := typed(t, b, "/goal cancel confirm"); !strings.Contains(got, "Nothing to confirm") {
		t.Fatalf("one window confirmed the other's question: %s", got)
	}
	if got := typed(t, a, "/goal cancel confirm"); !strings.Contains(got, "The goal was cancelled.") {
		t.Fatalf("another window's command withdrew the question: %s", got)
	}
}

func TestOnlyTheOwnerCommandsTheHost(t *testing.T) {
	pair := attachedWindows(t)
	stranger, _ := pair.open(false)
	if answer, err := stranger.cmd.Handle(t.Context(), "/goal create Do as I say"); err == nil {
		t.Fatalf("without the owner's credential: %q", answer)
	}
	if goal, err := pair.board.workspace.manualGoal(t.Context()); err == nil && goal.ID != "" {
		t.Fatalf("the goal was set: %+v", goal)
	}
	if _, err := stranger.pressInHost(hostCardPress{Kind: pressOwnerCard, Choice: "guard:u"}); err == nil {
		t.Fatal("a card was answered without the owner's credential")
	}
}

func TestHostDoesNotRepeatACommandFromBeforeItStarted(t *testing.T) {
	pair := attachedWindows(t)
	w := pair.board.workspace
	input, err := json.Marshal(hostCommand{Line: "/goal create Old wish", Session: w.sessionID, Pressed: w.hostCommands.started.Add(-time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	result, err := w.runOwnerCommand(pair.local.Context(t.Context()), uuid.NewString(), control.OwnerCommand{Client: "c", Command: "goal", Input: input})
	if err != nil || result.Status != app.OwnerCommandLost {
		t.Fatalf("%+v, %v", result, err)
	}
	if goal, err := w.manualGoal(t.Context()); err == nil && goal.ID != "" {
		t.Fatalf("the goal was set: %+v", goal)
	}
}

// Two windows opened together: the second one learns only from the refusal that
// no host has the work. A command that may have arrived is not run again.
func TestAttachedWindowWithoutAHostRunsItsOwnCommands(t *testing.T) {
	window, client := attachedWindows(t).open(true)
	client.plain.Store(true)
	if _, _, handled := window.cmd.inHost(t.Context(), "/status"); handled {
		t.Fatal("the command was not left to the window")
	}
	client.lose.Store(1)
	if _, err, handled := window.cmd.inHost(t.Context(), "/status"); !handled || err != errHostCommandUnknown {
		t.Fatalf("a command that may have run = %v, handled %v", err, handled)
	}
}

// brokenHost loses the connection once in the middle of a command. Then the host
// that took its place answers.
type brokenHost struct {
	*ownerClient
	broken atomic.Bool
}

func (c *brokenHost) SessionOperation(ctx context.Context, op control.SessionCommand) (control.SessionReply, error) {
	if c.broken.CompareAndSwap(false, true) {
		return control.SessionReply{}, fmt.Errorf("%w: %w: EOF", model.ErrUnavailable, api.ErrNoAnswer)
	}
	return control.SessionReply{State: control.Completed, Command: &control.OwnerCommandResult{Status: app.OwnerCommandLost}}, nil
}

// The host ends in the middle of a command: that is no refusal, and the window
// says that the outcome is not known.
func TestACommandCutOffByTheEndOfTheHostIsNotKnown(t *testing.T) {
	window, client := attachedWindows(t).open(true)
	window.executionClient = &brokenHost{ownerClient: client}
	if _, err, handled := window.cmd.inHost(t.Context(), "/status"); !handled || err != errHostCommandUnknown {
		t.Fatalf("%v, handled %v", err, handled)
	}
}
