//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/opencodecli"
)

func TestExtremeOpenCodeMarshalStructuredTurnAndResume(t *testing.T) {
	root := t.TempDir()
	log := filepath.Join(root, "args")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$MARSHAL_TEST_ARGS\"\ncat <<'EOF'\n{\"type\":\"step_start\",\"sessionID\":\"ses-marshal\"}\n{\"type\":\"text\",\"sessionID\":\"ses-marshal\",\"part\":{\"text\":\"{\\\"ok\\\":true}\"}}\nEOF\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MARSHAL_TEST_ARGS", log)
	if !slices.Contains(MarshalProviders(), "opencode") || !slices.Contains(installedMarshalProviders(), "opencode") {
		t.Fatal("OpenCode not eligible")
	}
	m := &MarshalCLI{Provider: "opencode", Dir: root}
	ctx := requiredMarshalTestContext(t, m)
	for _, resume := range []bool{false, true} {
		var out struct {
			OK bool `json:"ok"`
		}
		if err := m.turn(ctx, "Review only.", `{"type":"object"}`, &out); err != nil || !out.OK {
			t.Fatalf("turn: %+v %v", out, err)
		}
		if m.ConversationID != "ses-marshal" {
			t.Fatalf("binding: %s", m.ConversationID)
		}
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		args := strings.SplitN(strings.TrimSuffix(string(data), "\n"), "\n", 6)
		want := []string{"run", "--format", "json", "--agent", "plan"}
		if resume {
			// Resume selectors precede the one complete multi-line prompt.
			args = strings.SplitN(strings.TrimSuffix(string(data), "\n"), "\n", 8)
			want = append(want, "--session", "ses-marshal")
		}
		if len(args) != len(want)+1 {
			t.Fatal("actual OpenCode command omitted prompt/schema")
		}
		actualPrompt := requiredMarshalTestPrompt(t, m, "Review only.", args[len(args)-1])
		if !strings.HasSuffix(actualPrompt, `Return only JSON matching this schema: {"type":"object"}`) {
			t.Fatal("exact schema missing from native command")
		}
		want = append(want, actualPrompt)
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("args: %q want %q", args, want)
		}
	}
}

func TestExtremeOpenCodeMarshalOutputRefusesMalformed(t *testing.T) {
	for _, data := range []string{"", "not json", `{"type":"step_start","sessionID":"ses"}`} {
		if _, _, err := marshalCLIOutput("opencode", []byte(data)); err == nil {
			t.Fatalf("accepted invalid output %q", data)
		}
	}
}

// openCodeTurnFixture puts a fake opencode on PATH that records its
// arguments and its OPENCODE_CONFIG_CONTENT, and answers one structured turn.
func openCodeTurnFixture(t *testing.T) (args, config string) {
	t.Helper()
	dir := t.TempDir()
	args, config = filepath.Join(dir, "args"), filepath.Join(dir, "config")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$MARSHAL_TEST_ARGS\"\nprintf '%s' \"$OPENCODE_CONFIG_CONTENT\" > \"$MARSHAL_TEST_CONFIG\"\ncat <<'EOF'\n{\"type\":\"text\",\"sessionID\":\"ses-marshal\",\"part\":{\"text\":\"{\\\"ok\\\":true}\"}}\nEOF\n"
	if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MARSHAL_TEST_ARGS", args)
	t.Setenv("MARSHAL_TEST_CONFIG", config)
	return args, config
}

// A Marshal turn at the project root (review, Manual plan, task draft,
// architecture) runs on OpenCode with the read-only Marshal MCP server in its
// configuration, instead of failing before the CLI starts.
func TestExtremeOpenCodeMarshalTurnAtProjectRootGetsMarshalMCP(t *testing.T) {
	_, config := openCodeTurnFixture(t)
	t.Setenv("OPENCODE_CONFIG_CONTENT", "")
	m := &MarshalCLI{Provider: "opencode"}
	ctx := requiredMarshalTestContext(t, m)
	// The Marshal service binds the knowledge MCP exactly as Runtime.Marshal
	// does for every Marshal model.
	service := m.runtime.Marshal()
	if service == nil || service.ConfigureKnowledgeMCP == nil || service.Repository != m.Dir {
		t.Fatal("no knowledge binding at the project root")
	}
	m.ConfigureKnowledgeMCP = service.ConfigureKnowledgeMCP
	var out struct {
		OK bool `json:"ok"`
	}
	if err := m.turn(ctx, "Review only.", `{"type":"object"}`, &out); err != nil || !out.OK {
		t.Fatalf("OpenCode Marshal turn at the project root: %+v %v", out, err)
	}
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		MCP map[string]struct {
			Command []string `json:"command"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("configuration %q: %v", data, err)
	}
	if command := got.MCP["marshal"].Command; !slices.Contains(command, "--role") || !slices.Contains(command, service.Repository) {
		t.Fatalf("marshal server = %q", command)
	}
}

// The Marshal's turns run the model its chat runs: OpenCode gets -m with the
// surface's choice (else the owner's saved model) and, on a 2.x CLI,
// --standalone so the turn's own configuration applies; agy gets --model.
func TestExtremeMarshalTurnsRunTheChosenModel(t *testing.T) {
	args, _ := openCodeTurnFixture(t)
	t.Setenv("MARSHAL_OPENCODE_MODEL", "saved/model")
	m := &MarshalCLI{Provider: "opencode"}
	ctx := requiredMarshalTestContext(t, m)
	read := func() []string {
		t.Helper()
		data, err := os.ReadFile(args)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	}
	var out struct {
		OK bool `json:"ok"`
	}
	if err := m.turn(ctx, "Review only.", `{"type":"object"}`, &out); err != nil {
		t.Fatal(err)
	}
	if got := read(); !slices.Equal(got[:7], []string{"run", "--format", "json", "--agent", "plan", "-m", "saved/model"}) {
		t.Fatalf("default model: %q", got)
	}
	m.TurnModel = func(_ context.Context, provider string) string {
		if provider != "opencode" {
			t.Errorf("asked for %s", provider)
		}
		return "chosen/model"
	}
	contract := marshalOpenCodeContract
	t.Cleanup(func() { marshalOpenCodeContract = contract })
	marshalOpenCodeContract = func(string) (opencodecli.Contract, bool) {
		return opencodecli.Contract{Run: true, FormatJSON: true, Model: true, Standalone: true}, true
	}
	m.ConversationID = ""
	if err := m.turn(ctx, "Review only.", `{"type":"object"}`, &out); err != nil {
		t.Fatal(err)
	}
	if got := read(); !slices.Equal(got[:8], []string{"run", "--standalone", "--format", "json", "--agent", "plan", "-m", "chosen/model"}) {
		t.Fatalf("chosen model on a 2.x CLI: %q", got)
	}

	dir := t.TempDir()
	log := filepath.Join(dir, "agy-args")
	agy := filepath.Join(dir, "agy")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + log + "\nprintf '%s\\n' '{\"conversation_id\":\"c\",\"response\":\"{\\\"ok\\\":true}\"}'\n"
	if err := os.WriteFile(agy, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	a := &MarshalCLI{Provider: "agy", Binary: agy}
	actx := requiredMarshalTestContext(t, a)
	a.TurnModel = func(context.Context, string) string { return "gemini-4-neon-high" }
	if err := a.turn(actx, "Review only.", `{"type":"object"}`, &out); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "\n--model\ngemini-4-neon-high\n") {
		t.Fatalf("agy turn args: %q", data)
	}
}
