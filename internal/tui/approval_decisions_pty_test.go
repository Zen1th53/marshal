//go:build linux

package tui

import (
	"context"
	"fmt"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestPTYGoalApprovalAndRejection(t *testing.T) {
	bin := buildMarshalBinary(t)
	sweepWorkEnvironment(t)
	t.Setenv("MARSHAL_PROVIDER_PATH_ONLY", "1")
	for _, approve := range []bool{true, false} {
		t.Run(fmt.Sprint(approve), func(t *testing.T) {
			project := initProject(t, bin)
			session := "SESSION-decision-pty"
			runtime, err := app.Open(context.Background(), project)
			if err != nil {
				t.Fatal(err)
			}
			if err := runtime.Store().SaveGoalContract(t.Context(), model.GoalContract{ID: "goal-decision", ProjectID: runtime.ProjectIdentity(), SessionID: session, DesiredOutcome: "Fix the parser typo.", Risk: model.R1, AuthoritySource: "owner", Confirmation: model.ConfirmationPending}, 0); err != nil {
				t.Fatal(err)
			}
			if err := runtime.Close(); err != nil {
				t.Fatal(err)
			}
			terminal := startFrozenTUIInProject(t, 40, 180, bin, project, "tui", session)
			runtime, err = app.Open(t.Context(), project)
			if err != nil {
				t.Fatal(err)
			}
			defer runtime.Close()
			goal, err := runtime.Store().GetActiveGoalContract(context.Background(), session)
			if err != nil {
				t.Fatal(err)
			}
			terminal.sendLine("/approvals")
			terminal.mustSee(fmt.Sprintf("goal:%s@1", goal.ID))
			verb := "approve"
			want := model.ConfirmationApproved
			display := "CONFIRMED"
			if !approve {
				verb = "reject"
				want = model.ConfirmationCancelled
				display = "CANCELLED"
			}
			line := fmt.Sprintf("/%s goal:%s@1", verb, goal.ID)
			if !approve {
				line += " owner declined formed interpretation"
			}
			terminal.sendLine(line)
			terminal.mustSee(display)
			read, err := runtime.Store().GetActiveGoalContract(context.Background(), session)
			if err != nil || read.Revision != 2 || read.Confirmation != want {
				t.Fatalf("canonical read-back: %+v %v", read, err)
			}
			terminal.sendLine(line)
			terminal.mustSee("/" + verb + " didn't work: something changed at the same moment. Try again.")
			terminal.sendLine("/quit")
			if err := terminal.cmd.Wait(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
