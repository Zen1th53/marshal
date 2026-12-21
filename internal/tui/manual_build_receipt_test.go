//go:build !governed

package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestManualBuildReceiptsShowWorkerReasonAndCheckExit(t *testing.T) {
	const check = "test -f result.txt || exit 7"
	// A worker refused a tool fails the build with the tool named (1.0.4,
	// "A refused tool is named"); the check's exit belongs to a hand-in.
	// Since 0.9.9 a hand-in without changes is a hand-in ("A task with
	// nothing to change is not a failure"), and since 0.8.11 its failed
	// check reads "check failed: exit 7 — not offered for merge".
	for _, tc := range []struct {
		name, work, reply, outcome, status, exit string
	}{
		{"denied", "", "Bash permission was denied while generating result.txt.", " was not allowed to run ", "refused", ""},
		{"agy-denied", "", "Bash permission was denied while generating result.txt.", " was not allowed to run ", "refused", ""},
		{"missing", "", "I cannot proceed because the required fixture is missing.", "check failed: exit 7 — not offered for merge", "applied", "check failed: exit 7"},
		{"observation-first", "", "I cannot proceed because the required fixture is missing.", "check failed: exit 7 — not offered for merge", "applied", "check failed: exit 7"},
		{"absent", "", "I cannot build because the required fixture is absent.", "check failed: exit 7 — not offered for merge", "applied", "check failed: exit 7"},
		{"observation-last", "", "I cannot build because the required fixture is absent.", "check failed: exit 7 — not offered for merge", "applied", "check failed: exit 7"},
		{"scope", "", "The task architecture authorizes writes only in another folder.", "check failed: exit 7 — not offered for merge", "applied", "check failed: exit 7"},
		{"committed", "printf done > result.txt\ngit add result.txt\ngit -c commit.gpgsign=false commit -qm 'Worker result'\n", "Generated and committed result.txt.", "changed result.txt", "applied", check + " (exit 0)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			w, rt := receiptTestWorkspace(t, "manual-build-"+tc.name)
			setWorkModeQuietly(t, w, marshal.WorkModeManual)
			ctx, err := w.manualOwner(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			provider := "claude"
			if tc.name == "agy-denied" {
				provider = "agy"
			}
			stubRoleModels(t, w, provider)
			service, err := rt.MarshalWired(app.MarshalWiring{Provider: provider, Approver: func(context.Context, string, string) (string, error) {
				return "owner", nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			service.GateState = func(context.Context, string, string) (constitution.RuntimeState, error) {
				return constitution.RuntimeState{AuthorizedActor: true, HarnessGovernance: constitution.GovernanceUnverified}, nil
			}
			service.ProjectContext = nil
			const known = "a-value-known-only-to-the-workspace"
			secret := "ghp_" + strings.Repeat("a", 36)
			w.mu.Lock()
			w.state.KnownSecrets = []string{known}
			w.mu.Unlock()
			reply := tc.reply
			const observation = "The parser cannot accept empty input."
			switch tc.name {
			case "observation-first":
				reply = observation + " " + reply
			case "observation-last":
				reply += " " + observation
			}
			// Put the exit beyond the generic 300-character error preview.
			reply += " " + secret + strings.Repeat(" detail", 40) + "\n\u202e"
			if tc.name != "committed" {
				// A long report's preview used to hide the blocking sentence.
				reply = strings.Repeat("I inspected the project files. ", 150) + "\n" + reply
			}
			if tc.name == "committed" {
				reply += " " + known
			}
			final := map[string]any{"type": "result", "subtype": "success", "result": reply}
			if tc.name == "denied" {
				// Claude Code reports the tools it refused in its result.
				final["permission_denials"] = []any{map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "printf done > result.txt"}}}
			}
			var denials string
			if provider == "agy" {
				final = map[string]any{"event": "result", "result": map[string]string{"status": "SUCCESS", "response": reply}}
				const step = `{"event":"step_update","step_update":{"state":"ERROR","tool_name":"run_command","tool_info":{"parameters":{"CommandLine":%q},"error":{"message":"auto-denied"}}}}`
				for _, command := range []string{
					"curl --user alice:fixture-password --config ~/.curlrc https://example.test",
					"git -C ~/repo log --author=用户@example.test",
					"go test ./internal/users/...",
				} {
					denials += fmt.Sprintf(step, command) + "\n"
				}
			}
			event, err := json.Marshal(final)
			if err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(t.TempDir(), provider)
			if err := os.WriteFile(bin, []byte("#!/bin/sh\nset -eu\n"+tc.work+"cat <<'EVENTS'\n"+denials+string(event)+"\nEVENTS\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			if provider == "agy" {
				service.Drivers[provider] = driver.Agy(bin)
			} else {
				service.Drivers[provider] = driver.Claude(bin)
			}

			order := app.ManualOrder{Title: "Generate result.txt", Instructions: "Write result.txt", Files: []string{"result.txt"}, Check: check}
			create := func(runID string) app.ManualOrderResult {
				t.Helper()
				result, err := rt.ManualOrder(ctx, service, app.CommandEnvelope{ProjectID: rt.ProjectIdentity(), SessionID: w.sessionID, TargetID: "GOAL-build", IdempotencyKey: "GOAL-build"}, "", runID, order)
				if err != nil {
					t.Fatal(err)
				}
				m := w.marshalSession()
				m.mu.Lock()
				m.service, m.runID, m.provider = service, result.RunID, provider
				m.mu.Unlock()
				return result
			}
			assertDetails := func(text string) {
				t.Helper()
				for _, want := range []string{tc.outcome, "The worker said: " + tc.reply, tc.exit} {
					if want != "" && !strings.Contains(text, want) {
						t.Fatalf("build answer lacks %q: %s", want, text)
					}
				}
				for _, unsafe := range []string{secret, known, "\u202e"} {
					if strings.Contains(text, unsafe) {
						t.Fatalf("unscrubbed build answer: %q", text)
					}
				}
				if provider == "agy" {
					// One line per refused command with the setting that
					// allows it (1.0.4); private arguments stay masked.
					for _, want := range []string{"agy was not allowed to run curl …", "worker-allow-commands curl", "worker-allow-commands git", "worker-allow-commands go"} {
						if !strings.Contains(text, want) {
							t.Fatalf("build answer lacks %q: %s", want, text)
						}
					}
					for _, fragment := range []string{"fixture-password", "用户@example.test"} {
						if strings.Contains(text, fragment) {
							t.Fatal("build answer retained a denied argument")
						}
					}
				}
			}

			chat := create("RUN-chat-build")
			stage, err := w.manualChatStage("build", chat.TaskID, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := stage(ctx); err != nil {
				t.Fatal(err)
			}
			// A finished build is in Activity; a failed one is on the Board
			// (From you and the task row keep the refusal, 1.0.4: "It shows
			// on the Board, the Web Board and in the task's note").
			chatOutcome := func() string {
				if out := orderLastOutput(w); strings.Contains(out, tc.outcome) {
					return out
				}
				if r := w.manualRefused.Load(); r != nil && r.runID == chat.RunID && strings.Contains(r.reason, tc.outcome) {
					return r.reason
				}
				return ""
			}
			chatSeen := true
			for deadline := time.Now().Add(20 * time.Second); chatOutcome() == ""; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					// Name what Activity says instead, so a changed outcome
					// line can be told from a build that never ended, and go
					// on to the Web build so its receipt is shown too.
					t.Errorf("timed out waiting for the chat build outcome in Activity or on the Board; Activity says: %q", orderLastOutput(w))
					chatSeen = false
					break
				}
			}
			if chatSeen {
				assertDetails(chatOutcome())
			}
			if tc.status == "refused" {
				// A chat-ordered build refused a tool has exactly one line in
				// the Board's Activity, as an owner-ordered one does.
				activityLines := func() []string {
					var lines []string
					for _, e := range flowActivity(w.flowInputs()) {
						if strings.Contains(e.Text, chat.TaskID+" build failed: ") {
							lines = append(lines, e.Text)
						}
					}
					return lines
				}
				var lines []string
				for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
					if lines = activityLines(); len(lines) > 0 || time.Now().After(deadline) {
						break
					}
				}
				if len(lines) != 1 || !strings.Contains(lines[0], tc.outcome) {
					t.Errorf("Activity build-failed lines for the chat build = %q, want one with %q", lines, tc.outcome)
				}
			}

			create("RUN-web-build")
			action := runTestAction(t, w, mustRunCapability(t, w, "manual/build"), "web-build-"+tc.name, webboard.SettingPayload{})
			if got := w.webWorkCommand(action); got.Status != "started" {
				t.Fatalf("Web build = %+v", got)
			}
			var receipt store.WebReceipt
			orderWaitFor(t, "the Web build receipt", func() bool {
				receipt = runReceipt(t, w, action)
				return receipt.Status == "applied" || receipt.Status == "refused"
			})
			if receipt.Status != tc.status {
				t.Fatalf("Web receipt = %+v, want status %q", receipt, tc.status)
			}
			assertDetails(receipt.Result)
		})
	}
}
