package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter/providers"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/verification"
	"github.com/Zen1th53/marshal/internal/worker"
)

// okSchema is the form of an answer for tests that look at something else.
const okSchema = `{"type":"object","additionalProperties":false,"properties":{"ok":{"type":"boolean"}},"required":["ok"]}`

func TestMarshalCLIDefaultBinaryRunsSelectedProvider(t *testing.T) {
	root := t.TempDir()
	stub := `#!/bin/sh
printf '%s\n' '{"type":"thread.started","thread_id":"thread-test"}'
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"ok\":true}"}}'
`
	if err := os.WriteFile(filepath.Join(root, "codex"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	cli := &MarshalCLI{Provider: "codex", Dir: root}
	var output struct {
		OK bool `json:"ok"`
	}
	if err := cli.turn(requiredMarshalTestContext(t, cli), "test", okSchema, &output); err != nil {
		t.Fatal(err)
	}
	if !output.OK || cli.ConversationID == "" || directConnections && cli.ConversationID != "thread-test" {
		t.Fatalf("default provider binary did not return a model turn: %+v session=%q", output, cli.ConversationID)
	}
}

func TestCodexReviewUsesAccountModel(t *testing.T) {
	for _, tc := range []struct {
		name, chosen, catalog, want string
		resumed                     bool
	}{
		{name: "selected", chosen: "selected", catalog: `{"models":[{"slug":"default-model","is_default":true},{"slug":"selected"}]}`, want: "selected"},
		{name: "account default", chosen: "old-account-model", catalog: `{"models":[{"slug":"other"},{"slug":"default-model","is_default":true}]}`, want: "default-model", resumed: true},
		{name: "stale configured default", chosen: "old-account-model", catalog: `{"models":[{"slug":"account-model"}]}`, want: "account-model"},
		{name: "catalog unavailable", chosen: "selected", want: "selected"},
		{name: "CLI default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			account := filepath.Join(root, "account")
			if err := os.Mkdir(account, 0o700); err != nil {
				t.Fatal(err)
			}
			config := ""
			if tc.name == "stale configured default" {
				config = "model = \"old-account-model\"\n"
			}
			if err := os.WriteFile(filepath.Join(account, "config.toml"), []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CODEX_CONFIG", filepath.Join(account, "config.toml"))
			t.Setenv("CODEX_HOME", account)
			t.Setenv("TEST_REVIEW_CATALOG", tc.catalog)
			binary := filepath.Join(root, "codex")
			stub := `#!/bin/sh
if [ "$1" = debug ] && [ "$2" = models ]; then
  [ "$PWD" -ef "$TEST_REVIEW_ROOT" ] || exit 2
  [ -f "$CODEX_HOME/config.toml" ] || exit 2
  printf '%s\n' "$TEST_REVIEW_CATALOG"
  exit
fi
# The governed macOS launcher sets this before exec under its outer sandbox.
if [ "$1" = -c ] && [ "$2" = 'sandbox_mode="danger-full-access"' ]; then
  shift 2
fi
actual=$(printf '%s\n' "$@")
case "$actual" in
  "$TEST_REVIEW_WANT_ARGV"*) ;;
  *) printf 'unexpected review argv:\n%s\n' "$actual" >&2; exit 2 ;;
esac
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"Verdict\":\"accept\"}"}}'
`
			if err := os.WriteFile(binary, []byte(stub), 0o700); err != nil {
				t.Fatal(err)
			}
			cli := &MarshalCLI{Provider: "codex", Binary: binary, Dir: root, TurnModel: func(context.Context, string) string { return tc.chosen }}
			want := []string{"exec"}
			if tc.resumed {
				cli.ConversationID = "session"
				want = append(want, "resume")
			}
			if tc.want != "" {
				want = append(want, "-m", tc.want)
			}
			want = append(want, "--json")
			t.Setenv("TEST_REVIEW_WANT_ARGV", strings.Join(want, "\n")+"\n")
			ctx := requiredMarshalTestContext(t, cli)
			t.Setenv("TEST_REVIEW_ROOT", cli.Dir)
			codexAccountCatalogFixture(t, cli, binary, tc.chosen)
			review, err := cli.Review(ctx, marshal.Task{PlanTaskID: "a"}, marshal.HandIn{}, marshal.ControlStrict)
			if tc.chosen == "" && cli.runtime != nil {
				// A service still requires a strong model for automatic selection.
				var refusal *roleModelError
				if !errors.As(err, &refusal) {
					t.Fatalf("empty catalog with no owner choice: %v", err)
				}
				return
			}
			if err != nil || review.Verdict != marshal.VerdictAccept {
				t.Fatalf("review = %+v, %v", review, err)
			}
		})
	}
}

// codexAccountCatalogFixture makes the service's model list and the codex
// check's confirmed models the account's, as the stub reports them. In use
// the turn and the service read the same CLI; requiredMarshalTestContext
// gives the service the generic strong fixture catalog instead (ce86789f),
// so the service would replace the account's model a second time
// ("codex no longer offers selected").
func codexAccountCatalogFixture(t *testing.T, cli *MarshalCLI, binary, chosen string) {
	t.Helper()
	if cli.runtime == nil {
		return // The governed edition's fixture attaches no service.
	}
	service := cli.runtime.Marshal()
	service.WorkerModels = func(ctx context.Context, provider string) (providers.Catalog, error) {
		p, ok := providers.Get(provider)
		if !ok || provider != "codex" {
			return providers.Catalog{}, errors.New(provider + " lists no models here")
		}
		return p.Models(ctx, binary, reviewCatalogRunner{worker.New(nativeModelListTimeout, 2*time.Second, 8<<20), cli.Dir})
	}
	cli.service = service
	profile, err := service.Store.GetHarnessProfile(t.Context(), marshalHarnessName("codex"))
	if err != nil {
		t.Fatal(err)
	}
	profile.SupportedModels = nil
	if catalog, err := service.WorkerModels(t.Context(), "codex"); err == nil {
		for _, m := range catalog.Models {
			profile.SupportedModels = append(profile.SupportedModels, m.ID)
		}
	}
	if chosen != "" && !slices.Contains(profile.SupportedModels, chosen) {
		profile.SupportedModels = append(profile.SupportedModels, chosen)
	}
	if err := service.Store.SaveHarnessProfile(t.Context(), *profile); err != nil {
		t.Fatal(err)
	}
}

func TestStaleRoleModelNotice(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	var notices []string
	s := &MarshalService{
		WorkerModels: func(context.Context, string) (providers.Catalog, error) {
			return providers.Catalog{Default: "account-model", Models: []providers.Model{{ID: "other"}, {ID: "account-model"}}}, nil
		},
		RecordActivity: func(line string) { notices = append(notices, line) },
	}
	id, err := s.selectRoleModel(t.Context(), marshal.DefaultSettings(), "primary reviewer", "codex", "obsolete-model", "", []string{"account-model"})
	if err != nil || id != "account-model" || len(notices) != 1 || !strings.Contains(notices[0], "obsolete-model") || !strings.Contains(notices[0], id) || strings.Contains(notices[0], "\n") {
		t.Fatalf("model %q, notices %q, error %v", id, notices, err)
	}
}

func TestMarshalCLIDraftReplyAcceptsOnlySingleJSONCodeFence(t *testing.T) {
	proposal := `{"tasks":[{"id":"a","title":"t","criteria":["c"],"paths":["a.txt"],"depends_on":[],"worker":"codex","checks":[{"command":"true","criteria":["c"]}]}]}`
	for _, tc := range []struct {
		name  string
		reply string
		ok    bool
	}{
		{"bare JSON", proposal, true},
		{"fenced json", "```json\n" + proposal + "\n```", true},
		{"fenced without tag", "```\n" + proposal + "\n```", true},
		{"prose plus fence", "Here is the plan:\n```json\n" + proposal + "\n```", !directConnections}, // over the adapter the words around it do no harm,
		{"two fences", "```json\n" + proposal + "\n```\n```json\n" + proposal + "\n```", false},
		{"unterminated fence", "```json\n" + proposal, !directConnections},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			reply := filepath.Join(root, "reply.json")
			event, err := json.Marshal(map[string]any{
				"type": "item.completed",
				"item": map[string]any{"type": "agent_message", "text": tc.reply},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(reply, event, 0600); err != nil {
				t.Fatal(err)
			}
			bin := t.TempDir()
			if err = os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\ncat \"$MARSHAL_TEST_REPLY\"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("MARSHAL_TEST_REPLY", reply)
			cli := &MarshalCLI{Provider: "codex", Dir: root}
			var out marshalTaskProposal
			err = cli.turn(requiredMarshalTestContext(t, cli), "test", marshalDraftSchema, &out)
			if tc.ok && (err != nil || len(out.Tasks) != 1) {
				t.Fatalf("rejected valid reply: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("accepted reply that is not one fenced block")
			}
		})
	}
}

func TestMarshalCLIIndependentVerifierBindsVerdictToHead(t *testing.T) {
	root := t.TempDir()
	stub := `#!/bin/sh
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"head\":\"wrong\",\"verdict\":\"pass\",\"findings\":[]}"}}'
`
	path := filepath.Join(root, "codex")
	if err := os.WriteFile(path, []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	cli := &MarshalCLI{Provider: "codex", Binary: path, Dir: root}
	if err := cli.Verify(requiredMarshalTestContext(t, cli), marshal.Run{}, "expected", verification.Session{}); err == nil {
		t.Fatal("verifier accepted a verdict for another commit")
	}
}

func TestMarshalCLIMaterializesGraphFromTaskProposal(t *testing.T) {
	m := &MarshalCLI{ProjectID: "PROJECT-0123456789abcdef0123456789abcdef"}
	var proposal marshalTaskProposal
	if err := json.Unmarshal([]byte(`{"tasks":[{"id":"a","title":"write a","mode":"native","criteria":["a exists"],"paths":["a.txt"],"depends_on":[],"worker":"codex","checks":[{"command":"test -f a.txt","criteria":["a exists"]}]}]}`), &proposal); err != nil {
		t.Fatal(err)
	}
	draft, err := m.materialize(proposal, "", 1, []string{"codex"})
	if err != nil {
		t.Fatal(err)
	}
	if draft.Plan.Graph.Digest == "" || draft.Plan.Tasks[0].ID != draft.Tasks[0].PlanTaskID || draft.Tasks[0].Mode != marshal.Native {
		t.Fatalf("invalid materialized draft: %+v", draft)
	}
	proposal.Tasks[0].Worker = "unknown"
	if _, err := m.materialize(proposal, "", 1, []string{"codex"}); err == nil {
		t.Fatal("unavailable worker was accepted")
	}
}

func TestGovernedRequestRefusesNativeTaskWithoutException(t *testing.T) {
	m := &MarshalCLI{
		ProjectID:    "PROJECT-0123456789abcdef0123456789abcdef",
		AllowedModes: []marshal.WorkerMode{marshal.Governed},
	}
	var proposal marshalTaskProposal
	if err := json.Unmarshal([]byte(`{"tasks":[{"id":"a","title":"write a","mode":"native","criteria":["a exists"],"paths":["a.txt"],"depends_on":[],"worker":"codex","checks":[{"command":"test -f a.txt","criteria":["a exists"]}]}]}`), &proposal); err != nil {
		t.Fatal(err)
	}

	// Governed constraint refuses native task
	if _, err := m.materialize(proposal, "", 1, []string{"codex"}); err == nil {
		t.Fatal("expected native task in governed request to be refused")
	}

	// Explicit exception permits it
	m.AllowNativeException = true
	draft, err := m.materialize(proposal, "", 1, []string{"codex"})
	if err != nil {
		t.Fatalf("expected exception to permit native task, got error: %v", err)
	}
	if err := validateDraft(draft); err != nil {
		t.Fatalf("expected validateDraft to pass with exception, got: %v", err)
	}

	// Service StartPlanningFromDraft also refuses native task for governed goal
	s, _ := marshalFixture(t, 1)
	mNoException := &MarshalCLI{ProjectID: s.ProjectID}
	draftNative, err := mNoException.materialize(proposal, "", 1, []string{"codex"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartPlanningFromDraft(t.Context(), "run-gov", "implement auth in governed mode", draftNative, marshal.Budget{}); err == nil {
		t.Fatal("expected StartPlanningFromDraft to refuse native task for governed goal")
	}
	// With explicit exception in goal:
	if _, err := s.StartPlanningFromDraft(t.Context(), "run-gov2", "implement auth in governed mode (allow native exception)", draftNative, marshal.Budget{}); err != nil {
		t.Fatalf("expected explicit exception in goal to succeed, got: %v", err)
	}
}

func TestMarshalCLIRealModelDraft(t *testing.T) {
	if os.Getenv("MARSHAL_REAL_MODEL") != "1" {
		t.Skip("set MARSHAL_REAL_MODEL=1 for a live provider turn")
	}
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init").CombinedOutput(); err != nil {
		t.Fatalf("init test project: %v: %s", err, out)
	}
	m := &MarshalCLI{Provider: "codex", Dir: root, ProjectID: "PROJECT-0123456789abcdef0123456789abcdef"}
	draft, err := m.Draft(t.Context(), "Create hello.txt containing the word hello; verify with test -f hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := validateDraft(draft); err != nil {
		t.Fatal(err)
	}
}

func TestMarshalCLIRealModelVerifier(t *testing.T) {
	if os.Getenv("MARSHAL_REAL_MODEL") != "1" {
		t.Skip("set MARSHAL_REAL_MODEL=1 for a live provider turn")
	}
	root := t.TempDir()
	for _, args := range [][]string{{"init"}, {"config", "user.name", "Verifier Test"}, {"config", "user.email", "verifier@example.invalid"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "hello.txt"), []byte("hello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "hello.txt"}, {"commit", "-m", "add hello"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	output, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(string(output))
	cli := &MarshalCLI{Provider: "codex", Dir: root}
	run := marshal.Run{GoalBinding: "Add hello.txt containing hello", Tasks: []marshal.Task{{PlanTaskID: "hello", Criteria: []string{"hello.txt contains hello"}, Files: []string{"hello.txt"}, Checks: []marshal.Check{{Command: "grep -qx hello hello.txt"}}}}}
	session := verification.Session{RequiredChecks: map[string]verification.Status{"hello#0": verification.StatusPass}}
	if err := cli.Verify(t.Context(), run, head, session); err != nil {
		t.Fatal(err)
	}
}

func TestMarshalCLIRealModelReview(t *testing.T) {
	if os.Getenv("MARSHAL_REAL_MODEL") != "1" {
		t.Skip("set MARSHAL_REAL_MODEL=1 for a live provider turn")
	}
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init").CombinedOutput(); err != nil {
		t.Fatalf("init test project: %v: %s", err, out)
	}
	cli := &MarshalCLI{Provider: "codex", Dir: root}
	task := marshal.Task{PlanTaskID: "hello", Criteria: []string{"hello.txt contains hello"}, Files: []string{"hello.txt"}, Checks: []marshal.Check{{Command: "grep -qx hello hello.txt", Criteria: []string{"hello.txt contains hello"}}}}
	handin := marshal.HandIn{Diff: "diff --git a/hello.txt b/hello.txt\nnew file mode 100644\n+hello\n", FilesTouched: []string{"hello.txt"}, CheckResults: []marshal.CheckResult{{Command: "grep -qx hello hello.txt", Criteria: task.Criteria, Passed: true}}}
	review, err := cli.Review(t.Context(), task, handin, marshal.ControlFree)
	if err != nil {
		t.Fatal(err)
	}
	if review.Verdict == "" || review.Reviewer == "" {
		t.Fatalf("incomplete real review: %+v", review)
	}
}

func TestMarshalDraftSchemaRequiresEveryProperty(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal([]byte(marshalDraftSchema), &schema); err != nil {
		t.Fatal(err)
	}
	var check func(map[string]any)
	check = func(node map[string]any) {
		if props, ok := node["properties"].(map[string]any); ok {
			required := map[string]bool{}
			for _, key := range node["required"].([]any) {
				required[key.(string)] = true
			}
			for key, prop := range props {
				if !required[key] {
					t.Errorf("property %s missing from required", key)
				}
				check(prop.(map[string]any))
			}
		}
		if items, ok := node["items"].(map[string]any); ok {
			check(items)
		}
	}
	check(schema)
}

func TestDraftSchemaRequiresComponents(t *testing.T) {
	var schema struct {
		Properties struct {
			Tasks struct {
				Items struct {
					Properties map[string]json.RawMessage `json:"properties"`
					Required   []string                   `json:"required"`
				} `json:"items"`
			} `json:"tasks"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(marshalDraftSchema), &schema); err != nil {
		t.Fatal(err)
	}
	if _, ok := schema.Properties.Tasks.Items.Properties["components"]; !ok {
		t.Fatal("task schema lacks components property")
	}
	for _, name := range schema.Properties.Tasks.Items.Required {
		if name == "components" {
			return
		}
	}
	t.Fatal("task schema does not require components")
}

func TestDraftFromProposalAcceptsComponents(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	service := &MarshalService{ProjectID: "PROJECT-0123456789abcdef0123456789abcdef"}
	data := []byte(`{"tasks":[{"id":"a","title":"task","criteria":["done"],"paths":["a.txt"],"depends_on":[],"components":["capture"],"worker":"codex","mode":"governed","type":"change","checks":[{"command":"true","criteria":["done"]}],"instructions":"do it","expected_output":"a.txt"}]}`)
	draft, err := service.DraftFromProposal(data, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if len(draft.Tasks) != 1 || len(draft.Tasks[0].Components) != 1 || draft.Tasks[0].Components[0] != "capture" {
		t.Fatalf("components not materialized: %+v", draft.Tasks)
	}
}

func TestDraftSchemaRequiresControl(t *testing.T) {
	var schema struct {
		Properties struct {
			Tasks struct {
				Items struct {
					Properties map[string]struct {
						Type string   `json:"type"`
						Enum []string `json:"enum"`
					} `json:"properties"`
					Required []string `json:"required"`
				} `json:"items"`
			} `json:"tasks"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(marshalDraftSchema), &schema); err != nil {
		t.Fatal(err)
	}
	control, ok := schema.Properties.Tasks.Items.Properties["control"]
	if !ok {
		t.Fatal("task schema lacks control property")
	}
	if control.Type != "string" || !slices.Equal(control.Enum, []string{"strict", "free"}) {
		t.Fatalf("control schema: %+v", control)
	}
	if !slices.Contains(schema.Properties.Tasks.Items.Required, "control") {
		t.Fatal("task schema does not require control")
	}
}

// A strict task drafted through the schema reaches the run as strict, and a
// free task in a free run stays free.
func TestDraftedStrictControlReachesRunTaskControl(t *testing.T) {
	// v0.9.0: the draft schema also requires each task's model and effort
	// ("" leaves the worker's default).
	proposal := `{"tasks":[` +
		`{"id":"a","title":"t","criteria":["c"],"paths":["a.txt"],"depends_on":[],"components":[],"documents_or_tests":[],"worker":"codex","model":"","effort":"","mode":"governed","type":"change","checks":[{"command":"true","criteria":["c"]}],"instructions":"do a exactly","expected_output":"a.txt","control":"strict"},` +
		`{"id":"b","title":"t","criteria":["c"],"paths":["b.txt"],"depends_on":[],"components":[],"documents_or_tests":[],"worker":"codex","model":"","effort":"","mode":"governed","type":"change","checks":[{"command":"true","criteria":["c"]}],"instructions":"do b","expected_output":"b.txt","control":"free"}]}`
	// The reply conforms to the draft schema: every task property is known,
	// every required property is present and control is in its enum.
	var schema struct {
		Properties struct {
			Tasks struct {
				Items struct {
					Properties map[string]struct {
						Enum []string `json:"enum"`
					} `json:"properties"`
					Required []string `json:"required"`
				} `json:"items"`
			} `json:"tasks"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(marshalDraftSchema), &schema); err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Tasks []map[string]any `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(proposal), &raw); err != nil {
		t.Fatal(err)
	}
	items := schema.Properties.Tasks.Items
	for _, task := range raw.Tasks {
		for key := range task {
			if _, ok := items.Properties[key]; !ok {
				t.Fatalf("reply has property %q the schema forbids", key)
			}
		}
		for _, key := range items.Required {
			if _, ok := task[key]; !ok {
				t.Fatalf("reply misses required property %q", key)
			}
		}
		if !slices.Contains(items.Properties["control"].Enum, task["control"].(string)) {
			t.Fatalf("control %v outside the schema enum", task["control"])
		}
	}

	root := t.TempDir()
	reply := filepath.Join(root, "reply.json")
	event, err := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]any{"type": "agent_message", "text": proposal}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(reply, event, 0600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err = os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\ncat \"$MARSHAL_TEST_REPLY\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MARSHAL_TEST_REPLY", reply)
	cli := &MarshalCLI{Provider: "codex", Dir: root}
	var out marshalTaskProposal
	if err = cli.turn(requiredMarshalTestContext(t, cli), "test", marshalDraftSchema, &out); err != nil {
		t.Fatal(err)
	}
	cli.ProjectID = "PROJECT-0123456789abcdef0123456789abcdef"
	draft, err := cli.materialize(out, "", 1, []string{"codex"})
	if err != nil {
		t.Fatal(err)
	}
	if len(draft.Tasks) != 2 || draft.Plan.Tasks[0].Control != "strict" {
		t.Fatalf("drafted control not carried: %+v", draft.Plan.Tasks)
	}
	run := marshal.Run{Settings: marshal.Settings{Control: marshal.ControlFree}, Tasks: draft.Tasks}
	if got := run.TaskControl(run.Tasks[0]); got != marshal.ControlStrict {
		t.Fatalf("strict drafted task reads %q in a free run", got)
	}
	if got := run.TaskControl(run.Tasks[1]); got != marshal.ControlFree {
		t.Fatalf("free drafted task reads %q in a free run", got)
	}
}

func TestMarshalWiredDraftUsesCanonicalProjectBinding(t *testing.T) {
	repo := runtimeRepo(t)
	if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	runtime, err := Open(t.Context(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	service, err := runtime.MarshalWired(MarshalWiring{Provider: "codex", Approver: func(context.Context, string, string) (string, error) { return "operator", nil }})
	if err != nil {
		t.Fatal(err)
	}
	cli := service.Model.(*MarshalCLI)
	if cli.ProjectID != string(service.CanonicalPlanProjectID()) {
		t.Fatalf("model bound to %s instead of %s", cli.ProjectID, service.CanonicalPlanProjectID())
	}
}

func TestMarshalDraftBriefBindsExactCriteriaAndRuntimeWorktree(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "codex")
	script := `#!/bin/sh
if [ "$1" = login ] && [ "$2" = status ]; then echo 'Logged in using ChatGPT'; exit 0; fi
if [ "$1" = debug ] && [ "$2" = models ]; then
  echo '{"models":[{"slug":"gpt-6.2-sol","is_default":true}]}'
  exit 0
fi
for prompt; do :; done
if [ "$prompt" = "-" ]; then prompt=''; while IFS= read -r line || [ -n "$line" ]; do prompt="$prompt$line
"; done; fi
case "$prompt" in *"fresh checkout of the committed result "*"` + marshalCheckEnvironment + `"*"only repository content"*) ;; *) exit 98 ;; esac
case "$prompt" in *"Never include Marshal's runtime"*"MARSHAL_BUILD_DIR"*) ;; *) exit 96 ;; esac
case "$prompt" in *"rerun after an integration merge"*"never commit history, HEAD diffs or commit structure"*"MARSHAL already records changed-file scope"*) ;; *) exit 97 ;; esac
case "$prompt" in *"amended JSON"*) ;; *"copy each criterion string verbatim"*"runtime-assigned worktree"*) ;; *) exit 99 ;; esac
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"tasks\":[{\"id\":\"a\",\"title\":\"write a\",\"criteria\":[\"a exists\"],\"paths\":[\"a.txt\"],\"depends_on\":[],\"worker\":\"codex\",\"checks\":[{\"command\":\"test -f a.txt\",\"criteria\":[\"a exists\"]}],\"instructions\":\"Use assigned worktree\",\"expected_output\":\"a.txt\"}]}"}}'
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	// Drafting lists installed worker CLIs; make the result independent of the host.
	fakeWorkerOnPath(t, "codex")
	m := MarshalCLI{Provider: "codex", Binary: binary, Dir: root, ProjectID: "PROJECT-0123456789abcdef0123456789abcdef"}
	ctx := requiredMarshalTestContext(t, &m)
	if _, err := m.Draft(ctx, "write a.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Amend(ctx, marshal.Run{PlanID: "PLAN-test", PlanVersion: 1}, "add a check"); err != nil {
		t.Fatal(err)
	}
}

func TestMarshalProposalCarriesGovernedMode(t *testing.T) {
	for _, worker := range []string{"codex", "claude", "opencode"} {
		t.Run(worker, func(t *testing.T) {
			m := &MarshalCLI{ProjectID: "PROJECT-0123456789abcdef0123456789abcdef"}
			for _, mode := range []string{"governed", "native", ""} {
				var proposal marshalTaskProposal
				data := `{"tasks":[{"id":"a","title":"write a","mode":"` + mode + `","worker":"` + worker + `","criteria":["a exists"],"paths":["a.txt"],"checks":[{"command":"test -f a.txt","criteria":["a exists"]}]}]}`
				if err := json.Unmarshal([]byte(data), &proposal); err != nil {
					t.Fatal(err)
				}
				draft, err := m.materialize(proposal, "", 1, []string{worker})
				if err != nil {
					t.Fatal(err)
				}
				want := marshal.Governed
				if mode == "native" || (mode == "" && worker == "opencode") {
					want = marshal.Native
				}
				if draft.Tasks[0].Mode != want {
					t.Fatalf("mode %q: got %s want %s", mode, draft.Tasks[0].Mode, want)
				}
			}
		})
	}
}

func TestMarshalProposalRefusesInvalidOrUnsupportedModes(t *testing.T) {
	m := &MarshalCLI{ProjectID: "PROJECT-0123456789abcdef0123456789abcdef"}
	entries := []struct{ worker, mode string }{{"codex", "other"}, {"agy", "other"}, {"opencode", "other"}}
	// Private Linux now admits explicitly governed AGY drafts. The separate
	// real four-provider fixture covers that admission; other editions refuse it.
	if !privateAGYEnabled() {
		entries = append(entries, struct{ worker, mode string }{"agy", "governed"})
	}
	for _, entry := range entries {
		var proposal marshalTaskProposal
		data := `{"tasks":[{"id":"a","title":"write a","mode":"` + entry.mode + `","worker":"` + entry.worker + `","criteria":["a exists"],"paths":["a.txt"],"checks":[{"command":"test -f a.txt","criteria":["a exists"]}]}]}`
		if err := json.Unmarshal([]byte(data), &proposal); err != nil {
			t.Fatal(err)
		}
		if _, err := m.materialize(proposal, "", 1, []string{entry.worker}); err == nil {
			t.Fatalf("accepted %+v", entry)
		}
	}
}

func TestGovernedProposalDispatchesGovernedDriver(t *testing.T) {
	for _, worker := range []string{"codex", "opencode"} {
		t.Run(worker, func(t *testing.T) { testGovernedProposalDispatchesGovernedDriver(t, worker) })
	}
}

func testGovernedProposalDispatchesGovernedDriver(t *testing.T, worker string) {
	t.Helper()
	s, _ := marshalFixture(t, 1)
	var proposal marshalTaskProposal
	if err := json.Unmarshal([]byte(`{"tasks":[{"id":"a","title":"write a","mode":"governed","worker":"`+worker+`","criteria":["a exists"],"paths":["a.txt"],"checks":[{"command":"test -f a.txt","criteria":["a exists"]}]}]}`), &proposal); err != nil {
		t.Fatal(err)
	}
	draft, err := (&MarshalCLI{ProjectID: s.ProjectID}).materialize(proposal, "", 1, []string{worker})
	if err != nil {
		t.Fatal(err)
	}
	s.Drivers = map[string]driver.Driver{worker: driver.Codex("must-not-start-native")}
	if worker == "opencode" {
		s.Drivers[worker] = driver.OpenCode("must-not-start-native")
	}
	called := false
	s.GovernedDrivers = map[string]driver.Driver{worker: driver.Governed{Provider: worker, Run: func(_ context.Context, req driver.Request) ([]marshal.CommandRecord, error) {
		called = true
		return nil, os.WriteFile(filepath.Join(req.Worktree, "a.txt"), []byte("done"), 0600)
	}}}
	if _, err = s.StartPlanningFromDraft(t.Context(), "governed", "governed goal", draft, marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Dispatch(t.Context(), "governed", "a", "write a"); err == nil {
		t.Fatal("unapproved plan dispatched")
	}
	if _, err = s.Approve(t.Context(), "governed"); err != nil {
		t.Fatal(err)
	}
	dispatch, err := s.Dispatch(t.Context(), "governed", "a", "write a")
	if err != nil {
		t.Fatal(err)
	}
	handin, err := s.CollectHandIn(t.Context(), "governed", dispatch)
	if err != nil {
		t.Fatal(err)
	}
	if !called || dispatch.Driver.Mode() != marshal.Governed || handin.Mode != marshal.Governed {
		t.Fatalf("governed proposal used wrong driver: %+v", handin)
	}
}

func TestGovernedDraftRefusesUnavailableProtectionWithoutNativeFallback(t *testing.T) {
	for _, worker := range []string{"codex", "opencode"} {
		t.Run(worker, func(t *testing.T) { testGovernedDraftRefusesUnavailableProtectionWithoutNativeFallback(t, worker) })
	}
}

func testGovernedDraftRefusesUnavailableProtectionWithoutNativeFallback(t *testing.T, worker string) {
	t.Helper()
	t.Setenv("MARSHAL_OPENCODE_MODEL", "opencode/test-free")
	repo := runtimeRepo(t)
	if _, err := Bootstrap(t.Context(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	runtime, err := Open(t.Context(), repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	bin := t.TempDir()
	marker := filepath.Join(bin, "worker-started")
	script := fixtureProbes + "printf ran > '" + marker + "'\n"
	if err := os.WriteFile(filepath.Join(bin, worker), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	service, err := runtime.MarshalWired(MarshalWiring{Provider: "codex", Approver: func(context.Context, string, string) (string, error) { return "operator", nil }})
	if err != nil {
		t.Fatal(err)
	}
	strongFixtureProviders(t, runtime, service, worker)
	var proposal marshalTaskProposal
	if err := json.Unmarshal([]byte(`{"tasks":[{"id":"a","title":"write a","mode":"governed","worker":"`+worker+`","criteria":["a exists"],"paths":["a.txt"],"checks":[{"command":"test -f a.txt","criteria":["a exists"]}]}]}`), &proposal); err != nil {
		t.Fatal(err)
	}
	draft, err := (&MarshalCLI{ProjectID: string(service.CanonicalPlanProjectID())}).materialize(proposal, "", 1, []string{worker})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.StartPlanningFromDraft(t.Context(), "protected", "governed goal", draft, marshal.Budget{}); err != nil {
		t.Fatal(err)
	}
	if service.requiresCanonicalGovernedApproval() {
		if _, err = service.Approve(t.Context(), "protected"); err == nil || !strings.Contains(err.Error(), "canonical approved Process 04 plan") {
			t.Fatalf("unbound governed draft approval = %v, want canonical Process 04 refusal", err)
		}
		run, err := service.Execute(t.Context(), "protected", func(marshal.Task, BriefContext) string { return "write a" }, nil)
		if err != nil || run.State != marshal.Drafting {
			t.Fatalf("unapproved governed draft executed: state=%s err=%v", run.State, err)
		}
	} else {
		if _, err = service.Approve(t.Context(), "protected"); err != nil {
			t.Fatal(err)
		}
		run, err := service.Execute(t.Context(), "protected", func(marshal.Task, BriefContext) string { return "write a" }, nil)
		// Missing credentials stop the task on a durable retry card.
		if err == nil {
			if run.State != marshal.AwaitingUser || run.Pause == nil || run.Pause.TaskID != "a" ||
				(run.Pause.Code != marshal.CodeWorkerAuth && run.Pause.Code != marshal.CodeProviderCheck) ||
				len(run.Tasks) != 1 || run.Tasks[0].State != marshal.Escalated || run.Tasks[0].Mode != marshal.Governed ||
				run.Tasks[0].EscalationCode != run.Pause.Code || run.Tasks[0].ResultCommit != "" {
				t.Fatalf("expected governed credential refusal, got %+v", run)
			}
		}
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("native fallback started worker: %v", err)
	}
}

func TestVerifierEvidenceRetainsFindingsAndInputBinding(t *testing.T) {
	root := t.TempDir()
	stub := `#!/bin/sh
printf '%s\n' '{"type":"thread.started","thread_id":"verifier-session"}'
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"head\":\"expected\",\"verdict\":\"pass\",\"findings\":[\"reviewed boundary handling\"]}"}}'
`
	path := filepath.Join(root, "codex")
	if err := os.WriteFile(path, []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	cli := &MarshalCLI{Provider: "codex", Dir: root}
	record, err := cli.VerifyEvidence(requiredMarshalTestContext(t, cli), marshal.Run{}, "expected", verification.Session{})
	if err != nil {
		t.Fatal(err)
	}
	if record.Commit != "expected" || record.Verdict != "pass" || len(record.Findings) != 1 || record.InputDigest == "" || record.Reviewer != "verifier:codex" || record.SessionID == "" || directConnections && record.SessionID != "verifier-session" {
		t.Fatalf("lost verifier evidence: %+v", record)
	}
}

func TestInspectionTypeKeepsConservativeMutationScheduling(t *testing.T) {
	m := &MarshalCLI{ProjectID: "PROJECT-0123456789abcdef0123456789abcdef"}
	var proposal marshalTaskProposal
	if err := json.Unmarshal([]byte(`{"tasks":[{"id":"a","title":"inspect a","type":"inspection","mode":"native","criteria":["inspection complete"],"paths":["a.txt"],"worker":"codex","checks":[{"command":"test -f a.txt","criteria":["inspection complete"]}]}]}`), &proposal); err != nil {
		t.Fatal(err)
	}
	if _, err := m.materialize(proposal, "", 1, []string{"codex"}); err == nil || !strings.Contains(err.Error(), "needs no code change") {
		t.Fatalf("new inspection: %v", err)
	}
	proposal.Tasks[0].existingType = true
	draft, err := m.materialize(proposal, "", 1, []string{"codex"})
	if err != nil {
		t.Fatal(err)
	}
	// Inspection type permits an unchanged result; it must not remove the
	// prior mutation scheduling/lease protection for optional report writes.
	if !draft.Plan.Tasks[0].Mutating || draft.Tasks[0].Type != marshal.TaskInspection {
		t.Fatalf("type weakened scheduling protection: %+v", draft)
	}
}

func TestMarshalProviderHasNoControllingTerminal(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "provider")
	// Opening /dev/tty must fail even when MARSHAL itself owns a terminal.
	stub := `#!/bin/sh
if (exec 3<>/dev/tty) 2>/dev/null; then exit 91; fi
cat >/dev/null
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"ok\":true}"}}'
`
	if err := os.WriteFile(path, []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	cli := &MarshalCLI{Provider: "codex", Binary: path, Dir: root}
	var output struct {
		OK bool `json:"ok"`
	}
	if err := cli.turn(requiredMarshalTestContext(t, cli), "isolated prompt", okSchema, &output); err != nil {
		t.Fatal(err)
	}
	if !output.OK {
		t.Fatal("missing provider result")
	}
}

func TestOwnerBuilderAllowsWeakModelWithWarning(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	var notices []string
	s := &MarshalService{
		WorkerModels: func(context.Context, string) (providers.Catalog, error) {
			return providers.Catalog{Default: "mini", Models: []providers.Model{{ID: "mini"}}}, nil
		},
		RecordActivity: func(line string) { notices = append(notices, line) },
	}
	settings := marshal.DefaultSettings()
	if err := settings.SetWorkerDefaultModel("codex", "old-model"); err != nil {
		t.Fatal(err)
	}
	task := marshal.Task{Worker: "codex", OwnerWorker: "codex"}
	choice := s.defaultWorkerChoice(t.Context(), settings, "codex")
	if choice == nil || choice.ModelArg != "mini" || len(notices) != 1 || !strings.Contains(notices[0], "old-model") || !strings.Contains(notices[0], "mini") {
		t.Fatalf("choice %+v notices %q", choice, notices)
	}
	id, err := s.workerRoleModel(t.Context(), marshal.Run{}, task, settings, providerDispatch{choice: choice})
	if err != nil || id != "mini" {
		t.Fatalf("model %q, error %v", id, err)
	}
	s.warnRoleModel("builder", "codex", id)
	if len(notices) != 2 || !strings.Contains(notices[1], "Warning") {
		t.Fatalf("warnings %q", notices)
	}
}
