package webboard

import (
	"context"
	"encoding/json"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

func TestRequirementLinesAreVisibleOutsideDisclosure(t *testing.T) {
	data, err := pageFS.ReadFile("page/index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(data)
	start := strings.Index(html, `<details id="d-card"`)
	end := start + strings.Index(html[start:], "</details>")
	lines := strings.Index(html, `id="card-lines"`)
	if lines < 0 || lines > start && lines < end {
		t.Fatal("requirements hidden inside About this card")
	}
}

func TestChatQuestionHidesStaleArchitectureCard(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := nodeCommand(t, node, "testdata/card.cjs").CombinedOutput(); err != nil {
		t.Fatalf("card rendering: %v\n%s", err, out)
	}
}

func TestWorkControlsPreserveTypedBindings(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if output, err := nodeCommand(t, node, "testdata/commands.cjs").CombinedOutput(); err != nil {
		t.Fatalf("work controls: %v\n%s", err, output)
	}
}

func TestActionConfirmationAndReceiptInteractions(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if output, err := nodeCommand(t, node, "testdata/actions.cjs").CombinedOutput(); err != nil {
		t.Fatalf("action interactions: %v\n%s", err, output)
	}
}

func TestConsoleShell(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := nodeCommand(t, node, "testdata/console-shell.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console shell: %v\n%s", err, out)
	}
}

// nodeCommand is a node program that ends before the test run is cut off: the
// run ends without cleaning up, and a script that hangs would stay behind.
func nodeCommand(t *testing.T, node string, args ...string) *exec.Cmd {
	t.Helper()
	ctx := t.Context()
	if end, ok := t.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, end.Add(-min(time.Until(end)/5, 10*time.Second)))
		t.Cleanup(cancel)
	}
	cmd := exec.CommandContext(ctx, node, args...)
	cmd.WaitDelay = time.Second // a child of the script may hold its output
	return cmd
}

func TestHomeAndWorkPage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := nodeCommand(t, node, "testdata/home-work.cjs", strconv.Itoa(SayMax), marshalModelPageFixture(t)).CombinedOutput(); err != nil {
		t.Fatalf("Home and Work: %v\n%s", err, out)
	}
}

func marshalModelPageFixture(t *testing.T) string {
	t.Helper()
	key := settingscatalog.MarshalModelKey
	values := []string{"", "default", "DEFAULT", "provider default", "AZaz09._-/:1", ".model", "_model", "/model", ":model",
		"-model", "opus[1m]", "two words", "mödél", "\u0085model\u0085", "\ufeffmodel", "model\nname", strings.Repeat("a", 80)}
	for size := 81; size <= 128; size++ {
		values = append(values, strings.Repeat("a", size))
	}
	// Since 0.9.3 ("The model and its effort are one choice") the Web edits
	// the Marshal's model and effort as one marshal-choice value. Each typed
	// model is checked by the catalogue's pair rule with the saved effort;
	// the page sends the default alias as default.
	rule := settingscatalog.MarshalModelInputRule()
	messages := make(map[string]string, len(values))
	for _, value := range values {
		model := value
		if strings.TrimSpace(model) == rule.DefaultAlias {
			model = "default"
		}
		messages[value] = ""
		if _, _, err := settingscatalog.ParseMarshalChoice(model + " high"); err != nil {
			messages[value] = err.Error()
		}
	}
	frames := make(map[marshal.WorkMode]Frame)
	for _, mode := range []marshal.WorkMode{marshal.WorkModeAuto, marshal.WorkModeManual} {
		board := vm.Board{Top: vm.TopBar{WorkMode: string(mode)}}
		board.Settings.Rows = []settingscatalog.Row{{Key: key, Value: "saved-model"}, {Key: settingscatalog.MarshalEffortKey, Value: "high"}}
		frame := FromBoard(board)
		frame.SettingsActions = &SettingsState{Capabilities: []SettingCapability{{Op: "settings/set", Target: Target{Kind: "setting", ID: settingscatalog.MarshalChoiceKey}}}}
		frames[mode] = frame
	}
	data, err := json.Marshal(map[string]any{"frames": frames, "edition": settingscatalog.EditionLabel, "messages": messages})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestArchitectureReviewPage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := nodeCommand(t, node, "testdata/architecture-review.cjs").CombinedOutput(); err != nil {
		t.Fatalf("architecture review panel: %v\n%s", err, out)
	}
}

// A decision card draws every typed choice it offers and sends each by its
// own id; the server mints one token per choice.
func TestDecisionRendersAllAvailableActions(t *testing.T) {
	b := vm.Board{Decision: &vm.Decision{Kind: "ask", Title: "Marshal asks · which", Summary: "s", Revision: "ask:1", Choices: []vm.Choice{
		{ID: "card.choose", Value: "ask:0", Key: "⏎", Label: "one"}, {ID: "card.choose", Value: "ask:1", Key: "c", Label: "two"},
		{ID: "card.choose", Value: "ask:2", Key: "e", Label: "three"}, {ID: "card.choose", Value: "ask:3", Key: "q", Label: "four"},
		{ID: "plan.comment", Key: "k", Label: "comment", Local: true},
	}}}
	f := FromBoard(b)
	keys := ActionKeys(f)
	for _, c := range f.Decision.Choices {
		if got := slices.Contains(keys, ChoiceToken(c.ID, c.Value)); got == c.Local {
			t.Errorf("choice %+v listed=%v", c, got)
		}
	}
	other := f
	d := *f.Decision
	d.Revision = "ask:2"
	other.Decision = &d
	if CardID(other) == CardID(f) {
		t.Fatal("a new revision is the same card")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := nodeCommand(t, node, "testdata/decisions.cjs").CombinedOutput(); err != nil {
		t.Fatalf("decision rendering: %v\n%s", err, out)
	}
}
