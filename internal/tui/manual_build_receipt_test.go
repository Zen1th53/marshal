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

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/webboard"
)

func TestManualBuildReceiptsShowWorkerReasonAndCheckExit(t *testing.T) {
	for _, tc := range []struct {
		name, work, reply, outcome, status, exit string
	}{
		{"denied", "", "Bash permission was denied while generating result.txt.", "stopped without changes", "refused", "7"},
		{"scope", "", "The task architecture authorizes writes only in another folder.", "stopped without changes", "refused", "7"},
		{"committed", "printf done > result.txt\ngit add result.txt\ngit -c commit.gpgsign=false commit -qm 'Worker result'\n", "Generated and committed result.txt.", "changed result.txt", "applied", "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, rt := receiptTestWorkspace(t, "manual-build-"+tc.name)
			setWorkModeQuietly(t, w, marshal.WorkModeManual)
			ctx, err := w.manualOwner(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			service, err := rt.MarshalWired(app.MarshalWiring{Provider: "claude", Approver: func(context.Context, string, string) (string, error) {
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
			// Put the exit beyond the generic 300-character error preview.
			reply := tc.reply + " " + secret + strings.Repeat(" detail", 40) + "\n\u202e"
			if tc.status == "refused" {
				// A long report's preview used to hide the blocking sentence.
				reply = strings.Repeat("I inspected the project files. ", 150) + "\n" + reply
			}
			if tc.status == "applied" {
				reply += " " + known
			}
			event, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "result": reply})
			if err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(t.TempDir(), "claude")
			if err := os.WriteFile(bin, []byte("#!/bin/sh\nset -eu\n"+tc.work+"printf '%s\\n' '"+string(event)+"'\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			service.Drivers["claude"] = driver.Claude(bin)

			const check = "test -f result.txt || exit 7"
			order := app.ManualOrder{Title: "Generate result.txt", Instructions: "Write result.txt", Files: []string{"result.txt"}, Check: check}
			create := func(runID string) app.ManualOrderResult {
				t.Helper()
				result, err := rt.ManualOrder(ctx, service, app.CommandEnvelope{ProjectID: rt.ProjectIdentity(), SessionID: w.sessionID, TargetID: "GOAL-build", IdempotencyKey: "GOAL-build"}, "", runID, order)
				if err != nil {
					t.Fatal(err)
				}
				m := w.marshalSession()
				m.mu.Lock()
				m.service, m.runID, m.provider = service, result.RunID, "claude"
				m.mu.Unlock()
				return result
			}
			assertDetails := func(text string) {
				t.Helper()
				for _, want := range []string{tc.outcome, "The worker said: " + tc.reply, fmt.Sprintf("%s (exit %s)", check, tc.exit)} {
					if !strings.Contains(text, want) {
						t.Fatalf("build answer lacks %q: %s", want, text)
					}
				}
				for _, unsafe := range []string{secret, known, "\u202e"} {
					if strings.Contains(text, unsafe) {
						t.Fatalf("unscrubbed build answer: %q", text)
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
			orderWaitFor(t, "the chat build outcome in Activity", func() bool {
				return strings.Contains(orderLastOutput(w), tc.outcome)
			})
			assertDetails(orderLastOutput(w))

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
