package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

const unsafeProviderText = "connection reset \u202e\x1b\u009b " + runNoticeSecret

func checkProviderText(t *testing.T, text string) {
	t.Helper()
	if strings.Contains(text, runNoticeSecret) || strings.ContainsAny(text, "\u202e\x1b\u009b") || !strings.Contains(text, "connection reset") {
		t.Fatalf("unsafe or missing diagnostic: %q", text)
	}
}

func TestProviderErrorPauseAndReceipt(t *testing.T) {
	for _, stage := range []string{"dispatch", "review", "merge", "commands", "verification", "verifier", "cross-review"} {
		t.Run(stage, func(t *testing.T) {
			ctx := t.Context()
			s := approvedNoticeRun(t)
			run, rev, err := s.load(ctx, "run")
			if err != nil {
				t.Fatal(err)
			}
			cause := &cliLaunchFailure{text: unsafeProviderText}
			switch stage {
			case "verification", "verifier":
				run.State = marshal.Verifying
				if err = s.save(ctx, "run", run, rev); err != nil {
					t.Fatal(err)
				}
				run, rev, err = s.load(ctx, "run")
				if err != nil {
					t.Fatal(err)
				}
				if stage == "verification" {
					err = s.pauseVerificationFailure(ctx, "run", cause)
				} else {
					err = s.pauseUnavailableVerifier(ctx, "run", run, rev, cause)
				}
			case "cross-review":
				err = s.pauseUnavailableCrossReviewer(ctx, "run", run, rev, cause)
			default:
				err = s.pauseStageFailure(ctx, "run", stage, cause)
			}
			var launch *cliLaunchFailure
			if !errors.Is(err, cause) || !errors.As(err, &launch) || launch != cause {
				t.Fatalf("lost provider cause: %v", err)
			}
			checkProviderText(t, err.Error())
			stored, err := s.Snapshot(ctx, "run")
			if err != nil || stored.Pause == nil {
				t.Fatalf("missing pause: %v", err)
			}
			checkProviderText(t, fmt.Sprint(stored.Pause))
			events, err := s.Store.MarshalDecisions(ctx, "run")
			if err != nil {
				t.Fatal(err)
			}
			var receipts []string
			for _, event := range events {
				receipts = append(receipts, fmt.Sprint(event.Data))
			}
			checkProviderText(t, strings.Join(receipts, " "))
		})
	}
}

func TestProviderFailureMessages(t *testing.T) {
	cause := errors.New(unsafeProviderText)
	text, failed := workerFailureText(cause, marshal.HandIn{}, nil)
	if !failed || workerDetectionText(cause, marshal.HandIn{}, nil) != unsafeProviderText {
		t.Fatal("worker failure detector lost original output")
	}
	status, err := json.Marshal(map[string]string{"status": unsafeProviderText})
	if err != nil {
		t.Fatal(err)
	}
	_, _, statusErr := marshalCLIOutput("agy", status)
	if statusErr == nil {
		t.Fatal("accepted failed provider status")
	}
	_, exhausted, _ := exhaustedCheckerPause(&checkerExhaustedError{cause: cause})
	for path, got := range map[string]string{
		"checker exhausted": exhausted,
		"provider status":   statusErr.Error(),
		"provider check":    (&ProviderNotCheckedError{Provider: "codex", CheckFailed: cause}).Error(),
		"architecture":      architectureModelError(cause).Error(),
		"worker probe":      (*Runtime)(nil).workerProviderError(t.Context(), cause).Error(),
		"worker stderr":     workerFailureMessage("exit", []byte(unsafeProviderText), nil),
		"worker stdout":     workerFailureMessage("exit", nil, []byte(unsafeProviderText)),
		"worker":            text,
		"parked worker":     executionPausedPause("a", cause).Detail,
		"lane":              redactLaneAdmissionDetail(cause.Error()),
		"review wait":       reviewUnavailable("codex", unsafeProviderText, time.Time{}, cause).Error(),
		"turn":              marshalTurnError(cause, nil).Error(),
		"stdout":            marshalTurnError(errors.New("exit"), []byte(unsafeProviderText)).Error(),
		"timeout":           marshalTurnTimeoutError(time.Minute, cause).Error(),
		"task notice":       boundedRedacted(unsafeProviderText, 500),
	} {
		t.Run(path, func(t *testing.T) { checkProviderText(t, got) })
	}
	s := approvedNoticeRun(t)
	s.announceTask(t.Context(), "run", "a", 1, TaskNoticeWorkerExited, "exit", unsafeProviderText, "")
	entries, err := s.Store.ListNotices(t.Context(), s.ProjectID, "run", 50)
	if err != nil {
		t.Fatal(err)
	}
	var summary string
	for _, entry := range entries {
		if entry.Category == TaskNoticeCategory && entry.Transition == TaskNoticeWorkerExited {
			summary = entry.Summary
		}
	}
	checkProviderText(t, summary)
	s.noteResumeFailure(t.Context(), "run", cause)
	notices := runNotices(t, s)
	if len(notices) != 1 {
		t.Fatalf("notices: %+v", notices)
	}
	checkProviderText(t, notices[0].Summary)
	var activity, chat string
	s.RecordActivity = func(text string) { activity = text }
	s.TellPlanner = func(text string) { chat = text }
	for _, role := range []string{"review", "final check"} {
		activity, chat = "", ""
		if role == "review" {
			s.noteReviewMoved("a", "codex", "claude", unsafeProviderText)
		} else {
			s.noteFinalCheckMoved("codex", "claude", unsafeProviderText)
		}
		checkProviderText(t, activity)
		checkProviderText(t, chat)
	}
}

type failingPlanningProvider struct {
	MarshalModel
	cause error
}

func (m failingPlanningProvider) Draft(context.Context, string) (MarshalDraft, error) {
	return MarshalDraft{}, m.cause
}

func (m failingPlanningProvider) Amend(context.Context, marshal.Run, string) (MarshalDraft, error) {
	return MarshalDraft{}, m.cause
}

func TestPlanningProviderErrorsMasked(t *testing.T) {
	cause := errors.New(unsafeProviderText)
	s, _ := marshalFixture(t, 1)
	s.Model = failingPlanningProvider{s.Model, cause}
	_, err := s.StartPlanning(t.Context(), "run", "write files", marshal.Budget{})
	if !errors.Is(err, cause) {
		t.Fatalf("draft error = %v", err)
	}
	checkProviderText(t, err.Error())

	s = approvedNoticeRun(t)
	s.Model = failingPlanningProvider{s.Model, cause}
	_, _, err = s.ProposeAmend(t.Context(), "run", "revise the plan")
	if !errors.Is(err, cause) {
		t.Fatalf("amend error = %v", err)
	}
	checkProviderText(t, err.Error())
}
