package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

const agyAutoDeniedEvent = `{"event":"step_update","step_update":{"state":"ERROR","tool_name":"run_command","tool_info":{"parameters":{"CommandLine":"git branch --list"},"error":{"message":"headless mode cannot prompt for, so it was auto-denied"}}}}`

func TestHeadlessWorkerReplyPrivacy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	command := "tool " + home + "/bin --email=fixture-address --token=fixture-value someone@example.test"
	reply := "I couldn't run `" + command + "` because permission was denied."
	response, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the command arguments in the reply only, so this exercises reply
	// masking independently of how the denied command is displayed.
	stream := agyAutoDeniedEvent + "\n" + `{"event":"result","result":{"status":"SUCCESS","response":` + string(response) + "}}"
	for _, tc := range []struct {
		name   string
		manual bool
	}{{"Manual", true}, {"Auto", false}} {
		t.Run(tc.name, func(t *testing.T) {
			h := fakeAgyHandIn(t, tc.manual, "", stream)
			if !tc.manual || !marshal.ManualSafeguardsOptional {
				if !slices.Equal(h.Claims, []string{reply}) {
					t.Fatalf("existing reply changed: %q", h.Claims)
				}
				return
			}
			want := strings.Replace(reply, command, marshal.DisplayWorkerTestCommand(command), 1)
			if !slices.Equal(h.Claims, []string{want}) {
				t.Fatalf("hand-in reply = %q, want %q", h.Claims, want)
			}
			stored, err := json.Marshal(h)
			if err != nil {
				t.Fatal(err)
			}
			for _, fragment := range []string{home, "fixture-address", "fixture-value", "someone@example.test"} {
				if strings.Contains(string(stored), fragment) {
					t.Fatalf("hand-in retained private reply fragment %q", fragment)
				}
			}
			if details := manualNoChangeBuildDetails(h); !strings.Contains(details, strings.TrimSuffix(want, ".")) {
				t.Fatalf("owner's build message omitted the masked reply: %q", details)
			}
		})
	}
}

func TestManualBuildMessageMasksStoredWorkerReply(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	const text = "Permission denied for `tool --email=someone@example.test --token=fixture-value "
	reply := text + home + "/bin`."
	h := marshal.HandIn{Claims: []string{reply}}
	want := reply
	if marshal.ManualSafeguardsOptional {
		want = "Permission denied for `tool --email=[redacted] --token=[redacted] ~/bin`."
	}
	for _, details := range []string{manualWorkerBuildDetails(h), manualNoChangeBuildDetails(h)} {
		if !strings.Contains(details, strings.TrimSuffix(want, ".")) {
			t.Errorf("owner's build message = %q, want reply %q", details, want)
		}
	}
}

func TestHeadlessWorkerReplyOmitsPrivateOutputCopy(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const stream = `{"event":"result","result":{"status":"SUCCESS","response":"Denied: tool --token=fixture-value"}}`
	h := fakeAgyHandIn(t, true, "", stream)
	out := h.RuntimeObserved[0].Output
	if strings.Contains(out, "fixture-value") == marshal.ManualSafeguardsOptional {
		t.Fatalf("unexpected output copy of the reply: %q", out)
	}
}

func TestManualWorkerShowsAutoDeniedCommand(t *testing.T) {
	h := fakeAgyHandIn(t, true, "", agyAutoDeniedEvent+"\n"+`{"event":"result","result":{"status":"SUCCESS","response":""}}`)
	if h.BaseCommit != h.ResultCommit || len(h.Claims) != 0 {
		t.Fatalf("expected an empty hand-in: %+v", h)
	}
	details := manualWorkerBuildDetails(h)
	if marshal.ManualSafeguardsOptional {
		if !strings.Contains(details, "denied permission for Bash: git branch …") {
			t.Fatalf("owner's build details omit the denial: %q", details)
		}
	} else if details != "" || len(h.PermissionDenials) != 0 {
		t.Fatalf("governed output changed: %q, denials %q", details, h.PermissionDenials)
	}
}

func TestAgyDeniedCommandsKeepAutoAndGovernedBehavior(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var stream strings.Builder
	var original []string
	for _, command := range []string{
		"curl --user alice:fixture-password --config ~/.curlrc https://example.test",
		"git -C ~/repo log --author=用户@example.test",
		"go test ./internal/users/...",
	} {
		line := strings.Replace(agyAutoDeniedEvent, "git branch --list", command, 1)
		stream.WriteString(strings.Replace(line, "auto-denied", "denied permission", 1) + "\n")
		original = append(original, "Bash: "+command)
	}
	for _, manual := range []bool{false, true} {
		h := fakeAgyHandIn(t, manual, "", stream.String())
		want := original
		if manual && marshal.ManualSafeguardsOptional {
			want = []string{"Bash: curl …", "Bash: git …", "Bash: go test …"}
			stored, err := json.Marshal(h)
			if err != nil {
				t.Fatal(err)
			}
			for _, fragment := range []string{"fixture-password", "用户@example.test", "./internal/users/"} {
				if strings.Contains(string(stored), fragment) {
					t.Fatal("Manual hand-in retained a denied argument")
				}
			}
		}
		if !slices.Equal(h.PermissionDenials, want) {
			t.Fatalf("wrong denied command display in hand-in for manual=%t", manual)
		}
	}
}

func TestManualAgyDenialSurvivesTruncatedStream(t *testing.T) {
	// Place the denial beyond the 8 MiB head and outside the retained tail.
	script := `pad() { awk -v lines="$1" 'BEGIN { line=sprintf("%4096s", ""); for (i=0; i<lines; i++) print line }'; }
pad 2100
printf '%s\n' '` + agyAutoDeniedEvent + `'
pad 800
`
	h := fakeAgyHandIn(t, true, script, `{"event":"result","result":{"status":"SUCCESS","response":""}}`)
	foundLimit := false
	for _, limit := range h.Limits {
		foundLimit = foundLimit || limit.Kind == "worker_stream"
	}
	if !foundLimit {
		t.Fatal("test did not exceed the retained stream head")
	}
	details := manualWorkerBuildDetails(h)
	if strings.Contains(details, "denied permission for Bash: git branch …") != marshal.ManualSafeguardsOptional {
		t.Fatalf("unexpected denial details after stdout truncation: %q", details)
	}
}

func TestManualAgyHandInHidesPrivateDiagnostics(t *testing.T) {
	homePath := "/Users/synthetic person/private"
	email := "synthetic.worker@example.test"
	escapedEmail := strings.Replace(email, "@", `\u0040`, 1)
	stream := strings.Replace(agyAutoDeniedEvent, "git branch --list", "cat '"+homePath+"'", 1) + "\n" +
		strings.Replace(agyAutoDeniedEvent, "git branch --list", "git grep "+escapedEmail, 1)
	h := fakeAgyHandIn(t, true, "", stream)
	if !marshal.ManualSafeguardsOptional {
		if len(h.PermissionDenials) != 0 || !strings.Contains(h.RuntimeObserved[0].Command, "-p") {
			t.Fatalf("governed hand-in diagnostics changed: %+v", h)
		}
		return
	}
	if got := h.RuntimeObserved[0].Command; got != "agy (headless worker)" {
		t.Fatalf("unexpected launch record %q", got)
	}
	if strings.Contains(h.RuntimeObserved[0].Output, escapedEmail) {
		t.Fatal("observed output retained an escaped email address")
	}
	details := manualWorkerBuildDetails(h)
	if !strings.Contains(details, "denied permission") {
		t.Fatalf("private denial lost its reason: %q", details)
	}
	stored, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{homePath, email, "--settings"} {
		if strings.Contains(string(stored), private) || strings.Contains(details, private) {
			t.Errorf("hand-in or owner details retained %q", private)
		}
	}
}

func TestManualAgyWaitingForSubagentsIsIncomplete(t *testing.T) {
	args := driver.Agy("agy").Args(driver.Request{Manual: true, Brief: "Create the marker"})
	for _, rule := range []string{"Do not launch background subagents", "one turn"} {
		if strings.Contains(args[1], rule) != marshal.ManualSafeguardsOptional {
			t.Errorf("brief has wrong edition behavior for %q: %q", rule, args[1])
		}
	}
	h := fakeAgyHandIn(t, true, "printf 'partial\\n' > marker.txt\n", `{"event":"result","result":{"status":"SUCCESS","response":"I have saved a partial change. I'm waiting for my subagents to finish."}}`)
	if h.BaseCommit == h.ResultCommit || len(h.FilesTouched) != 1 {
		t.Fatalf("expected to record the partial change: %+v", h)
	}
	if err := validateManualWorkerCompletion(true, h); (err != nil) != marshal.ManualSafeguardsOptional {
		t.Fatalf("Manual completion validation: %v", err)
	}
	if err := validateManualWorkerCompletion(false, h); err != nil {
		t.Fatalf("Auto completion changed: %v", err)
	}
	for _, tc := range []struct {
		name, answer string
		want         bool
	}{
		{"subagents first", "My subagents are still running, so I'll wait for them", true},
		{"blocked", "I'm blocked waiting for my subagents", true},
		{"two subagents", "I'm waiting for my two subagents to finish", true},
		{"possessive", "I’m waiting for my subagents’ tests to pass", true},
		{"past tense tests", "I waited for the tests", false},
		{"past tense subagents", "I waited for my subagents and they finished", false},
		{"past tense in same sentence", "I waited for my subagents so I don't have to wait anymore.", false},
		{"past tense in another sentence", "I waited for the tests. Now I’ll wait for my subagent.", true},
		{"separate sentences", "My subagents are still running. I'll wait for them.", false},
		{"quoted sentence boundary", "They said, “The subagents are done.” I’ll wait for the tests.", false},
		{"earlier claim", "The work is complete.", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.Claims = []string{"I'm waiting for my subagent.", tc.answer}
			want := tc.want && marshal.ManualSafeguardsOptional
			if err := validateManualWorkerCompletion(true, h); (err != nil) != want {
				t.Fatalf("Manual completion validation: %v, want returned = %t", err, want)
			}
		})
	}
}

func TestManualAgyWaitingForSubagentsReturnsBuild(t *testing.T) {
	ctx, r, service := manualOrderRuntime(t)
	binary := filepath.Join(t.TempDir(), "agy")
	script := `#!/bin/sh
set -e
printf 'partial\n' > order-1.txt
cat <<'EVENT'
{"event":"result","result":{"status":"SUCCESS","response":"My subagents are still running, so I'll wait for them."}}
EVENT
`
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	service.Drivers = map[string]driver.Driver{"agy": driver.Agy(binary)}
	settings := marshal.DefaultSettings()
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := r.Store().CommitMarshalSettings(ctx, r.ProjectID(), settings, 0, "owner"); err != nil {
		t.Fatal(err)
	}
	envelope := CommandEnvelope{ProjectID: r.ProjectIdentity(), SessionID: "session", TargetID: "GOAL-order", IdempotencyKey: "order"}
	order, err := r.ManualOrder(ctx, service, envelope, "", "RUN-agy", manualOrderFor("order-1"))
	if err != nil {
		t.Fatal(err)
	}
	reply, buildErr := r.ManualRunStage(ctx, service, order.RunID, order.Revision, "build", order.TaskID)
	run, err := service.Snapshot(ctx, order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task := run.Tasks[0]
	if !marshal.ManualSafeguardsOptional {
		if buildErr != nil || task.State != marshal.HandedIn {
			t.Fatalf("governed build = %q, %v, state %s", reply, buildErr, task.State)
		}
		return
	}
	if task.State != marshal.Returned || task.ResultCommit == "" || task.ResultCommit == task.BaseCommit {
		t.Fatalf("build did not return and keep the partial commit: state %s, error %v", task.State, buildErr)
	}
	worktree := filepath.Join(service.Worktrees, taskArtifactID(order.RunID, task))
	relativeTree, err := filepath.Rel(service.Repository, worktree)
	if err != nil {
		t.Fatal(err)
	}
	if buildErr == nil || !strings.Contains(buildErr.Error(), agySubagentsPending) ||
		!strings.Contains(buildErr.Error(), relativeTree) ||
		strings.Contains(buildErr.Error(), worktree) {
		t.Fatalf("unexpected owner build message: %v", buildErr)
	}
	decisions, err := service.Store.MarshalDecisions(ctx, order.RunID)
	if err != nil {
		t.Fatal(err)
	}
	returnRecorded := false
	for _, decision := range decisions {
		if decision.TaskID == order.TaskID && decision.Type == events.EventTypeMarshalTaskReturned {
			returnRecorded = decision.Data["reason"] == agySubagentsPending
		}
	}
	if !returnRecorded {
		t.Fatal("no return decision recorded with the pending-subagents reason")
	}
	_, notices, err := r.ApprovalProjection(ctx, order.RunID, run, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, notice := range notices {
		if notice.TaskID == order.TaskID && notice.Transition == TaskNoticeReviewReturned &&
			strings.Contains(notice.Summary, agySubagentsPending) &&
			!strings.Contains(notice.Summary, worktree) {
			return
		}
	}
	t.Fatal("no Board return notice with the pending-subagents reason")
}

func fakeAgyHandIn(t *testing.T, manual bool, edit, stream string) marshal.HandIn {
	t.Helper()
	_, repo := marshalFixture(t, 1)
	binary := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"+edit+"cat <<'EVENTS'\n"+stream+"\nEVENTS\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	d := driver.Agy(binary)
	ctx := t.Context()
	handle, err := d.Launch(ctx, driver.Request{Manual: manual, Worktree: repo, Brief: "Create the marker", Task: marshal.Task{
		PlanTaskID: "order-1", Worker: "agy", BaseCommit: marshalGit(t, repo, "rev-parse", "HEAD"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	h, err := d.Wait(ctx, handle)
	if err != nil {
		t.Fatal(err)
	}
	return h
}
